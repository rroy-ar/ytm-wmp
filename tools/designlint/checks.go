package main

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// under reports whether path is prefix or a package below it.
func under(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// inPackage reports whether fn is declared in pkgPath, as a function or a method.
func inPackage(fn *types.Func, pkgPath string) bool {
	return fn.Pkg() != nil && fn.Pkg().Path() == pkgPath
}

// imports calls visit for each import, with the path relative to the module
// when it belongs to it.
func (prog *program) imports(p *pkg, visit func(spec *ast.ImportSpec, path string, local bool)) {
	for _, f := range p.files {
		for _, spec := range f.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			rel, local := strings.CutPrefix(path, prog.module+"/")
			visit(spec, rel, local)
		}
	}
}

func checkLayering(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		l, ok := layers[p.path]
		if !ok {
			continue
		}
		prog.imports(p, func(spec *ast.ImportSpec, path string, local bool) {
			for _, banned := range l.never {
				if under(path, banned) {
					report(spec.Pos(), "%s must not import %s", p.path, path)
					return
				}
			}
			if !local {
				return
			}
			if l.only != nil && !slices.Contains(l.only, path) {
				allowed := "nothing"
				if len(l.only) > 0 {
					allowed = strings.Join(l.only, ", ")
				}
				report(spec.Pos(), "%s must not import %s; from this module it may import %s", p.path, path, allowed)
				return
			}
			dep := prog.lookup(path)
			for _, indirect := range slices.Sorted(maps.Keys(dep.imports)) {
				for _, banned := range l.never {
					if under(indirect, banned) {
						report(spec.Pos(), "%s must not depend on %s, which %s brings in", p.path, indirect, path)
						return
					}
				}
			}
		})
	}
}

func checkDependencies(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		prog.imports(p, func(spec *ast.ImportSpec, path string, local bool) {
			first, _, _ := strings.Cut(path, "/")
			if local || !strings.Contains(first, ".") {
				return // this module or the standard library
			}
			best := ""
			for prefix := range thirdParty {
				if under(path, prefix) && len(prefix) > len(best) {
					best = prefix
				}
			}
			if best == "" {
				report(spec.Pos(), "%s is not an approved dependency", path)
			} else if !slices.Contains(thirdParty[best], p.path) {
				report(spec.Pos(), "%s may only be imported by %s", path, strings.Join(thirdParty[best], ", "))
			}
		})
	}
}

func checkDrawPure(prog *program, report reporter) {
	draw := prog.funcs["(*"+prog.module+"/internal/ui.Game).Draw"]
	prog.reach([]*funcNode{draw}, func(n *funcNode, via string) {
		prog.eachFuncRef(n, func(id *ast.Ident, fn *types.Func) {
			if what := impure(fn); what != "" {
				report(id.Pos(), "Draw() must not %s: %s.%s, via %s", what, fn.Pkg().Name(), fn.Name(), via)
			}
		})
	})
}

// impure says what side effect fn has that Draw() may not have, or "".
func impure(fn *types.Func) string {
	if fn.Pkg() == nil {
		return ""
	}
	name := fn.Name()
	switch path := fn.Pkg().Path(); path {
	case "os":
		if slices.Contains([]string{"Getenv", "LookupEnv", "Getpid", "IsNotExist", "IsExist"}, name) {
			return ""
		}
		return "do I/O"
	case "net", "net/http", "io/ioutil":
		return "do I/O"
	case "io/fs":
		if slices.Contains([]string{"ReadFile", "ReadDir", "Stat", "Glob", "WalkDir", "Open"}, name) {
			return "do I/O"
		}
	case "os/exec":
		return "run a process"
	case "image", "image/png", "image/jpeg", "image/gif", "golang.org/x/image/bmp", "golang.org/x/image/webp":
		if strings.HasPrefix(name, "Decode") {
			return "decode images"
		}
	default:
		if createsTexture(fn) {
			return "create textures"
		}
	}
	return ""
}

func createsTexture(fn *types.Func) bool {
	return (inPackage(fn, ebitenPath) || inPackage(fn, ebitenPath+"/ebitenutil")) &&
		strings.HasPrefix(fn.Name(), "NewImage")
}

func (prog *program) eachFuncRef(n *funcNode, visit func(*ast.Ident, *types.Func)) {
	ast.Inspect(n.body, func(node ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok {
			if fn, ok := n.pkg.info.Uses[id].(*types.Func); ok {
				visit(id, fn)
			}
		}
		return true
	})
}

func checkTextureThread(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		if !under(p.path, "internal/ui") {
			continue
		}
		prog.reach(prog.goroutines(p), func(n *funcNode, via string) {
			prog.eachFuncRef(n, func(id *ast.Ident, fn *types.Func) {
				if createsTexture(fn) {
					report(id.Pos(), "%s runs on a background goroutine, via %s; upload textures in Update()", fn.Name(), via)
				}
			})
		})
	}
}

func checkActorState(prog *program, report reporter) {
	p := prog.lookup("internal/playback")
	if p == nil {
		return
	}
	owned := make(map[types.Type]string)
	for _, name := range []string{"actor", "queue", "gaplessState", "taskSlot"} {
		if obj := p.types.Scope().Lookup(name); obj != nil {
			owned[obj.Type()] = name
		}
	}
	workers := prog.goroutines(p,
		"(*sync.WaitGroup).Go",
		"(*"+p.types.Path()+".taskSlot).start",
	)
	prog.reach(workers, func(n *funcNode, via string) {
		eachWrite(n.body, func(target ast.Expr) {
			// Any field on the way to the written place may be the owned one:
			// a.q.items[i].Title is still actor state.
			for e := target; e != nil; {
				switch x := ast.Unparen(e).(type) {
				case *ast.SelectorExpr:
					if name, ok := owned[deref(n.pkg.info.TypeOf(x.X))]; ok {
						report(target.Pos(), "%s.%s is written outside the actor goroutine, via %s; send a workerMsg instead", name, x.Sel.Name, via)
						return
					}
					e = x.X
				case *ast.IndexExpr:
					e = x.X
				case *ast.StarExpr:
					e = x.X
				default:
					return
				}
			}
		})
	})
}

func deref(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	return types.Unalias(t)
}

// eachWrite visits the operands of assignments, ++ and --, and delete/clear.
func eachWrite(root ast.Node, visit func(ast.Expr)) {
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE {
				for _, lhs := range n.Lhs {
					visit(lhs)
				}
			}
		case *ast.IncDecStmt:
			visit(n.X)
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && (id.Name == "delete" || id.Name == "clear") && len(n.Args) > 0 {
				visit(n.Args[0])
			}
		}
		return true
	})
}

func checkSnapshotReadonly(prog *program, report reporter) {
	playback := prog.lookup("internal/playback")
	if playback == nil {
		return
	}
	obj := playback.types.Scope().Lookup("Snapshot")
	if obj == nil {
		return
	}
	for _, p := range prog.pkgs {
		// sharedQueue reports whether e is snap.Queue, or a slice of it.
		var sharedQueue func(e ast.Expr) bool
		sharedQueue = func(e ast.Expr) bool {
			switch e := ast.Unparen(e).(type) {
			case *ast.SelectorExpr:
				return e.Sel.Name == "Queue" && deref(p.info.TypeOf(e.X)) == obj.Type()
			case *ast.SliceExpr:
				return sharedQueue(e.X)
			}
			return false
		}
		p.inspect(func(n ast.Node) {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 || !sharedQueue(call.Args[0]) {
				return
			}
			name := ""
			if fn := p.callee(call); fn != nil && fn.Pkg() != nil {
				if path := fn.Pkg().Path(); path == "sort" ||
					path == "slices" && slices.Contains([]string{"Sort", "SortFunc", "SortStableFunc", "Reverse", "Delete", "DeleteFunc", "Insert", "Replace", "Compact", "CompactFunc"}, fn.Name()) {
					name = path + "." + fn.Name()
				}
			} else if id, ok := call.Fun.(*ast.Ident); ok && slices.Contains([]string{"append", "copy", "clear"}, id.Name) {
				name = id.Name
			}
			if name != "" {
				report(call.Pos(), "%s modifies the shared Snapshot.Queue; clone it first or send a Command", name)
			}
		})
		for _, f := range p.files {
			eachWrite(f, func(target ast.Expr) {
				for e := target; ; {
					switch x := ast.Unparen(e).(type) {
					case *ast.SelectorExpr:
						e = x.X
						continue
					case *ast.IndexExpr:
						if sharedQueue(x.X) {
							report(target.Pos(), "this writes into the shared Snapshot.Queue; clone it first or send a Command")
						}
						e = x.X
						continue
					}
					return
				}
			})
		}
	}
}

func checkUIAudio(prog *program, report reporter) {
	playback := prog.lookup("internal/playback")
	if playback == nil {
		return
	}
	sink, _ := playback.types.Scope().Lookup("Sink").(*types.TypeName)
	if sink == nil {
		return
	}
	control := make(map[string]bool)
	for ms, i := types.NewMethodSet(sink.Type()), 0; i < ms.Len(); i++ {
		control[ms.At(i).Obj().Name()] = true
	}
	audioPath := prog.module + "/internal/audio"
	banned := []string{"EbitenSink", "NewEbitenSink", "Opener", "DynamicOpener", "NewDynamicOpener", "Open", "Chain", "NewChain"}

	for _, p := range prog.pkgs {
		if !under(p.path, "internal/ui") {
			continue
		}
		p.inspect(func(n ast.Node) {
			switch n := n.(type) {
			case *ast.Ident:
				obj := p.info.Uses[n]
				if obj == nil || obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope() {
					return
				}
				if obj == sink || obj.Pkg().Path() == audioPath && slices.Contains(banned, obj.Name()) {
					report(n.Pos(), "the UI must not use %s.%s; send a playback.Command", obj.Pkg().Name(), obj.Name())
				}
			case *ast.TypeAssertExpr:
				// The UI extends AudioLifecycle with optional interfaces; none
				// of them may bring the playback controls back.
				if n.Type == nil || !isNamed(p.info.TypeOf(n.X), "AudioLifecycle") {
					return
				}
				iface, ok := p.info.TypeOf(n.Type).Underlying().(*types.Interface)
				if !ok {
					return
				}
				for m := range iface.Methods() {
					if control[m.Name()] {
						report(n.Pos(), "the UI must not call the sink's %s; send a playback.Command", m.Name())
						return
					}
				}
			case *ast.TypeSpec:
				if n.Name.Name != "AudioLifecycle" {
					return
				}
				iface, ok := p.info.Defs[n.Name].Type().Underlying().(*types.Interface)
				if !ok {
					return
				}
				for m := range iface.Methods() {
					if control[m.Name()] {
						report(m.Pos(), "AudioLifecycle must not expose the sink's %s; send a playback.Command", m.Name())
					}
				}
			}
		})
	}
}

func isNamed(t types.Type, name string) bool {
	named, ok := deref(t).(*types.Named)
	return ok && named.Obj().Name() == name
}

func checkAudioTeardown(prog *program, report reporter) {
	p := prog.lookup("internal/audio")
	if p == nil {
		return
	}
	obj := p.types.Scope().Lookup("Source")
	if obj == nil {
		return
	}
	source, ok := obj.Type().Underlying().(*types.Interface)
	if !ok {
		return
	}
	isSource := func(t types.Type) bool {
		return t != nil && (types.Implements(t, source) || types.Implements(types.NewPointer(t), source))
	}
	for _, f := range p.files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			// Nodes are visited in source order, so a source counts as closed
			// when its Close comes first. Each stop needs its own Close.
			closed := false
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if d, ok := n.(*ast.DeferStmt); ok {
					if sel, ok := d.Call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Close" {
						return false // runs after the stop, not before
					}
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "Close":
					if isSource(p.info.TypeOf(sel.X)) {
						closed = true
					}
				case "PauseAndStopReading":
					if !closed {
						report(call.Pos(), "close the source before PauseAndStopReading; a stalled read blocks it")
					}
					closed = false
				}
				return true
			})
		}
	}
}

func checkRejectedAPI(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		if under(p.path, "tools") {
			continue // the tables name what they reject
		}
		p.inspect(func(n ast.Node) {
			switch n := n.(type) {
			case *ast.Ident:
				if fn, ok := p.info.Uses[n].(*types.Func); ok {
					if why, ok := rejectedAPI[fn.FullName()]; ok {
						report(n.Pos(), "%s: %s", fn.Name(), why)
					}
				}
			case *ast.BasicLit:
				for text, why := range rejectedText {
					if n.Kind == token.STRING && strings.Contains(n.Value, text) {
						report(n.Pos(), "%s", why)
					}
				}
			case *ast.InterfaceType:
				// The sink holds its player through an interface, which would
				// hide the rejected methods from the check above.
				iface, ok := p.info.TypeOf(n).(*types.Interface)
				if !ok {
					return
				}
				methods := make(map[string]bool)
				for m := range iface.Methods() {
					methods[m.Name()] = true
				}
				if !methods["PauseAndStopReading"] {
					return
				}
				for _, name := range []string{"Close", "SetPosition", "Rewind"} {
					if methods[name] {
						report(n.Pos(), "%s: %s", name, rejectedAPI["(*"+ebitenAudioPath+".Player)."+name])
					}
				}
			}
		})
	}
}

func checkSubprocess(prog *program, report reporter) {
	starters := []string{"os/exec.Command", "os/exec.CommandContext", "os.StartProcess", "syscall.ForkExec", "syscall.Exec", "syscall.StartProcess"}
	for _, p := range prog.pkgs {
		for _, f := range p.files {
			file, _ := filepath.Rel(prog.root, prog.fset.Position(f.Pos()).Filename)
			allowed := slices.Contains(subprocessFiles, filepath.ToSlash(file))
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.Ident:
					if fn, ok := p.info.Uses[n].(*types.Func); ok && !allowed && slices.Contains(starters, fn.FullName()) {
						report(n.Pos(), "%s starts a process outside the approved wrappers; use internal/executil", fn.Name())
					}
				case *ast.CallExpr:
					p.checkShell(n.Args, report)
				case *ast.CompositeLit:
					p.checkShell(n.Elts, report)
				}
				return true
			})
		}
	}
}

// checkShell reports argument lists that contain a shell followed by -c.
func (p *pkg) checkShell(args []ast.Expr, report reporter) {
	for i := 1; i < len(args); i++ {
		if slices.Contains(shells, p.stringConst(args[i-1])) && p.stringConst(args[i]) == "-c" {
			report(args[i-1].Pos(), "never pass a shell string; queries and titles contain quotes and &")
		}
	}
}

func (p *pkg) stringConst(e ast.Expr) string {
	if v := p.info.Types[e].Value; v != nil && v.Kind() == constant.String {
		return constant.StringVal(v)
	}
	return ""
}

func checkBoundedRead(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		p.inspect(func(n ast.Node) {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return
			}
			fn := p.callee(call)
			if fn == nil {
				return
			}
			switch fn.FullName() {
			case "io.ReadAll":
				arg := ast.Unparen(call.Args[0])
				if inner, ok := arg.(*ast.CallExpr); ok {
					if f := p.callee(inner); f != nil && slices.Contains([]string{"io.LimitReader", "net/http.MaxBytesReader"}, f.FullName()) {
						return
					}
				}
				if t := p.info.TypeOf(arg); t != nil && deref(t).String() == "io.LimitedReader" {
					return
				}
				report(call.Pos(), "io.ReadAll without a limit; wrap the reader in io.LimitReader")
			case "os.ReadFile", "io/fs.ReadFile":
				if p.path == "internal/skin" {
					report(call.Pos(), "skin files are untrusted; read them through io.LimitReader")
				}
			}
		})
	}
}

func checkAtomicWrite(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		if p.path == "internal/store" {
			continue
		}
		p.inspect(func(n ast.Node) {
			if id, ok := n.(*ast.Ident); ok {
				if fn, ok := p.info.Uses[id].(*types.Func); ok && slices.Contains(fileWriters, fn.FullName()) {
					report(id.Pos(), "os.%s can leave a partial file; use store.AtomicWriteFile", fn.Name())
				}
			}
		})
	}
}

func checkNoSecretLogs(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		p.inspect(func(n ast.Node) {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return
			}
			fn := p.callee(call)
			if fn == nil || fn.Pkg() == nil {
				return
			}
			switch fn.Pkg().Path() {
			case "log", "log/slog":
			case "fmt":
				if fn.Name() != "Errorf" && !strings.HasPrefix(fn.Name(), "Print") {
					return
				}
			default:
				return
			}
			for _, arg := range call.Args {
				p.reportSecrets(arg, report)
			}
		})
	}
}

func (p *pkg) reportSecrets(arg ast.Expr, report reporter) {
	ast.Inspect(arg, func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		if call, ok := e.(*ast.CallExpr); ok {
			if fn := p.callee(call); fn != nil && slices.Contains(redactors, fn.Name()) {
				return false
			}
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "len" {
				return false
			}
		}
		// Only values leak; a type or a package name does not.
		if tv, ok := p.info.Types[e]; ok && !tv.IsValue() {
			return true
		}
		name := ""
		switch e := e.(type) {
		case *ast.SelectorExpr:
			if e.Sel.Name == "ExpiresAt" {
				return false
			}
			if isNamed(p.info.TypeOf(e.X), "StreamInfo") && e.Sel.Name == "URL" {
				name = "streamURL"
			}
		case *ast.Ident:
			name = e.Name
		}
		t := p.info.TypeOf(e)
		if slices.Contains(secretNames, strings.ToLower(name)) || isNamed(t, "StreamInfo") ||
			t != nil && slices.Contains([]string{"net/http.Header", "net/http.Request", "net/http.Cookie"}, deref(t).String()) {
			report(e.Pos(), "this can leak a signed URL or credentials; drop it or use executil.RedactURLQueries")
			return false
		}
		return true
	})
}

func checkNoAccount(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		if under(p.path, "tools") {
			continue
		}
		p.inspect(func(n ast.Node) {
			switch n := n.(type) {
			case *ast.Ident:
				fn, ok := p.info.Uses[n].(*types.Func)
				if ok && (inPackage(fn, "net/http/cookiejar") ||
					slices.Contains([]string{"(*net/http.Request).AddCookie", "(*net/http.Request).SetBasicAuth"}, fn.FullName())) {
					report(n.Pos(), "%s sends account credentials; only public endpoints are in scope", fn.Name())
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					return
				}
				text, _ := strconv.Unquote(n.Value)
				if strings.EqualFold(text, "Cookie") || strings.EqualFold(text, "Authorization") || strings.HasPrefix(text, "--cookies") {
					report(n.Pos(), "%q sends account credentials; only public endpoints are in scope", text)
				}
			}
		})
	}
}

func checkLiveTestGate(prog *program, report reporter) {
	for _, p := range prog.pkgs {
		for _, f := range p.tests {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil || !strings.HasPrefix(fd.Name.Name, "TestLive") {
					continue
				}
				gated, skips := false, false
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.BasicLit:
						if text, err := strconv.Unquote(n.Value); err == nil && slices.Contains(liveTestGates, text) {
							gated = true
						}
					case *ast.SelectorExpr:
						skips = skips || strings.HasPrefix(n.Sel.Name, "Skip")
					}
					return true
				})
				if !gated || !skips {
					report(fd.Pos(), "%s must skip unless %s is set", fd.Name.Name, strings.Join(liveTestGates, " or "))
				}
			}
		}
	}
}
