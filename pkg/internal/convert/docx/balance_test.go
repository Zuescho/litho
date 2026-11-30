package docx

import (
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

func TestSplitSpaceRuns(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][]string{
		"a b":         {"a b"},
		"a  b":        {"a", "  ", "b"},
		"   lead":     {"   ", "lead"},
		"x é   y  ":   {"x é", "   ", "y", "  "},
		"one two  ab": {"one two", "  ", "ab"},
	} {
		if got := splitSpaceRuns(in); !slices.Equal(got, want) {
			t.Errorf("splitSpaceRuns(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRuns_BalancedSpaces sets each space of a run of two or more as wide
// as the average character of the run's East Asian face, or of its Latin
// face when it names none, under balanceSingleByteDoubleByteWidth with
// useFELayout: a Microsoft face's stored xAvgCharWidth, or that of a face
// litho has under the name; a lone space keeps its width, and without
// useFELayout, or in a face litho substitutes, no space widens (see
// document.balancedSpaces).
func TestRuns_BalancedSpaces(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, compat, fonts string
		avg                 float64
	}{
		{"latin face", `<w:balanceSingleByteDoubleByteWidth/><w:useFELayout/>`, `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/>`, 821.0 / 2048},
		{"east asian face", `<w:balanceSingleByteDoubleByteWidth/><w:useFELayout/>`, `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="SimSun"/>`, 0.5},
		{"no east asian layout", `<w:balanceSingleByteDoubleByteWidth/>`, `<w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman"/>`, 0},
		{"microsoft face", `<w:balanceSingleByteDoubleByteWidth/><w:useFELayout/>`, `<w:rFonts w:ascii="Verdana" w:hAnsi="Verdana"/>`, 1041.0 / 2048},
		{"face of its own name", `<w:balanceSingleByteDoubleByteWidth/><w:useFELayout/>`, `<w:rFonts w:ascii="Test Sans" w:hAnsi="Test Sans"/>`, 0.5},
		{"substituted face", `<w:balanceSingleByteDoubleByteWidth/><w:useFELayout/>`, `<w:rFonts w:ascii="Cambria" w:hAnsi="Cambria"/>`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			settings := `<w:settings ` + nsDecl + `><w:compat>` + tc.compat + `</w:compat></w:settings>`
			body := `<w:p><w:r><w:rPr>` + tc.fonts + `<w:sz w:val="20"/></w:rPr><w:t xml:space="preserve">a b  c</w:t></w:r></w:p>`
			b := build(t, body, map[string]string{"word/settings.xml": settings})
			texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text })
			var got []string
			for _, n := range texts {
				got = append(got, n.Text)
			}
			if tc.avg == 0 {
				if !slices.Equal(got, []string{"a b  c"}) || texts[0].Style.WordSpacing.Kind == css.Points {
					t.Fatalf("texts %q, want the run whole at its spacing", got)
				}
				return
			}
			if !slices.Equal(got, []string{"a b", "  ", "c"}) {
				t.Fatalf("texts %q, want the run of spaces apart", got)
			}
			if texts[0].Style.WordSpacing.Kind == css.Points {
				t.Errorf("the lone space is spaced %v", texts[0].Style.WordSpacing)
			}
			st := texts[1].Style
			sp := b.d.textWidth(" ", st)
			if got := sp + st.WordSpacing.Value; st.WordSpacing.Kind != css.Points || math.Abs(got-tc.avg*10) > 1e-6 {
				t.Errorf("a space of the run is %.3f wide, want %.3f", got, tc.avg*10)
			}
		})
	}
}
