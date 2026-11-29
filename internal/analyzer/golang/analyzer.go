package golang

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"

	"github.com/dabeeduu/hx-flow/internal/flow"
)

const loadMode = packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
	packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps

type funcInfo struct {
	pkg  *packages.Package
	decl *ast.FuncDecl
	obj  *types.Func
}

type Analyzer struct {
	fset  *token.FileSet
	typed []*packages.Package
	funcs map[string]funcInfo

	warnings []string

	mu        sync.Mutex
	indexOnce sync.Once
	index     *flow.Index
}

func (a *Analyzer) Warnings() []string { return a.warnings }

func Load(dir string) (*Analyzer, error) {
	cfg := &packages.Config{Mode: loadMode, Dir: dir}
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return nil, fmt.Errorf("load packages: %w", err)
	}
	a := &Analyzer{funcs: map[string]funcInfo{}}
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			a.warnings = append(a.warnings, fmt.Sprintf("package %s: %v", pkg.PkgPath, pkg.Errors[0]))
		}
		if pkg.Types == nil || pkg.TypesInfo == nil {
			continue
		}
		a.fset = pkg.Fset
		a.typed = append(a.typed, pkg)
		a.indexFuncs(pkg)
	}
	return a, nil
}

func (a *Analyzer) indexFuncs(pkg *packages.Package) {
	for _, file := range pkg.Syntax {
		for _, d := range file.Decls {
			decl, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			obj, ok := pkg.TypesInfo.Defs[decl.Name].(*types.Func)
			if !ok {
				continue
			}
			a.funcs[obj.FullName()] = funcInfo{pkg: pkg, decl: decl, obj: obj}
		}
	}
}

func (a *Analyzer) EnclosingFunc(file string, line int) (flow.Symbol, error) {
	want := flow.CanonicalPath(file)
	for _, info := range a.funcs {
		pos := a.fset.Position(info.decl.Pos())
		if flow.CanonicalPath(pos.Filename) != want {
			continue
		}
		start, end := pos.Line, a.fset.Position(info.decl.End()).Line
		if line >= start && line <= end {
			return a.symbolOf(info.obj, info.pkg.Types), nil
		}
	}
	return flow.Symbol{}, fmt.Errorf("no function at %s:%d", file, line)
}

func (a *Analyzer) Calls(sym flow.Symbol) ([]flow.CallSite, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	info, ok := a.funcs[sym.ID]
	if !ok {
		return nil, fmt.Errorf("unknown function %q", sym.ID)
	}
	if info.decl.Body == nil {
		return nil, nil
	}
	type located struct {
		end  token.Pos
		site flow.CallSite
	}
	var found []located
	callFuns := map[ast.Expr]bool{}
	selectorNames := map[*ast.Ident]bool{}
	// Function literals are walked too: closures count as part of their enclosing function.
	ast.Inspect(info.decl.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			callFuns[unwrapCallee(n.Fun)] = true
			if site, ok := a.callSiteOf(info, n); ok {
				found = append(found, located{n.End(), site})
			}
		case *ast.SelectorExpr:
			selectorNames[n.Sel] = true
			if site, ok := a.valueRefOf(info, n, callFuns[n]); ok {
				found = append(found, located{n.End(), site})
			}
		case *ast.Ident:
			if site, ok := a.valueRefOf(info, n, callFuns[n] || selectorNames[n]); ok {
				found = append(found, located{n.End(), site})
			}
		}
		return true
	})
	// End position order approximates evaluation order: arguments and receivers before the call.
	sort.SliceStable(found, func(i, j int) bool { return found[i].end < found[j].end })
	calls := make([]flow.CallSite, len(found))
	for i, f := range found {
		calls[i] = f.site
	}
	return calls, nil
}

func (a *Analyzer) References(sym flow.Symbol) ([]flow.Reference, error) {
	return a.Index().References(sym)
}

// Index analyzes every function once; the result is shared by all callers.
func (a *Analyzer) Index() *flow.Index {
	a.indexOnce.Do(func() {
		ids := make([]string, 0, len(a.funcs))
		for id := range a.funcs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		funcs := make([]flow.IndexedFunc, 0, len(ids))
		for _, id := range ids {
			info := a.funcs[id]
			sym := a.symbolOf(info.obj, info.pkg.Types)
			calls, _ := a.Calls(sym)
			funcs = append(funcs, flow.IndexedFunc{Symbol: sym, Calls: calls})
		}
		a.index = flow.NewIndex("", funcs, a.warnings)
	})
	return a.index
}

func (a *Analyzer) valueRefOf(caller funcInfo, expr ast.Expr, isCallee bool) (flow.CallSite, bool) {
	if isCallee {
		return flow.CallSite{}, false
	}
	callee, selection := calleeOf(caller.pkg.TypesInfo, expr)
	fn, ok := callee.(*types.Func)
	if !ok {
		return flow.CallSite{}, false
	}
	site := a.newCallSite(caller, expr)
	a.resolveTargets(&site, fn, selection, caller.pkg.Types)
	if site.DispatchKind == flow.DispatchStatic {
		site.DispatchKind = flow.DispatchValue
	}
	return site, true
}

func (a *Analyzer) newCallSite(caller funcInfo, expr ast.Expr) flow.CallSite {
	pos := a.fset.Position(expr.Pos())
	return flow.CallSite{
		CallerID: caller.obj.FullName(),
		Expr:     types.ExprString(expr),
		File:     pos.Filename,
		Line:     pos.Line,
	}
}

func (a *Analyzer) callSiteOf(caller funcInfo, call *ast.CallExpr) (flow.CallSite, bool) {
	tinfo := caller.pkg.TypesInfo
	fun := unwrapCallee(call.Fun)
	if tv, ok := tinfo.Types[fun]; ok && tv.IsType() {
		return flow.CallSite{}, false // conversion, not a call
	}
	site := a.newCallSite(caller, call)
	callee, selection := calleeOf(tinfo, fun)
	switch obj := callee.(type) {
	case *types.Builtin:
		return flow.CallSite{}, false
	case *types.Func:
		a.resolveTargets(&site, obj, selection, caller.pkg.Types)
	default:
		site.DispatchKind = flow.DispatchDynamic
		site.ResolutionStatus = flow.Unresolved
	}
	return site, true
}

func (a *Analyzer) resolveTargets(site *flow.CallSite, fn *types.Func, selection *types.Selection, rel *types.Package) {
	if iface := interfaceReceiver(selection); iface != nil {
		site.DispatchKind = flow.DispatchInterface
		site.Targets = a.implementations(iface, fn.Name(), rel)
		site.ResolutionStatus = flow.Candidates
		if len(site.Targets) == 0 {
			site.ResolutionStatus = flow.Unresolved
		}
		return
	}
	site.DispatchKind = flow.DispatchStatic
	site.ResolutionStatus = flow.Resolved
	site.Targets = []flow.Symbol{a.symbolOf(fn, rel)}
}

func unwrapCallee(fun ast.Expr) ast.Expr {
	for {
		switch e := fun.(type) {
		case *ast.ParenExpr:
			fun = e.X
		case *ast.IndexExpr: // generic instantiation f[T](...)
			fun = e.X
		case *ast.IndexListExpr:
			fun = e.X
		default:
			return fun
		}
	}
}

func calleeOf(tinfo *types.Info, fun ast.Expr) (types.Object, *types.Selection) {
	switch e := fun.(type) {
	case *ast.Ident:
		return tinfo.Uses[e], nil
	case *ast.SelectorExpr:
		if sel, ok := tinfo.Selections[e]; ok {
			return sel.Obj(), sel
		}
		return tinfo.Uses[e.Sel], nil // package-qualified identifier
	}
	return nil, nil
}

func interfaceReceiver(sel *types.Selection) *types.Interface {
	if sel == nil || sel.Kind() != types.MethodVal {
		return nil
	}
	iface, _ := sel.Recv().Underlying().(*types.Interface)
	return iface
}

func (a *Analyzer) implementations(iface *types.Interface, method string, rel *types.Package) []flow.Symbol {
	var targets []flow.Symbol
	for _, pkg := range a.typed {
		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			tn, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || types.IsInterface(tn.Type()) || a.isTestFile(tn.Pos()) {
				continue
			}
			for _, t := range []types.Type{tn.Type(), types.NewPointer(tn.Type())} {
				if !types.Implements(t, iface) {
					continue
				}
				if fn, ok := lookupMethod(t, pkg.Types, method); ok {
					targets = append(targets, a.symbolOf(fn, rel))
					break
				}
			}
		}
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Name < targets[j].Name })
	return targets
}

func lookupMethod(t types.Type, pkg *types.Package, name string) (*types.Func, bool) {
	obj, _, _ := types.LookupFieldOrMethod(t, true, pkg, name)
	fn, ok := obj.(*types.Func)
	return fn, ok
}

func (a *Analyzer) isTestFile(pos token.Pos) bool {
	return strings.HasSuffix(a.fset.Position(pos).Filename, "_test.go")
}

func (a *Analyzer) symbolOf(fn *types.Func, rel *types.Package) flow.Symbol {
	pos := a.fset.Position(fn.Pos())
	sym := flow.Symbol{
		ID:        fn.FullName(),
		Name:      displayName(fn, rel),
		File:      pos.Filename,
		StartLine: pos.Line,
		EndLine:   pos.Line,
	}
	if info, ok := a.funcs[sym.ID]; ok {
		sym.StartLine = a.fset.Position(info.decl.Pos()).Line
		sym.EndLine = a.fset.Position(info.decl.End()).Line
	}
	return sym
}

func displayName(fn *types.Func, rel *types.Package) string {
	qualify := func(p *types.Package) string {
		if p == rel {
			return ""
		}
		return p.Name()
	}
	if recv := fn.Type().(*types.Signature).Recv(); recv != nil {
		return fmt.Sprintf("(%s).%s", types.TypeString(recv.Type(), qualify), fn.Name())
	}
	if fn.Pkg() == nil || fn.Pkg() == rel {
		return fn.Name()
	}
	return fn.Pkg().Name() + "." + fn.Name()
}
