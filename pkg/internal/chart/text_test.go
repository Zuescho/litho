package chart

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestStackLetters breaks a stacked text into columns between words, a
// word longer than a column between its letters, a space inside a column
// taking a cell and the spaces that end a column dropped.
func TestStackLetters(t *testing.T) {
	rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: &Chart{}}
	st := TextStyle{Size: 10}
	pitch := officeStackPitch * 10
	for _, tc := range []struct {
		text string
		rows int
		want []string
	}{
		{"Vertical Title", 11, []string{"Vertical", "Title"}},
		{"Border Color & Style", 11, []string{"Border", "Color &", "Style"}},
		{"Text Direction", 2, []string{"Te", "xt", "Di", "re", "ct", "io", "n"}},
		{"Up\nDown", 11, []string{"Up", "Down"}},
	} {
		b := rd.stackLetters(tc.text, st, float64(float64(tc.rows)*pitch)+0.5)
		if b == nil {
			t.Fatalf("%q: no block", tc.text)
		}
		var got []string
		for _, col := range b.cols {
			s := ""
			for _, l := range col {
				for _, r := range l.Runs {
					s += textOf(r)
				}
				if len(l.Runs) == 0 {
					s += " "
				}
			}
			got = append(got, s)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%q in %d rows: columns %q, want %q", tc.text, tc.rows, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%q in %d rows: columns %q, want %q", tc.text, tc.rows, got, tc.want)
				break
			}
		}
		tallest := 0
		for _, w := range tc.want {
			tallest = max(tallest, len([]rune(w)))
		}
		if math.Abs(b.w-float64(len(tc.want))*pitch) > 1e-9 || math.Abs(b.h-float64(tallest)*pitch) > 1e-9 {
			t.Errorf("%q: block %.2f by %.2f, want %d columns by %d cells of %.2f", tc.text, b.w, b.h, len(tc.want), tallest, pitch)
		}
	}
}

// TestRender_StackedAxisTitle sets the title of a value axis whose body
// stacks its letters one over the next, its columns officeStackPitch ems
// apart from left to right, a shorter column centred on the tallest.
func TestRender_StackedAxisTitle(t *testing.T) {
	c := officeChart(1, 2, 3)
	c.Axes[1].Title = &Title{Text: "ABCDEFGH IJKL", Style: TextStyle{Size: 10}, Upright: true, Stacked: true}
	frags := Render(context.Background(), ahem(t), c, chartRect)
	at := map[string]typeset.Point{}
	walk(frags, 0, func(f typeset.Fragment, _ int) {
		if tx, ok := f.(*typeset.Text); ok && len(tx.Glyphs) == 1 && tx.Glyphs[0].Text >= "A" && tx.Glyphs[0].Text <= "L" {
			at[tx.Glyphs[0].Text] = tx.Origin
		}
	})
	if len(at) != 12 {
		t.Fatalf("letters %v, want A to L each drawn alone", at)
	}
	pitch := officeStackPitch * 10
	if d := at["B"].Y - at["A"].Y; math.Abs(d-pitch) > 0.01 || at["B"].X != at["A"].X {
		t.Errorf("B %.2f under A, at x %.2f and %.2f: want %.2f under, in one column", d, at["B"].X, at["A"].X, pitch)
	}
	if d := at["I"].X - at["A"].X; math.Abs(d-pitch) > 0.01 {
		t.Errorf("second column %.2f right of the first, want %.2f", d, pitch)
	}
	if d := at["I"].Y - at["A"].Y; math.Abs(d-2*pitch) > 0.01 {
		t.Errorf("second column starts %.2f under the first, want %.2f: four cells centred on eight", d, 2*pitch)
	}
}

// TestRender_OfficeUnderline draws an underlined title's line with a bar
// as wide as its letters, in the text's colour: for Calibri at its
// underline rounded to the grid of the application that prints the chart
// (Excel 2.28 points under the baseline and 1.32 thick at 20 points, Word
// 2.25 and 1.25, PowerPoint 2.16 and 1.44), for a face whose underline
// was not measured and under LibreOffice's rules officeUnderlineGap ems
// under its baseline, officeUnderlineThickness ems thick; a title without
// underline draws none.
func TestRender_OfficeUnderline(t *testing.T) {
	ink := typeset.Color{R: 0.5, A: 1}
	for _, tc := range []struct {
		name, face       string
		under, word, ppt bool
		libre            bool
		gap, thick       float64
	}{
		{name: "excel calibri", face: "Calibri", under: true, gap: 2.28, thick: 1.32},
		{name: "word calibri", face: "Calibri", under: true, word: true, gap: 2.25, thick: 1.25},
		{name: "powerpoint calibri", face: "Calibri", under: true, ppt: true, gap: 2.16, thick: 1.44},
		{name: "unmeasured face", face: "Ahem", under: true, gap: officeUnderlineGap * 20, thick: officeUnderlineThickness * 20},
		{name: "libreoffice calibri", face: "Calibri", under: true, libre: true, gap: officeUnderlineGap * 20, thick: officeUnderlineThickness * 20},
		{name: "none", face: "Calibri"},
	} {
		c := officeChart(1, 2, 3)
		c.Word, c.PowerPoint = tc.word, tc.ppt
		if tc.libre {
			c.Rules = LibreOfficeRules
		}
		c.Title = &Title{Text: "AB", Style: TextStyle{Families: []string{tc.face}, Size: 20, Color: ink, Underline: tc.under}}
		frags := Render(context.Background(), ahem(t), c, chartRect)
		var base typeset.Point
		walk(frags, 0, func(f typeset.Fragment, _ int) {
			if tx, ok := f.(*typeset.Text); ok && textOf(tx) == "AB" {
				base = tx.Origin
			}
		})
		bars := paths(frags, ink)
		if !tc.under {
			if len(bars) != 0 {
				t.Errorf("%s: %d paths in the title's colour", tc.name, len(bars))
			}
			continue
		}
		if len(bars) != 1 {
			t.Fatalf("%s: %d paths in the title's colour, want 1", tc.name, len(bars))
		}
		b := bounds(bars[0])
		if math.Abs(b.X-base.X) > 1e-6 || math.Abs(b.Width-40) > 1e-6 || math.Abs(b.Y-base.Y-tc.gap) > 1e-6 || math.Abs(b.Height-tc.thick) > 1e-6 {
			t.Errorf("%s: underline %+v under the baseline at %+v, want 40 wide, %.3f below, %.3f thick", tc.name, b, base, tc.gap, tc.thick)
		}
	}
}

// TestRender_OfficeNoLigatures sets chart text letter by letter under
// Office's rules and with the face's common ligatures under LibreOffice's:
// "fit" in Carlito is three glyphs, or two with its fi ligature.
func TestRender_OfficeNoLigatures(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "test", "integration", "testdata", "fonts", "carlito-20230309")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
	}
	fonts, err := text.NewFonts(context.Background(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		rules Rules
		want  int
	}{
		{OfficeRules, 3},
		{LibreOfficeRules, 2},
	} {
		c := officeChart(1, 2, 3)
		c.Rules = tc.rules
		c.Title = &Title{Text: "fit", Style: TextStyle{Families: []string{"Carlito"}, Size: 20}}
		n := -1
		walk(Render(context.Background(), fonts, c, chartRect), 0, func(f typeset.Fragment, _ int) {
			if tx, ok := f.(*typeset.Text); ok && textOf(tx) == "fit" {
				n = len(tx.Glyphs)
			}
		})
		if n != tc.want {
			t.Errorf("rules %v: \"fit\" in %d glyphs, want %d", tc.rules, n, tc.want)
		}
	}
}
