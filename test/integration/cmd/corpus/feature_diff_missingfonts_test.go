package main

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestDiffCompare_CountsReplacedFonts checks that a fixture whose
// conversion drew a missing family in a family without its widths counts 1
// in missing_fonts_incompatible, whatever its verdict, one whose families
// all had a compatible stand-in 0, and that the count is an inventory the
// baseline does not gate.
func TestDiffCompare_CountsReplacedFonts(t *testing.T) {
	t.Parallel()
	f := newDiffFeature()
	const scores = `"scores":{"pages":1,"text_f1":1,"link_recall":1,"layout":1,"strict":1,"outline_recall":1}`
	for _, tc := range []struct {
		name, out string
		want      int
	}{
		{"pass", `{"outcome":"pass",` + scores + `,"replaced_fonts":["Gill Sans MT"]}`, 1},
		{"fail", `{"outcome":"fail",` + scores + `,"replaced_fonts":["Gill Sans MT"]}`, 1},
		{"reference fonts missing", `{"outcome":"fail",` + scores + `,"reference_fonts_missing":["Aptos"],"replaced_fonts":["Aptos"]}`, 1},
		{"dead end", `{"outcome":"fail",` + scores + `,"dead_end":{"kind":"reference","note":"n"},"replaced_fonts":["Aptos"]}`, 1},
		{"none", `{"outcome":"pass",` + scores + `}`, 0},
	} {
		v := f.Compare("doc", []byte(tc.out))
		if n, ok := v.Metrics[metricMissingFonts]; !ok || n != tc.want {
			t.Errorf("%s: %s = %d, %v, want %d", tc.name, metricMissingFonts, n, ok, tc.want)
		}
	}
	if !uncomparedMetrics[metricMissingFonts] || costMetrics[metricMissingFonts] {
		t.Error("missing_fonts_incompatible must be an ungated inventory")
	}
	got := replacedFonts([]models.MissingFont{{Family: "Calibri", Replacement: "Carlito", Compatible: true}, {Family: "Gill Sans MT", Replacement: "Noto Sans"}})
	if !slices.Equal(got, []string{"Gill Sans MT"}) {
		t.Errorf("replacedFonts = %q, want the incompatible family alone", got)
	}
}
