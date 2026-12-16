package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// program is the type-checked source of the module's non-test code.
type program struct {
	fset   *token.FileSet
	root   string // module directory
	module string // module path
	pkgs   []*pkg // in dependency order
	byPath map[string]*pkg
	funcs  map[string]*funcNode // by types.Func.FullName
	// impls maps a method name to the module types declaring it, to resolve
	// calls through interfaces.
	impls map[string][]*types.Named
}

type pkg struct {
	path  string // relative to the module, such as "internal/ui"
	types *types.Package
	info  *types.Info
	files []*ast.File
	// tests holds parsed, not type-checked, test files.
	tests []*ast.File
	// imports holds every module package this one depends on, directly or not.
	imports map[string]bool
}

type listedPackage struct {
	ImportPath   string
	Dir          string
	Export       string
	GoFiles      []string
	CgoFiles     []string
	TestGoFiles  []string
	XTestGoFiles []string
	ImportMap    map[string]string
	Module       *struct {
		Path string
		Dir  string
		Main bool
	}
	Error *struct{ Err string }
}

// load type-checks the module packages from source, so that the rules see one
// set of types, and everything else from the compiler's export data.
func load(dir string, patterns []string) (*program, error) {
	listed, err := goList(dir, patterns)
	if err != nil {
		return nil, err
	}

	prog := &program{
		fset:   token.NewFileSet(),
		byPath: make(map[string]*pkg),
		funcs:  make(map[string]*funcNode),
		impls:  make(map[string][]*types.Named),
	}
	exports := make(map[string]string)
	for _, p := range listed {
		exports[p.ImportPath] = p.Export
	}
	external := importer.ForCompiler(prog.fset, "gc", func(path string) (io.ReadCloser, error) {
		file := exports[path]
		if file == "" {
			return nil, fmt.Errorf("no export data for %q", path)
		}
		return os.Open(file)
	})

	for _, p := range listed {
		if p.Module == nil || !p.Module.Main {
			continue
		}
		prog.root, prog.module = p.Module.Dir, p.Module.Path
		if err := prog.check(p, external); err != nil {
			return nil, err
		}
	}
	if len(prog.pkgs) == 0 {
		return nil, fmt.Errorf("no module packages match %s", strings.Join(patterns, " "))
	}
	prog.index()
	return prog, nil
}

func goList(dir string, patterns []string) ([]listedPackage, error) {
	cmd := exec.Command("go", append([]string{"list", "-deps", "-export", "-json", "--"}, patterns...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w\n%s", err, stderr.Bytes())
	}
	var listed []listedPackage
	for dec := json.NewDecoder(bytes.NewReader(raw)); ; {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return listed, nil
		} else if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		if p.Error != nil {
			return nil, fmt.Errorf("%s: %s", p.ImportPath, p.Error.Err)
		}
		listed = append(listed, p)
	}
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

func (prog *program) check(lp listedPackage, external types.Importer) error {
	if len(lp.CgoFiles) > 0 {
		return fmt.Errorf("%s uses cgo, which designlint cannot type-check", lp.ImportPath)
	}
	p := &pkg{
		path:    strings.TrimPrefix(strings.TrimPrefix(lp.ImportPath, prog.module), "/"),
		imports: make(map[string]bool),
		info: &types.Info{
			Types:      make(map[ast.Expr]types.TypeAndValue),
			Defs:       make(map[*ast.Ident]types.Object),
			Uses:       make(map[*ast.Ident]types.Object),
			Selections: make(map[*ast.SelectorExpr]*types.Selection),
		},
	}
	parse := func(names []string) ([]*ast.File, error) {
		var files []*ast.File
		for _, name := range names {
			f, err := parser.ParseFile(prog.fset, filepath.Join(lp.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			files = append(files, f)
		}
		return files, nil
	}
	var err error
	if p.files, err = parse(lp.GoFiles); err != nil {
		return err
	}
	if p.tests, err = parse(append(lp.TestGoFiles, lp.XTestGoFiles...)); err != nil {
		return err
	}

	conf := types.Config{Importer: importerFunc(func(path string) (*types.Package, error) {
		if mapped, ok := lp.ImportMap[path]; ok {
			path = mapped
		}
		if dep, ok := prog.byPath[path]; ok {
			p.imports[dep.path] = true
			for indirect := range dep.imports {
				p.imports[indirect] = true
			}
			return dep.types, nil
		}
		return external.Import(path)
	})}
	if p.types, err = conf.Check(lp.ImportPath, prog.fset, p.files, p.info); err != nil {
		return fmt.Errorf("type-checking %s: %w", lp.ImportPath, err)
	}
	prog.pkgs = append(prog.pkgs, p)
	prog.byPath[lp.ImportPath] = p
	return nil
}

// index records every function body and method for the reachability rules.
func (prog *program) index() {
	for _, p := range prog.pkgs {
		for _, f := range p.files {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				if fn, ok := p.info.Defs[fd.Name].(*types.Func); ok {
					prog.funcs[fn.FullName()] = &funcNode{name: fn.Name(), pkg: p, body: fd.Body}
				}
			}
		}
		for _, name := range p.types.Scope().Names() {
			tn, ok := p.types.Scope().Lookup(name).(*types.TypeName)
			if !ok || tn.IsAlias() {
				continue
			}
			named, ok := tn.Type().(*types.Named)
			if !ok || types.IsInterface(named) || named.TypeParams().Len() > 0 {
				continue
			}
			for ms, i := types.NewMethodSet(types.NewPointer(named)), 0; i < ms.Len(); i++ {
				m := ms.At(i).Obj().Name()
				prog.impls[m] = append(prog.impls[m], named)
			}
		}
	}
}

// lookup returns the package at the module-relative path, or nil.
func (prog *program) lookup(path string) *pkg {
	return prog.byPath[prog.module+"/"+path]
}
