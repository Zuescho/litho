package intconv

import (
	goast "go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestFloatsClampBeforeTheyNarrow pins that no code of the converters, the
// packages [conversionPackages] names, converts a float to an integer and
// then bounds the integer with the min or max builtin: min(int(f), cap).
// Go leaves the conversion of a NaN, an infinity or a float past the
// integer's range to the platform, and amd64
// turns +Inf into the most negative integer, which the min keeps, where
// arm64 saturates: a count a document makes infinite reaches make or a loop
// negative on one machine alone. The bound goes on the float first,
// numeric.ClampInt(f, lo, hi), which rules NaN out. The guard fails on
// each such call, naming the file and line.
func TestFloatsClampBeforeTheyNarrow(t *testing.T) {
	t.Parallel()

	mod := checkedModule(t)
	var covered int
	var offenders []string
	for _, pkg := range mod.packages {
		if len(pkg.files) == 0 || !conversionPackage(mod.fset.Position(pkg.files[0].Pos()).Filename) {
			continue
		}
		n, found := boundedAfterNarrowing(mod.fset, pkg.files, pkg.info)
		covered += n
		offenders = append(offenders, found...)
	}

	slices.Sort(offenders)
	offenders = slices.Compact(offenders)
	for _, o := range offenders {
		t.Errorf("%s", o)
	}

	// A lower bound under what the converters hold, so a guard that stopped seeing
	// conversions fails instead of passing.
	if covered < 150 {
		t.Fatalf("guard saw %d float to integer conversions; it no longer inspects the module", covered)
	}
}

// conversionPackages are the directories under pkg/internal whose packages
// read what a converted document states: its lengths, angles, counts and
// values reach their arithmetic.
var conversionPackages = []string{
	"chart", "convert", "effect", "formula", "layout", "metafile", "numfmt",
	"odf", "officefx", "ooxml", "shape", "svg", "text", "typeset",
}

// conversionPackage reports whether the file named name lies under one of
// [conversionPackages].
func conversionPackage(name string) bool {
	rel, err := filepath.Rel(moduleRoot, name)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, d := range conversionPackages {
		if strings.HasPrefix(rel, "pkg/internal/"+d+"/") {
			return true
		}
	}
	return false
}

// boundedAfterNarrowing returns how many conversions of a float to an
// integer files hold, and the position of each that is an operand of the
// min or max builtin.
func boundedAfterNarrowing(fset *token.FileSet, files []*goast.File, info *types.Info) (int, []string) {
	var count int
	var offenders []string
	for _, f := range files {
		goast.Inspect(f, func(n goast.Node) bool {
			call, ok := n.(*goast.CallExpr)
			if !ok {
				return true
			}
			if floatToInteger(info, call) {
				count++
				return true
			}
			id, ok := goast.Unparen(call.Fun).(*goast.Ident)
			if !ok {
				return true
			}
			if b, ok := info.Uses[id].(*types.Builtin); !ok || b.Name() != "min" && b.Name() != "max" {
				return true
			}
			for _, arg := range call.Args {
				if conv, ok := goast.Unparen(arg).(*goast.CallExpr); ok && floatToInteger(info, conv) {
					offenders = append(offenders, fset.Position(conv.Pos()).String()+": a float narrowed to an integer before "+id.Name+" bounds it; bound the float first")
				}
			}
			return true
		})
	}
	return count, offenders
}

// floatToInteger reports whether call converts a non-constant float operand
// to an integer type.
func floatToInteger(info *types.Info, call *goast.CallExpr) bool {
	fun, ok := info.Types[call.Fun]
	if !ok || !fun.IsType() || len(call.Args) != 1 {
		return false
	}
	to, ok := fun.Type.Underlying().(*types.Basic)
	if !ok || to.Info()&types.IsInteger == 0 {
		return false
	}
	arg := info.Types[call.Args[0]]
	if arg.Value != nil || arg.Type == nil {
		return false
	}
	from, ok := arg.Type.Underlying().(*types.Basic)
	return ok && from.Info()&types.IsFloat != 0
}
