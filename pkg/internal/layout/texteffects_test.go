package layout

import (
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/effect"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestTextEffects_PaintBitmapsUnderTheText(t *testing.T) {
	for _, rules := range []css.OfficeRules{css.OfficeWord, css.OfficePowerPoint} {
		st := sty(func(s *css.Style) {
			s.TextEffects = &css.OfficeEffects{
				Glow:   &css.OfficeGlow{Color: css.Color{R: 1, A: 0.4}, Radius: 6},
				Shadow: &css.OfficeShadow{Color: css.Color{A: 0.4}, Blur: 3, Dist: 2, Dir: 45, SX: 1, SY: 1},
				Rules:  rules,
			}
		})
		res := run(t, doc(el(st, txt(st, "ab"))), page(200, 100))
		var order []typeset.Fragment
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch v := f.(type) {
				case *typeset.Text, *typeset.Image:
					order = append(order, v)
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(res.Pages[0].Content)
		if len(order) != 3 {
			t.Fatalf("rules %d: %d fragments, want the shadow, the glow and the text", rules, len(order))
		}
		for i, f := range order[:2] {
			img, ok := f.(*typeset.Image)
			if !ok || img.Parent != nil {
				t.Errorf("rules %d: fragment %d: %T, want an artifact image", rules, i, f)
			}
		}
		if tx, ok := order[2].(*typeset.Text); !ok || tx.Parent == nil {
			t.Errorf("rules %d: last fragment %T, want the tagged text above its effects", rules, order[2])
		}
	}
}

func TestTextPaint_KeepsTheTextUnderItsOutline(t *testing.T) {
	st := sty(func(s *css.Style) {
		s.TextPaint = &css.OfficeTextPaint{NoFill: true, Outline: &css.OfficeOutline{Color: css.Color{R: 1, A: 1}, Width: 0.75}}
	})
	res := run(t, doc(el(st, txt(st, "ab"))), page(200, 100))
	var text *typeset.Text
	var textOpacity float64
	var stroke *typeset.Path
	var walk func([]typeset.Fragment, float64)
	walk = func(fs []typeset.Fragment, op float64) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Text:
				text, textOpacity = v, op
			case *typeset.Path:
				if v.Stroke != nil {
					stroke = v
				}
			case *typeset.Group:
				o := v.Opacity
				if o == 0 {
					o = 1
				}
				walk(v.Content, op*o)
			}
		}
	}
	walk(res.Pages[0].Content, 1)
	if text == nil || text.Parent == nil || !text.Invisible || textOpacity != 1 {
		t.Errorf("text %+v at opacity %v, want the tagged text, invisible", text, textOpacity)
	}
	if stroke == nil || stroke.Parent != nil || stroke.Stroke.Color.R != 1 || stroke.Stroke.Width != 0.75 {
		t.Errorf("outline %+v, want a red 0.75 point artifact stroke", stroke)
	}
}

// TestTextPaint_OutlineKeepsItsOwnAlpha checks that a translucent run's
// outline is stroked at its own colour's alpha, not times the fill's, as
// PowerPoint prints "Happy" filled at 35 per cent, outlined at 25.
func TestTextPaint_OutlineKeepsItsOwnAlpha(t *testing.T) {
	st := sty(func(s *css.Style) {
		s.Color = css.Color{R: 1, A: 0.35}
		s.TextPaint = &css.OfficeTextPaint{Outline: &css.OfficeOutline{Color: css.Color{A: 0.25}, Width: 2}}
	})
	res := run(t, doc(el(st, txt(st, "ab"))), page(200, 100))
	var stroke *typeset.Path
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Stroke != nil {
					stroke = v
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(res.Pages[0].Content)
	if stroke == nil || math.Abs(stroke.Stroke.Color.A-0.25) > 1e-9 {
		t.Errorf("outline %+v, want it at alpha 0.25", stroke)
	}
}

// TestTextPaint_PatternAndDashedOutline checks that a pattern fills a
// run's glyphs over the text kept invisible, and that a dashed outline
// strokes them with its dashes; a dash array of zeros strokes solid.
func TestTextPaint_PatternAndDashedOutline(t *testing.T) {
	for _, c := range []struct {
		dash, want []float64
	}{
		{[]float64{8, 6}, []float64{8, 6}},
		{[]float64{0, 0}, nil},
	} {
		st := sty(func(s *css.Style) {
			s.TextPaint = &css.OfficeTextPaint{
				Pattern: "dkUpDiag", PatternColor: css.Color{B: 1, A: 1}, PatternBackground: css.Color{R: 1, G: 1, B: 1, A: 1},
				Outline: &css.OfficeOutline{Color: css.Color{A: 1}, Width: 2, Dash: c.dash},
			}
		})
		res := run(t, doc(el(st, txt(st, "ab"))), page(200, 100))
		var text *typeset.Text
		var stroke *typeset.Path
		patterned := false
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch v := f.(type) {
				case *typeset.Text:
					text = v
				case *typeset.Path:
					switch {
					case v.Stroke != nil && v.Stroke.Color.B == 1:
						// The pattern's blue lines.
						patterned = true
					case v.Stroke != nil:
						stroke = v
					}
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(res.Pages[0].Content)
		if text == nil || !text.Invisible || !patterned {
			t.Errorf("dash %v: text %+v, patterned %v: want invisible text under a pattern", c.dash, text, patterned)
		}
		if stroke == nil || !slices.Equal(stroke.Stroke.Dash, c.want) {
			t.Errorf("dash %v: outline %+v, want dashes %v", c.dash, stroke, c.want)
		}
	}
}

// TestTextEffects_GroupWithTheirBox locks that a translucent or blended box
// holding a run with Office text effects composites the effect bitmaps,
// the run and its underline as one transparency group, by Word's rules
// and by PowerPoint's.
func TestTextEffects_GroupWithTheirBox(t *testing.T) {
	for _, c := range []struct {
		name  string
		mod   func(*css.Style)
		rules css.OfficeRules
	}{
		{"opacity", func(s *css.Style) { s.Opacity = 0.5 }, css.OfficeWord},
		{"blend", func(s *css.Style) { s.MixBlendMode = css.BlendMultiply }, css.OfficeWord},
		{"opacity, PowerPoint", func(s *css.Style) { s.Opacity = 0.5 }, css.OfficePowerPoint},
		{"blend, PowerPoint", func(s *css.Style) { s.MixBlendMode = css.BlendMultiply }, css.OfficePowerPoint},
	} {
		t.Run(c.name, func(t *testing.T) {
			run1 := sty(func(s *css.Style) {
				s.TextDecoration = css.Underline
				s.TextEffects = &css.OfficeEffects{Glow: &css.OfficeGlow{Color: css.Color{R: 1, A: 0.4}, Radius: 6}, Rules: c.rules}
			})
			res := run(t, doc(el(sty(c.mod), el(run1, txt(run1, "ab")))), page(200, 100))
			var group *typeset.Group
			var find func([]typeset.Fragment)
			find = func(fs []typeset.Fragment) {
				for _, f := range fs {
					if g, ok := f.(*typeset.Group); ok {
						if g.Transparency != nil && group == nil {
							group = g
						}
						find(g.Content)
					}
				}
			}
			find(res.Pages[0].Content)
			if group == nil {
				t.Fatal("no transparency group")
			}
			var kinds []string
			var walk func([]typeset.Fragment)
			walk = func(fs []typeset.Fragment) {
				for _, f := range fs {
					switch v := f.(type) {
					case *typeset.Image:
						kinds = append(kinds, "image")
					case *typeset.Text:
						kinds = append(kinds, "text")
					case *typeset.Path:
						kinds = append(kinds, "path")
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(group.Content)
			want := map[string]bool{"image": false, "text": false, "path": false}
			for _, k := range kinds {
				want[k] = true
			}
			for k, ok := range want {
				if !ok {
					t.Errorf("the group holds no %s: %v", k, kinds)
				}
			}
		})
	}
}

// TestTextEffects_ShareTheCallersPixels checks that a run's effects count
// against the pixels Options.EffectPixels holds: a count other layouts
// have spent leaves them out, with a warning.
func TestTextEffects_ShareTheCallersPixels(t *testing.T) {
	var spent effect.Page
	for spent.Take(effect.Resolution{W: 1 << 13, H: 1 << 13}) {
	}
	st := sty(func(s *css.Style) {
		s.TextEffects = &css.OfficeEffects{Glow: &css.OfficeGlow{Color: css.Color{R: 1, A: 0.4}, Radius: 6}}
	})
	res := runWith(t, doc(el(st, txt(st, "ab"))), Options{Page: page(200, 100), EffectPixels: &spent})
	var images int
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Image:
				images++
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(res.Pages[0].Content)
	if images != 0 {
		t.Errorf("%d effect bitmaps past the shared pixels, want none", images)
	}
	if len(res.Warnings) == 0 {
		t.Error("no warning for the effects left out")
	}
}
