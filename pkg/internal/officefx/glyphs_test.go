package officefx

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// blockRun returns a run of one glyph of size points whose outline is a
// rectangle 0.6 sizes wide and half a size tall, standing on the baseline
// at y 100 from x 10.
func blockRun(size float64) *typeset.Text {
	prog := fontbuild.TrueType{Glyphs: []fontbuild.Glyph{{Name: "a", Unicode: 'a', Advance: 600}}}.Build()
	return &typeset.Text{
		Face: &typeset.Face{Program: prog, Key: "block"}, Size: size, Color: typeset.Color{A: 1},
		Origin: typeset.Point{X: 10, Y: 100}, Glyphs: []typeset.Glyph{{GID: 1}},
	}
}

// TestGlyphEffects_PowerPointReflectionMovesByTheSize checks that the
// reflection of a run on PowerPoint's rules lies its distance times the
// size over 15.2 below the baseline, the copy as tall as the glyphs.
func TestGlyphEffects_PowerPointReflectionMovesByTheSize(t *testing.T) {
	refl := &css.OfficeReflection{StartAlpha: 0.5, EndPos: 1, FadeDir: 90, Dist: 8, Dir: 90, SX: 1, SY: -1, Align: css.RectAlign{Y: 1}}
	for _, size := range []float64{12, 30, 72} {
		var px effect.Page
		frags, _, err := glyphEffects(context.Background(), blockRun(size), nil, &css.OfficeEffects{Reflection: refl}, &px)
		if err != nil || len(frags) != 1 {
			t.Fatalf("%v points: %d fragments, error %v, want the reflection", size, len(frags), err)
		}
		r := frags[0].(*typeset.Image).Rect
		shift := 8 * size / pptReflectionDist
		if top := r.Y; math.Abs(top-(100+shift)) > 0.5 {
			t.Errorf("%v points: reflection starts at %.2f, want %.2f", size, top, 100+shift)
		}
		if end := r.Y + r.Height; math.Abs(end-(100+shift+size/2)) > 0.5 {
			t.Errorf("%v points: reflection ends at %.2f, want %.2f", size, end, 100+shift+size/2)
		}
	}
}

// TestGlyphEffects_PowerPointReflectionScalesAboutTheBaseline checks that
// the vertical scale of a run's reflection on PowerPoint's rules turns
// the glyphs about the baseline before the copy moves: at -50% the copy
// still starts the whole shift down, half as tall, and toward 0 degrees
// it moves right by the shift and stays on the baseline.
func TestGlyphEffects_PowerPointReflectionScalesAboutTheBaseline(t *testing.T) {
	for _, tc := range []struct {
		name          string
		dir, sy       float64
		x, top, depth float64
	}{
		{"half height down", 90, -0.5, 0, 1, 0.25},
		{"right", 0, -1, 1, 0, 0.5},
	} {
		refl := &css.OfficeReflection{StartAlpha: 0.5, EndPos: 1, FadeDir: 90, Dist: 8, Dir: tc.dir, SX: 1, SY: tc.sy, Align: css.RectAlign{Y: 1}}
		size := 30.0
		var px effect.Page
		frags, _, err := glyphEffects(context.Background(), blockRun(size), nil, &css.OfficeEffects{Reflection: refl}, &px)
		if err != nil || len(frags) != 1 {
			t.Fatalf("%s: %d fragments, error %v, want the reflection", tc.name, len(frags), err)
		}
		r := frags[0].(*typeset.Image).Rect
		shift := 8 * size / pptReflectionDist
		if want := 100 + tc.top*shift; math.Abs(r.Y-want) > 0.5 {
			t.Errorf("%s: reflection starts at %.2f, want %.2f", tc.name, r.Y, want)
		}
		if want := 100 + tc.top*shift + tc.depth*size; math.Abs(r.Y+r.Height-want) > 0.5 {
			t.Errorf("%s: reflection ends at %.2f, want %.2f", tc.name, r.Y+r.Height, want)
		}
		if want := 10 + tc.x*shift; math.Abs(r.X-want) > 0.5 {
			t.Errorf("%s: reflection's left edge at %.2f, want %.2f", tc.name, r.X, want)
		}
	}
}

// TestGlyphEffects_PowerPointReflectionAlignsOnTheRunBox checks that
// the alignment of a run's reflection on PowerPoint's rules names a point
// of a box pptRunBox sizes tall standing on the baseline: aligned at the
// top, the mirror turns the glyphs about the box's top edge, at the
// middle about its middle.
func TestGlyphEffects_PowerPointReflectionAlignsOnTheRunBox(t *testing.T) {
	size := 30.0
	shift := 8 * size / pptReflectionDist
	for _, tc := range []struct {
		name  string
		align float64
	}{
		{"top", 0},
		{"middle", 0.5},
	} {
		refl := &css.OfficeReflection{StartAlpha: 0.5, EndPos: 1, FadeDir: 90, Dist: 8, Dir: 90, SX: 1, SY: -1, Align: css.RectAlign{Y: tc.align}}
		var px effect.Page
		frags, _, err := glyphEffects(context.Background(), blockRun(size), nil, &css.OfficeEffects{Reflection: refl}, &px)
		if err != nil || len(frags) != 1 {
			t.Fatalf("%s: %d fragments, error %v, want the reflection", tc.name, len(frags), err)
		}
		r := frags[0].(*typeset.Image).Rect
		// The block, half a size tall on the baseline at y 100, mirrored
		// about the line at y m, spans 2m - 100 to 2m - 100 + size/2.
		m := 100 - (1-tc.align)*pptRunBox*size
		if want := 2*m - 100 + shift; math.Abs(r.Y-want) > 0.5 {
			t.Errorf("%s: reflection starts at %.2f, want %.2f", tc.name, r.Y, want)
		}
		if want := 2*m - 100 + shift + size/2; math.Abs(r.Y+r.Height-want) > 0.5 {
			t.Errorf("%s: reflection ends at %.2f, want %.2f", tc.name, r.Y+r.Height, want)
		}
	}
}

// TestGlyphEffects_PowerPointShadowBlursByTheSize checks that the blur of
// a run's shadow on PowerPoint's rules scales as its distance does: the
// bitmap reaches the scaled radius past the glyphs on each side.
func TestGlyphEffects_PowerPointShadowBlursByTheSize(t *testing.T) {
	sh := &css.OfficeShadow{Color: css.Color{A: 0.4}, Blur: 8, SX: 1, SY: 1}
	for _, size := range []float64{12, 80} {
		var px effect.Page
		frags, _, err := glyphEffects(context.Background(), blockRun(size), nil, &css.OfficeEffects{Shadow: sh}, &px)
		if err != nil || len(frags) != 1 {
			t.Fatalf("%v points: %d fragments, error %v, want the shadow", size, len(frags), err)
		}
		r := frags[0].(*typeset.Image).Rect
		want := 0.6*size + 2*8*pptScale(size, pptShadowSize)
		if math.Abs(r.Width-want) > 1 {
			t.Errorf("%v points: shadow %.2f points wide, want %.2f", size, r.Width, want)
		}
	}
}

// TestGlyphEffects_InkCountsAgainstThePage counts the surface a run's ink
// is found on against the pixels of the page's effects: on a page whose
// effects took every pixel, the run's shadow and inner shadow are left
// out as skipped, without a surface painted to find their ink.
func TestGlyphEffects_InkCountsAgainstThePage(t *testing.T) {
	sh := &css.OfficeShadow{Color: css.Color{A: 0.4}, Blur: 8, SX: 1, SY: 1}
	var px effect.Page
	if !px.Take(effect.Resolution{W: 8192, H: effect.MaxPagePixels / 8192}) {
		t.Fatal("the page did not take its pixels")
	}
	// A budget of a byte refuses any surface painted.
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1})
	defer done()
	frags, notes, err := glyphEffects(ctx, blockRun(30), nil, &css.OfficeEffects{Shadow: sh}, &px)
	if err != nil || len(frags) != 0 || !notes.Skipped {
		t.Errorf("shadow: %d fragments, notes %+v, error %v, want none skipped", len(frags), notes, err)
	}
	frags, notes, err = Over(ctx, &Source{Glyphs: blockRun(30)}, &css.OfficeEffects{Rules: css.OfficePowerPoint, InnerShadow: sh}, &px)
	if err != nil || len(frags) != 0 || !notes.Skipped {
		t.Errorf("inner shadow: %d fragments, notes %+v, error %v, want none skipped", len(frags), notes, err)
	}
}

// TestGlyphEffects_SharpShadowPaintsTheOutlines checks that a run's shadow
// without a blur on PowerPoint's rules copies the glyphs as their outlines
// when it has them, a path holding no text, and as the glyphs' text
// otherwise.
func TestGlyphEffects_SharpShadowPaintsTheOutlines(t *testing.T) {
	sh := &css.OfficeShadow{Color: css.Color{R: 1, A: 0.5}, Dist: 4, Dir: 45, SX: 1, SY: 1}
	square := []effect.Path{{Ops: []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 10, Y: 90}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 28, Y: 90}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 28, Y: 100}}},
		{Kind: typeset.ClosePath},
	}}}
	for _, tc := range []struct {
		name     string
		outlines []effect.Path
		want     string
	}{
		{"outlines", square, "path"},
		{"no outlines", nil, "text"},
	} {
		var px effect.Page
		frags, _, err := glyphEffects(context.Background(), blockRun(30), tc.outlines, &css.OfficeEffects{Shadow: sh}, &px)
		if err != nil || len(frags) != 1 {
			t.Fatalf("%s: %d fragments, error %v, want the shadow", tc.name, len(frags), err)
		}
		g, ok := frags[0].(*typeset.Group)
		if !ok || len(g.Content) != 1 || g.Opacity != 0.5 {
			t.Fatalf("%s: %+v, want one copy at half opacity", tc.name, frags[0])
		}
		got := "other"
		switch v := g.Content[0].(type) {
		case *typeset.Path:
			if v.Fill != nil && v.Fill.Color == (typeset.Color{R: 1, A: 1}) {
				got = "path"
			}
		case *typeset.Text:
			got = "text"
		}
		if got != tc.want {
			t.Errorf("%s: the copy is %T, want a red %s", tc.name, g.Content[0], tc.want)
		}
	}
}
