package main

import (
	"go/ast"
	"go/types"
	"slices"
	"strings"
)

// funcNode is a function body in the module's static call graph.
type funcNode struct {
	name string
	pkg  *pkg
	body ast.Node
}

// reach visits every body that may run because of the roots, with the call path
// that leads to it. It over-approximates: mentioning a function counts as
// calling it, and an interface method stands for every module type that
// implements the interface. It does not see through functions stored in
// variables, nor into other modules.
func (prog *program) reach(roots []*funcNode, visit func(n *funcNode, via string)) {
	type step struct {
		node *funcNode
		path []string
	}
	var queue []step
	seen := make(map[ast.Node]bool)
	push := func(n *funcNode, path []string) {
		if n != nil && !seen[n.body] {
			seen[n.body] = true
			queue = append(queue, step{n, append(path[:len(path):len(path)], n.name)})
		}
	}
	for _, r := range roots {
		push(r, nil)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		visit(cur.node, strings.Join(cur.path, " -> "))
		for _, fn := range referencedFuncs(cur.node.pkg, cur.node.body) {
			for _, callee := range prog.callees(fn) {
				push(callee, cur.path)
			}
		}
	}
}

// callees returns the module bodies that a reference to fn may run.
func (prog *program) callees(fn *types.Func) []*funcNode {
	fn = fn.Origin()
	if n, ok := prog.funcs[fn.FullName()]; ok {
		return []*funcNode{n}
	}
	recv := fn.Signature().Recv()
	if recv == nil {
		return nil
	}
	iface, ok := recv.Type().Underlying().(*types.Interface)
	if !ok {
		return nil
	}
	var out []*funcNode
	for _, named := range prog.impls[fn.Name()] {
		ptr := types.NewPointer(named)
		if !types.Implements(ptr, iface) {
			continue
		}
		obj, _, _ := types.LookupFieldOrMethod(ptr, true, named.Obj().Pkg(), fn.Name())
		if m, ok := obj.(*types.Func); ok {
			if n, ok := prog.funcs[m.Origin().FullName()]; ok {
				out = append(out, n)
			}
		}
	}
	return out
}

func referencedFuncs(p *pkg, root ast.Node) []*types.Func {
	var out []*types.Func
	ast.Inspect(root, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if fn, ok := p.info.Uses[id].(*types.Func); ok {
				out = append(out, fn)
			}
		}
		return true
	})
	return out
}

// goroutines returns the bodies p starts on other goroutines: go statements,
// plus function literals handed to a launcher such as (*sync.WaitGroup).Go.
func (prog *program) goroutines(p *pkg, launchers ...string) []*funcNode {
	var out []*funcNode
	p.inspect(func(n ast.Node) {
		var call *ast.CallExpr
		switch n := n.(type) {
		case *ast.GoStmt:
			call = n.Call
			if fn := p.callee(call); fn != nil {
				out = append(out, prog.callees(fn)...)
			}
			if lit, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
				out = append(out, &funcNode{name: "goroutine", pkg: p, body: lit.Body})
			}
		case *ast.CallExpr:
			call = n
			if fn := p.callee(call); fn == nil || !slices.Contains(launchers, fn.FullName()) {
				return
			}
		default:
			return
		}
		for _, arg := range call.Args {
			if lit, ok := ast.Unparen(arg).(*ast.FuncLit); ok {
				out = append(out, &funcNode{name: "goroutine", pkg: p, body: lit.Body})
			} else if fn := p.funcOf(arg); fn != nil {
				out = append(out, prog.callees(fn)...)
			}
		}
	})
	return out
}

// inspect visits every node of the package's non-test files.
func (p *pkg) inspect(visit func(ast.Node)) {
	for _, f := range p.files {
		ast.Inspect(f, func(n ast.Node) bool {
			if n != nil {
				visit(n)
			}
			return true
		})
	}
}

// callee returns the function or method a call names, or nil.
func (p *pkg) callee(call *ast.CallExpr) *types.Func { return p.funcOf(call.Fun) }

func (p *pkg) funcOf(e ast.Expr) *types.Func {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		fn, _ := p.info.Uses[e].(*types.Func)
		return fn
	case *ast.SelectorExpr:
		fn, _ := p.info.Uses[e.Sel].(*types.Func)
		return fn
	case *ast.IndexExpr: // explicit instantiation
		return p.funcOf(e.X)
	}
	return nil
}
