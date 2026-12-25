package office

import (
	"errors"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestBand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                 string
		margin, edge, height float64
		at, content          float64
	}{
		{"fits", 72, 36, 14, 36, 72},
		{"fills the margin", 50, 36, 14, 36, 50},
		{"moves toward the edge", 40, 36, 14, 26, 40},
		{"reaches the edge", 14, 36, 14, 0, 14},
		{"pushes the content", 5, 36, 14, 0, 14},
		{"no margin", 0, 0, 14, 0, 14},
		{"no header", 0, 36, 0, 0, 0},
	} {
		if at, content := Band(tc.margin, tc.edge, tc.height); at != tc.at || content != tc.content {
			t.Errorf("%s: at %v, content %v, want %v and %v", tc.name, at, content, tc.at, tc.content)
		}
	}
}

func TestPageMargins_Apply(t *testing.T) {
	t.Parallel()
	own := [4]float64{1, 2, 3, 4}
	if got := (PageMargins{Points: [4]float64{9, 9, 9, 9}}).Apply(own); got != own {
		t.Errorf("no side set: %v, want the file's %v", got, own)
	}
	m := PageMargins{Set: [4]bool{css.Top: true, css.Left: true}}
	m.Points[css.Left] = 8
	if got, want := m.Apply(own), [4]float64{0, 2, 3, 8}; got != want {
		t.Errorf("top and left set: %v, want %v", got, want)
	}
}

func TestOptions_ValidatePageSetup(t *testing.T) {
	t.Parallel()
	margin := func(v float64) PageMargins {
		return PageMargins{Points: [4]float64{css.Right: v}, Set: [4]bool{css.Right: true}}
	}
	for name, tc := range map[string]struct {
		opts Options
		ok   bool
	}{
		"zero margin":     {Options{Margins: margin(0)}, true},
		"negative margin": {Options{Margins: margin(-1)}, false},
		"NaN margin":      {Options{Margins: margin(math.NaN())}, false},
		"infinite margin": {Options{Margins: margin(math.Inf(1))}, false},
		"fit across":      {Options{FitToPages: PageFit{Wide: 1}}, true},
		"negative fit":    {Options{FitToPages: PageFit{Wide: 1, Tall: -1}}, false},
		"fit on one page": {Options{FitToPages: PageFit{Tall: 1}, SinglePageSheets: true}, false},
	} {
		if err := tc.opts.Validate(); tc.ok != (err == nil) || !tc.ok && !errors.Is(err, typeset.ErrInvalidOptions) {
			t.Errorf("%s: %v, want valid %v", name, err, tc.ok)
		}
	}
}
