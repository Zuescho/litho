package intconv

import (
	goast "go/ast"
	"go/token"
	"go/types"
	"slices"
	"testing"
)

// TestProductsOfSizesAreCheckedOrBounded pins that no product of two or more
// non-constant int or uint operands in the shipped code under pkg/ reaches an
// allocation, a slice bound or a 64-bit integer without a check: a width
// times a height times a channel count wraps where int is 32 bits and not
// where it is 64, so a 64-bit build sees nothing go wrong while a 32-bit one
// allocates a short buffer, slices at a wrong offset or panics. The guard
// fails on such a product, naming the file and line, when it feeds, directly
// or through a local variable assigned from it:
//
//   - the length or capacity of make, or the argument of a Grow method or of
//     slices.Grow;
//   - a bound of a slice expression;
//   - a comparison, the bounds check that would refuse it;
//   - a conversion to int64 or uint64, which widens the product after it
//     wrapped.
//
// The allowed forms are [Mul], which refuses a product past int, and a
// same-line comment "fits int: <bound>" (or "fits uint:") on the product,
// naming what keeps it in range. A product with one non-constant operand,
// n*4, is not checked: the guard is about sizes made of several values. A
// factor that reads a loop's counter, row y of y*stride, counts as a
// constant: it is an offset into what the loop walks, whose size is the
// product checked where it is made.
func TestProductsOfSizesAreCheckedOrBounded(t *testing.T) {
	t.Parallel()

	mod := checkedModule(t)
	var covered int
	var offenders []string
	for _, pkg := range mod.packages {
		if pkg.name == "intconv" {
			continue
		}
		covered += pkg.products.n
		offenders = append(offenders, pkg.products.found...)
	}

	slices.Sort(offenders)
	offenders = slices.Compact(offenders)
	for _, o := range offenders {
		t.Errorf("%s: wraps on a 32-bit platform; use intconv.Mul or state the bound in a same-line \"fits int:\" comment", o)
	}

	// A lower bound under what pkg/ holds, so a guard that stopped seeing
	// products fails instead of passing.
	if covered < 200 {
		t.Fatalf("guard saw %d products of sizes; it no longer inspects the module", covered)
	}
}

// uncheckedProducts returns how many products of several non-constant int or
// uint operands reach a sink [TestProductsOfSizesAreCheckedOrBounded] names,
// with [Mul] calls counted too, and the position and text of each product
// that reaches one without a "fits int:" comment on its line.
func uncheckedProducts(fset *token.FileSet, files []*goast.File, info *types.Info) (int, []string) {
	var count int
	var offenders []string
	for _, f := range files {
		marked := map[int]bool{}
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				if fitsMarker.MatchString(c.Text) {
					marked[fset.Position(c.Pos()).Line] = true
				}
			}
		}
		seen := map[*goast.BinaryExpr]bool{}
		report := func(p *goast.BinaryExpr) {
			if seen[p] {
				return
			}
			seen[p] = true
			count++
			pos := fset.Position(p.Pos())
			if !marked[pos.Line] {
				offenders = append(offenders, pos.String()+": "+types.ExprString(p))
			}
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*goast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			checkBody(info, fd.Body, report, func() { count++ })
		}
	}
	return count, offenders
}

// checkBody reports, through report, each product of sizes in body that
// reaches a sink, and counts each [Mul] call through checked. Function
// literals are part of the body: a variable they capture is the enclosing
// function's.
func checkBody(info *types.Info, body *goast.BlockStmt, report func(*goast.BinaryExpr), checked func()) {
	// sources holds, for each local variable, the products its assignments
	// carry, its own or those of the variables they read.
	sources := map[*types.Var][]*goast.BinaryExpr{}
	type assignment struct {
		v   *types.Var
		rhs goast.Expr
	}
	var assignments []assignment
	// counters holds the variables a loop counts with: a range over an
	// integer or a slice, or a for clause that compares its variable.
	counters := map[*types.Var]bool{}
	counter := func(e goast.Expr) {
		if id, ok := e.(*goast.Ident); ok {
			if v, ok := info.Defs[id].(*types.Var); ok {
				counters[v] = true
			}
		}
	}
	assign := func(lhs goast.Expr, rhs goast.Expr) {
		id, ok := goast.Unparen(lhs).(*goast.Ident)
		if !ok {
			return
		}
		obj := info.Defs[id]
		if obj == nil {
			obj = info.Uses[id]
		}
		v, ok := obj.(*types.Var)
		if !ok || v.IsField() || v.Parent() == nil || v.Parent() == v.Pkg().Scope() {
			return
		}
		assignments = append(assignments, assignment{v, rhs})
	}
	goast.Inspect(body, func(n goast.Node) bool {
		switch s := n.(type) {
		case *goast.AssignStmt:
			if len(s.Lhs) == len(s.Rhs) {
				for i := range s.Lhs {
					assign(s.Lhs[i], s.Rhs[i])
				}
			}
		case *goast.ValueSpec:
			if len(s.Names) == len(s.Values) {
				for i := range s.Names {
					assign(s.Names[i], s.Values[i])
				}
			}
		case *goast.RangeStmt:
			if s.Key != nil {
				counter(s.Key)
			}
		case *goast.ForStmt:
			if init, ok := s.Init.(*goast.AssignStmt); ok && s.Cond != nil && len(init.Lhs) == 1 {
				counter(init.Lhs[0])
			}
		case *goast.CallExpr:
			if fn := callee(info, s); fn != nil && fn.FullName() == intconvPath+".Mul" {
				checked()
			}
		}
		return true
	})
	// A fixed point: a variable read in the assignment of another passes its
	// products on.
	for changed := true; changed; {
		changed = false
		for _, a := range assignments {
			for _, p := range productsIn(info, a.rhs, sources, counters) {
				if !slices.Contains(sources[a.v], p) {
					sources[a.v] = append(sources[a.v], p)
					changed = true
				}
			}
		}
	}
	sink := func(e goast.Expr) {
		for _, p := range productsIn(info, e, sources, counters) {
			report(p)
		}
	}
	goast.Inspect(body, func(n goast.Node) bool {
		switch e := n.(type) {
		case *goast.CallExpr:
			if isBuiltin(info, e.Fun, "make") {
				for _, a := range e.Args[1:] {
					sink(a)
				}
				return true
			}
			if fn := callee(info, e); fn != nil && (fn.Name() == "Grow" && len(e.Args) >= 1) {
				sink(e.Args[len(e.Args)-1])
				return true
			}
			if len(e.Args) == 1 && widensTo64(info, e) {
				sink(e.Args[0])
			}
		case *goast.BinaryExpr:
			switch e.Op {
			case token.LSS, token.LEQ, token.GTR, token.GEQ, token.EQL, token.NEQ:
				sink(e.X)
				sink(e.Y)
			}
		case *goast.SliceExpr:
			for _, b := range []goast.Expr{e.Low, e.High, e.Max} {
				if b != nil {
					sink(b)
				}
			}
		}
		return true
	})
}

// productsIn returns the products of sizes e holds and those the variables
// it reads carry in sources. It does not look into function literals or into
// calls other than conversions: what a call returns from a product is its
// own body's to check.
//
// A factor that reads a loop's counter is an offset into what the loop
// walks, row y of a raster: the size that bounds it, the row count times the
// stride, is the product checked where the raster is made, so the factor
// counts as a constant.
func productsIn(info *types.Info, e goast.Expr, sources map[*types.Var][]*goast.BinaryExpr, counters map[*types.Var]bool) []*goast.BinaryExpr {
	var found []*goast.BinaryExpr
	goast.Inspect(e, func(n goast.Node) bool {
		switch x := n.(type) {
		case *goast.FuncLit:
			return false
		case *goast.CallExpr:
			if tv, ok := info.Types[x.Fun]; ok && tv.IsType() {
				return true
			}
			// The builtins whose result is one of their operands.
			if isBuiltin(info, x.Fun, "min") || isBuiltin(info, x.Fun, "max") {
				return true
			}
			return false
		case *goast.Ident:
			if v, ok := info.Uses[x].(*types.Var); ok {
				found = append(found, sources[v]...)
			}
		case *goast.BinaryExpr:
			if isSizeProduct(info, x, counters) {
				found = append(found, x)
				return false
			}
		}
		return true
	})
	return found
}

// isSizeProduct reports whether e is a product of platform-width integers
// with at least two non-constant factors, counted across a chain of
// multiplications.
func isSizeProduct(info *types.Info, e *goast.BinaryExpr, counters map[*types.Var]bool) bool {
	if e.Op != token.MUL {
		return false
	}
	tv := info.Types[e]
	if tv.Value != nil || tv.Type == nil || !platformWidth(tv.Type) {
		return false
	}
	var factors int
	var walk func(goast.Expr)
	walk = func(x goast.Expr) {
		x = goast.Unparen(x)
		if b, ok := x.(*goast.BinaryExpr); ok && b.Op == token.MUL {
			walk(b.X)
			walk(b.Y)
			return
		}
		if info.Types[x].Value == nil && !readsCounter(info, x, counters) {
			factors++
		}
	}
	walk(e)
	return factors >= 2
}

// readsCounter reports whether e reads one of counters.
func readsCounter(info *types.Info, e goast.Expr, counters map[*types.Var]bool) bool {
	var reads bool
	goast.Inspect(e, func(n goast.Node) bool {
		if id, ok := n.(*goast.Ident); ok {
			if v, ok := info.Uses[id].(*types.Var); ok && counters[v] {
				reads = true
			}
		}
		return !reads
	})
	return reads
}

// widensTo64 reports whether call converts its operand to int64 or uint64.
func widensTo64(info *types.Info, call *goast.CallExpr) bool {
	fun, ok := info.Types[call.Fun]
	if !ok || !fun.IsType() {
		return false
	}
	b, ok := fun.Type.Underlying().(*types.Basic)
	return ok && (b.Kind() == types.Int64 || b.Kind() == types.Uint64)
}

// isBuiltin reports whether fun names the builtin name.
func isBuiltin(info *types.Info, fun goast.Expr, name string) bool {
	id, ok := goast.Unparen(fun).(*goast.Ident)
	if !ok {
		return false
	}
	b, ok := info.Uses[id].(*types.Builtin)
	return ok && b.Name() == name
}
