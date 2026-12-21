package intconv

import (
	"errors"
	"fmt"
	goast "go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// moduleRoot is the module directory, from this package's directory.
const moduleRoot = "../../.."

// modulePath is the import path of [moduleRoot].
const modulePath = "github.com/gotenberg/litho"

// fitsMarker is the comment that vouches for a narrowing conversion: it names
// the bound that keeps the value within a 32-bit int or uint.
var fitsMarker = regexp.MustCompile(`//.*\bfits u?int:`)

// TestNarrowingConversionsAreClampedOrBounded pins that no conversion in the
// shipped code under pkg/ silently wraps on a 32-bit platform: every int64, uint64,
// uint32 or uint value converted to int, and every int64 or uint64 value
// converted to uint, goes through [Clamp] or carries a same-line comment
// "fits int: <bound>" (or "fits uint:") that names what keeps it in range.
// A 64-bit build never wraps those conversions, so neither the tests nor the
// linters see a 32-bit one go wrong. The cmd/gen-* generators run on a
// developer's machine only, and cannot import this package.
//
// The guard type-checks every package from source, so it states a lower bound
// on what it saw: a failed type check leaves every operand untyped and would
// pass silently.
func TestNarrowingConversionsAreClampedOrBounded(t *testing.T) {
	t.Parallel()

	mod := checkedModule(t)
	var covered int
	var offenders []string
	for _, pkg := range mod.packages {
		if pkg.name == "intconv" {
			continue
		}
		covered += pkg.narrowing.n
		offenders = append(offenders, pkg.narrowing.found...)
	}

	slices.Sort(offenders)
	for _, o := range offenders {
		t.Errorf("%s: narrows on a 32-bit platform; use intconv.Clamp or state the bound in a same-line \"fits int:\" comment", o)
	}

	// Lower bounds under what pkg/ holds, so a guard that stopped seeing
	// packages or conversions fails instead of passing.
	if len(mod.packages) < 60 || covered < 300 {
		t.Fatalf("guard saw %d packages and %d clamped or narrowing conversions; it no longer inspects the module", len(mod.packages), covered)
	}
}

// checkedPackage is what the guards found in one package of the shipped
// code under pkg/, parsed with its comments and type-checked from source.
// The guards read each package as it is checked, so that the syntax and
// type information of one package at a time are held, not the module's.
type checkedPackage struct {
	name string
	// firstFile names the package's first file, "" when it has none.
	firstFile string
	// narrowing, bounded, parses and products are what
	// [narrowingConversions], [boundedAfterNarrowing], [widthDependentParses]
	// and [uncheckedProducts] return for the package's files.
	narrowing, bounded, parses, products guardResult
}

// guardResult is what one guard counted in a package and the offenders it
// found there.
type guardResult struct {
	n     int
	found []string
}

// module is every package under pkg/, type-checked once for the guards of
// this package.
type module struct {
	fset     *token.FileSet
	packages []checkedPackage
	err      error
}

var (
	moduleOnce sync.Once
	moduleMemo module
)

// checkedModule type-checks the non-test files of every package under pkg/,
// once for all the guards that read them. The cmd/gen-* generators run on a
// developer's machine only, and cannot import this package.
//
// A failed type check fails the guard: it would leave every operand untyped
// and let the guards pass silently.
func checkedModule(t *testing.T) *module {
	t.Helper()
	moduleOnce.Do(func() {
		moduleMemo.fset = token.NewFileSet()
		moduleMemo.err = typeCheckModule(&moduleMemo)
	})
	if moduleMemo.err != nil {
		t.Fatal(moduleMemo.err)
	}
	return &moduleMemo
}

// typeCheckModule fills m with the packages under pkg/.
func typeCheckModule(m *module) error {
	im := &moduleImporter{
		fset:    m.fset,
		others:  importer.ForCompiler(m.fset, "source", nil).(types.ImporterFrom),
		checked: map[string]*checkedPackage{},
		outside: map[string]*types.Package{},
	}
	root := filepath.Join(moduleRoot, "pkg")
	return filepath.WalkDir(root, func(dir string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if name := d.Name(); dir != root && (name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(moduleRoot, dir)
		if err != nil {
			return err
		}
		pkg, err := im.check(path.Join(modulePath, filepath.ToSlash(rel)))
		if err != nil || pkg == nil {
			return err
		}
		m.packages = append(m.packages, *pkg)
		return nil
	})
}

// moduleImporter type-checks each package of the module once, from source
// and with its [types.Info], whether a guard walks to it or a package
// imports it; it reads every other package through others, once a path.
// A source importer alone would type-check the module's packages a second
// time, without their Info, and resolve each import of each package anew.
type moduleImporter struct {
	fset    *token.FileSet
	others  types.ImporterFrom
	checked map[string]*checkedPackage
	outside map[string]*types.Package
	// types holds the checked packages of the module by import path.
	types map[string]*types.Package
}

// Import implements [types.Importer].
func (im *moduleImporter) Import(importPath string) (*types.Package, error) {
	return im.ImportFrom(importPath, "", 0)
}

// ImportFrom implements [types.ImporterFrom]: the module's packages are
// checked by [moduleImporter.check], the others read once a path, the
// module holding one version of each.
func (im *moduleImporter) ImportFrom(importPath, dir string, mode types.ImportMode) (*types.Package, error) {
	if importPath == modulePath || strings.HasPrefix(importPath, modulePath+"/") {
		if _, err := im.check(importPath); err != nil {
			return nil, err
		}
		return im.types[importPath], nil
	}
	if p, ok := im.outside[importPath]; ok {
		return p, nil
	}
	p, err := im.others.ImportFrom(importPath, dir, mode)
	if err != nil {
		return nil, err
	}
	im.outside[importPath] = p
	return p, nil
}

// check parses and type-checks the non-test files of the module's package
// importPath, once; it returns nil for a directory without Go files.
func (im *moduleImporter) check(importPath string) (*checkedPackage, error) {
	if pkg, ok := im.checked[importPath]; ok {
		return pkg, nil
	}
	dir := filepath.Join(moduleRoot, filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(importPath, modulePath), "/")))
	bp, err := build.Default.ImportDir(dir, 0)
	if _, ok := errors.AsType[*build.NoGoError](err); ok {
		im.checked[importPath] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []*goast.File
	for _, name := range bp.GoFiles {
		f, err := parser.ParseFile(im.fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	info := &types.Info{
		Types:      map[goast.Expr]types.TypeAndValue{},
		Defs:       map[*goast.Ident]types.Object{},
		Uses:       map[*goast.Ident]types.Object{},
		Selections: map[*goast.SelectorExpr]*types.Selection{},
	}
	conf := types.Config{Importer: im}
	tp, err := conf.Check(importPath, im.fset, files, info)
	if err != nil {
		return nil, fmt.Errorf("type-check %s: %w", importPath, err)
	}
	if im.types == nil {
		im.types = map[string]*types.Package{}
	}
	im.types[importPath] = tp
	pkg := &checkedPackage{name: bp.Name}
	if len(files) > 0 {
		pkg.firstFile = im.fset.Position(files[0].Pos()).Filename
	}
	pkg.narrowing.n, pkg.narrowing.found = narrowingConversions(im.fset, files, info)
	pkg.bounded.n, pkg.bounded.found = boundedAfterNarrowing(im.fset, files, info)
	pkg.parses.n, pkg.parses.found = widthDependentParses(im.fset, files, info)
	pkg.products.n, pkg.products.found = uncheckedProducts(im.fset, files, info)
	im.checked[importPath] = pkg
	return pkg, nil
}

// narrowingConversions returns how many narrowing conversions and
// [Clamp] calls files hold, and the position and text of each conversion
// neither marked nor clamped.
func narrowingConversions(fset *token.FileSet, files []*goast.File, info *types.Info) (int, []string) {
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
		goast.Inspect(f, func(n goast.Node) bool {
			call, ok := n.(*goast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			if types.ExprString(call.Fun) == "intconv.Clamp" {
				count++
				return true
			}
			if !narrows(info, call) {
				return true
			}
			count++
			pos := fset.Position(call.Pos())
			if !marked[pos.Line] {
				offenders = append(offenders, pos.String()+": "+types.ExprString(call))
			}
			return true
		})
	}
	return count, offenders
}

// narrows reports whether call converts a non-constant operand to int or uint
// from a type a 32-bit int or uint cannot hold every value of.
func narrows(info *types.Info, call *goast.CallExpr) bool {
	fun, ok := info.Types[call.Fun]
	if !ok || !fun.IsType() {
		return false
	}
	to, ok := fun.Type.Underlying().(*types.Basic)
	if !ok {
		return false
	}
	arg := info.Types[call.Args[0]]
	if arg.Value != nil || arg.Type == nil {
		return false
	}
	from, ok := arg.Type.Underlying().(*types.Basic)
	if !ok {
		return false
	}
	switch to.Kind() {
	case types.Int:
		return from.Kind() == types.Int64 || from.Kind() == types.Uint64 || from.Kind() == types.Uint32 || from.Kind() == types.Uint
	case types.Uint:
		return from.Kind() == types.Int64 || from.Kind() == types.Uint64
	}
	return false
}
