package layout

import (
	"context"
	"image/color"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestLineRule_Office lays line boxes out under the Office line rules and
// the minimum line height as LibreOffice prints them, and under
// css.LineRuleCentred with the glyphs centred, as Word lays the lines of
// a document grid, a line holding a run taller than a pitch of the grid
// growing to the whole pitches it needs.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.0.0, a .fodt in Liberation
//     Mono 10pt, whose natural line is 11.35pt with the baseline 8.35pt
//     down: fo:line-height 30pt puts the baseline 24pt down, 6pt puts it
//     4.8pt down, both four fifths; 200% and 150% keep it 8.35pt down and
//     add the room below, 60% puts it at four fifths of 6.8pt;
//     line-height-at-least 30pt puts it 27pt down, the room above, and 6pt
//     changes nothing; a line mixing 10pt and 20pt text at 150% is 1.5
//     times the 20pt text's height with the baseline under its ascent.
//   - probe, docx: on a grid of 15.6 points, a line holding a 26-point
//     Calibri run among 10.5-point text is three pitches tall, 46.8
//     points, the run's baseline 32.3 below the line's top, where
//     centring puts it.
func TestLineRule_Office(t *testing.T) {
	small := func(s *css.Style) { s.FontSize = px(10) }
	big := inlineSty(func(s *css.Style) { s.FontSize = px(20) })
	exact := func(v float64) func(*css.Style) {
		return func(s *css.Style) { s.LineRule = css.LineRuleExact; s.LineHeight = css.Pts(px(v)) }
	}
	multiple := func(f float64) func(*css.Style) {
		return func(s *css.Style) {
			s.LineRule = css.LineRuleMultiple
			s.LineHeight = css.Dimension{Kind: css.Number, Value: f}
		}
	}
	least := func(v float64) func(*css.Style) { return func(s *css.Style) { s.MinLineHeight = px(v) } }
	centred := func(v float64) func(*css.Style) {
		return func(s *css.Style) { s.LineRule = css.LineRuleCentred; s.LineHeight = css.Pts(px(v)) }
	}
	grid := func(v float64) func(*css.Style) {
		return func(s *css.Style) {
			s.LineRule, s.LineHeight, s.GridPitch = css.LineRuleCentred, css.Pts(px(v)), px(v)
		}
	}
	tests := []struct {
		name string
		mods []func(*css.Style)
		big  bool
		// baselines are the baselines of the two lines, height the block's.
		baselines [2]float64
		height    float64
	}{
		{"css", nil, false, [2]float64{8, 18}, 20},
		{"exact taller", []func(*css.Style){exact(30)}, false, [2]float64{24, 54}, 60},
		{"exact shorter", []func(*css.Style){exact(6)}, false, [2]float64{4.8, 10.8}, 12},
		{"multiple 1.5", []func(*css.Style){multiple(1.5)}, false, [2]float64{8, 23}, 30},
		{"multiple 2", []func(*css.Style){multiple(2)}, false, [2]float64{8, 28}, 40},
		{"multiple 0.6", []func(*css.Style){multiple(0.6)}, false, [2]float64{4.8, 10.8}, 12},
		{"at least taller", []func(*css.Style){least(30)}, false, [2]float64{28, 58}, 60},
		{"at least shorter", []func(*css.Style){least(5)}, false, [2]float64{8, 18}, 20},
		{"exact with an at least", []func(*css.Style){exact(6), least(10)}, false, [2]float64{8.8, 18.8}, 20},
		{"multiple mixed sizes", []func(*css.Style){multiple(1.5)}, true, [2]float64{16, 46}, 60},
		{"at least mixed sizes", []func(*css.Style){least(30)}, true, [2]float64{26, 56}, 60},
		{"exact mixed sizes", []func(*css.Style){exact(30)}, true, [2]float64{24, 54}, 60},
		{"centred", []func(*css.Style){centred(30)}, false, [2]float64{18, 48}, 60},
		{"centred mixed sizes", []func(*css.Style){centred(30)}, true, [2]float64{21, 51}, 60},
		{"grid", []func(*css.Style){grid(12)}, false, [2]float64{9, 21}, 24},
		{"grid, a run taller than a pitch", []func(*css.Style){grid(12)}, true, [2]float64{18, 42}, 48},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(append([]func(*css.Style){small}, tt.mods...)...)
			kids := []*Node{txt(st, "ab"), br(st), txt(st, "cd")}
			if tt.big {
				kids = []*Node{txt(st, "a"), el(big, txt(big, "B")), br(st), txt(st, "c"), el(big, txt(big, "D"))}
			}
			root := doc(el(st, kids...))
			res := run(t, root, page(100, 200))
			_, pos := lineTexts(res, 1)
			if len(pos) != 2 || !near(pos[0][1], tt.baselines[0]) || !near(pos[1][1], tt.baselines[1]) {
				t.Errorf("baselines %v, want %v", pos, tt.baselines)
			}
			rb := boxes(t, root, page(100, 200))
			if got := rect(kid(t, rb, 0, 0)); !near(got[3], tt.height) {
				t.Errorf("block %v, want height %v", got, tt.height)
			}
		})
	}
}

// TestLineRule_EmptyLine sizes an empty line under an Office rule like a
// line of the container's font.
func TestLineRule_EmptyLine(t *testing.T) {
	st := sty(func(s *css.Style) { s.LineRule = css.LineRuleExact; s.LineHeight = css.Pts(px(30)) })
	root := doc(el(st, br(st), txt(st, "a")))
	res := run(t, root, page(100, 200))
	_, pos := lineTexts(res, 1)
	if len(pos) != 1 || !near(pos[0][1], 54) {
		t.Errorf("baselines %v, want the second line's at 54", pos)
	}
}

// TestLineRule_InlinePicture sizes a line holding a picture alone, taller
// than its text, as Writer does: the picture's height at 100%, the room of
// a proportional spacing above 100% added for the text alone, below it,
// and below 100% the whole natural line, the font's descent included,
// shrunk.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a .fodt in Liberation
//     Serif 12pt, whose line is 13.8pt, holding an as-char picture 1cm
//     tall between line breaks: at 100% the line is the picture alone, at
//     115% and 200% 2.07pt and 13.8pt more, the picture's top at the
//     line's top. At 80% Writer makes the line 25.56pt, which four fifths
//     of the natural line, 24.76pt, misses.
func TestLineRule_InlinePicture(t *testing.T) {
	multiple := func(f float64) func(*css.Style) {
		return func(s *css.Style) {
			s.LineRule = css.LineRuleMultiple
			s.LineHeight = css.Dimension{Kind: css.Number, Value: f}
		}
	}
	tests := []struct {
		name string
		f    float64
		// baselines are those of the lines before and after the picture's.
		baselines [2]float64
	}{
		{"100%", 1, [2]float64{8, 48}},
		{"150%", 1.5, [2]float64{8, 58}},
		{"60%", 0.6, [2]float64{4.8, 30}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(multiple(tt.f))
			img := &Node{Kind: Replaced, Style: inlineSty(), Picture: pic(color.NRGBA{R: 255, A: 255}, 10, 30)}
			root := doc(el(st, txt(st, "a"), br(st), img, br(st), txt(st, "b")))
			res := run(t, root, page(100, 200))
			_, pos := lineTexts(res, 1)
			if len(pos) != 2 || !near(pos[0][1], tt.baselines[0]) || !near(pos[1][1], tt.baselines[1]) {
				t.Errorf("baselines %v, want %v", pos, tt.baselines)
			}
		})
	}
}

// TestWordRules_LineHeight sizes a line from its runs under
// css.Style.WordRules, as Word sizes a WordprocessingML line: the
// container's font counts only on an empty line and, from mode 15, on a
// line of pictures alone, and the line's height rounds to a twentieth of
// a point. A run's border and its space grow the line above and below.
//
// # Corpus evidence
//
//   - probe, docx: Word prints a line holding a run of a 3-point border
//     and a 4-point space 14 points taller than a plain line of its font.
//   - litho/docx paper-*: Word spaces table rows of Arial 10 point text in
//     paragraphs whose mark is Calibri 11 points 12 points apart, the Arial
//     line and the border, not the Calibri line; Times New Roman 12 point
//     lines over a Calibri 11 point mark at 259/240 14.885 points apart,
//     not the 15.27 the mark's descent would make.
func TestWordRules_LineHeight(t *testing.T) {
	multiple := func(f float64) func(*css.Style) {
		return func(s *css.Style) {
			s.LineRule = css.LineRuleMultiple
			s.LineHeight = css.Dimension{Kind: css.Number, Value: f}
		}
	}
	small := inlineSty(func(s *css.Style) { s.FontSize = px(10) })
	shifted := func(by float64) *css.Style {
		return inlineSty(func(s *css.Style) {
			s.FontSize = px(10)
			s.VerticalAlign = css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(px(by))}
		})
	}
	boxed := inlineSty(func(s *css.Style) { s.FontSize = px(10) }, border(2, css.Solid, black), padding(3))
	spaces := inlineSty(func(s *css.Style) { s.FontSize = px(40); s.WhiteSpace = css.PreWrap })
	img := func() *Node {
		return &Node{Kind: Replaced, Style: inlineSty(), Picture: pic(color.NRGBA{R: 255, A: 255}, 10, 10)}
	}
	tests := []struct {
		name      string
		mods      []func(*css.Style)
		kids      []*Node
		baselines [2]float64
	}{
		{"single", nil, []*Node{el(small, txt(small, "ab")), nil, el(small, txt(small, "cd"))}, [2]float64{8, 18}},
		{"multiple", []func(*css.Style){multiple(1.5)}, []*Node{el(small, txt(small, "ab")), nil, el(small, txt(small, "cd"))}, [2]float64{8, 23}},
		// A run lowered or raised 5px grows the line by 5px, which the
		// spacing of 1.5 does not scale: 10px of text, 5px of room.
		{"lowered run", []func(*css.Style){multiple(1.5)}, []*Node{el(small, txt(small, "ab")), el(shifted(-5), txt(shifted(-5), "xy")), nil, el(small, txt(small, "cd"))}, [2]float64{8, 28}},
		{"raised run", []func(*css.Style){multiple(1.5)}, []*Node{el(small, txt(small, "ab")), el(shifted(5), txt(shifted(5), "xy")), nil, el(small, txt(small, "cd"))}, [2]float64{13, 28}},
		{"run border", nil, []*Node{el(boxed, txt(boxed, "ab")), nil, el(small, txt(small, "cd"))}, [2]float64{13, 28}},
		{"run border at 1.15 lines", []func(*css.Style){multiple(1.15)}, []*Node{el(boxed, txt(boxed, "ab")), nil, el(small, txt(small, "cd"))}, [2]float64{13, 31}},
		// Below single spacing the border reaches past the line.
		{"run border at 0.9 lines", []func(*css.Style){multiple(0.9)}, []*Node{el(boxed, txt(boxed, "ab")), nil, el(small, txt(small, "cd"))}, [2]float64{7.2, 16.2}},
		{"empty line", nil, []*Node{nil, el(small, txt(small, "a"))}, [2]float64{28, 28}},
		// A 10px picture alone on a line over a 20px mark: from mode 15
		// the mark's line, 30px at 150%, the picture's bottom at its
		// descent; before, the picture alone.
		{"picture", []func(*css.Style){multiple(1.5)}, []*Node{el(small, txt(small, "a")), nil, img(), nil, el(small, txt(small, "b"))}, [2]float64{8, 53}},
		{"picture before 15", []func(*css.Style){multiple(1.5), func(s *css.Style) { s.WordRules = 14 }}, []*Node{el(small, txt(small, "a")), nil, img(), nil, el(small, txt(small, "b"))}, [2]float64{8, 33}},
		// A run of 40px spaces grows neither the line it sits in nor, alone
		// on its line, more than the mark's empty line.
		{"spaces", nil, []*Node{el(small, txt(small, "ab")), el(spaces, txt(spaces, " ")), el(small, txt(small, "cd")), nil, el(small, txt(small, "ef"))}, [2]float64{8, 18}},
		// The line of spaces is the 20px mark's: its baseline 16 down, the
		// next line's 20 + 8.
		{"spaces alone", nil, []*Node{el(spaces, txt(spaces, " ")), nil, el(small, txt(small, "ef"))}, [2]float64{16, 28}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(append([]func(*css.Style){func(s *css.Style) { s.FontSize = px(20); s.WordRules = 15 }}, tt.mods...)...)
			kids := make([]*Node, len(tt.kids))
			for i, k := range tt.kids {
				kids[i] = k
				if k == nil {
					kids[i] = br(st)
				}
			}
			res := run(t, doc(el(st, kids...)), page(100, 200))
			_, pos := lineTexts(res, 1)
			last := pos[len(pos)-1][1]
			if len(pos) == 0 || !near(pos[0][1], tt.baselines[0]) || !near(last, tt.baselines[1]) {
				t.Errorf("baselines %v, want first %v and last %v", pos, tt.baselines[0], tt.baselines[1])
			}
		})
	}
	t.Run("twips", func(t *testing.T) {
		// A 10.03px line is 7.5225pt, which rounds to 7.5pt.
		st := sty(func(s *css.Style) { s.FontSize = px(10.03); s.WordRules = 15 })
		res := run(t, doc(el(st, txt(st, "ab"), br(st), txt(st, "cd"))), page(100, 200))
		_, pos := lineTexts(res, 1)
		if len(pos) != 2 || !near(pos[1][1]-pos[0][1], 10) {
			t.Errorf("baselines %v, want 10px apart", pos)
		}
	})
}

// TestWriterLines_LineHeight sizes a line from its glyph runs and atomic
// inlines under css.Office.WriterLines, as Writer sizes a paragraph's
// line: the container's font counts on an empty line alone, and in the
// room a proportional spacing adds below a line of pictures alone.
func TestWriterLines_LineHeight(t *testing.T) {
	multiple := func(f float64) func(*css.Style) {
		return func(s *css.Style) {
			s.LineRule = css.LineRuleMultiple
			s.LineHeight = css.Dimension{Kind: css.Number, Value: f}
		}
	}
	small := inlineSty(func(s *css.Style) { s.FontSize = px(10) })
	img := func() *Node {
		return &Node{Kind: Replaced, Style: inlineSty(), Picture: pic(color.NRGBA{R: 255, A: 255}, 10, 10)}
	}
	edged := inlineSty(func(s *css.Style) {
		s.FontSize = px(10)
		s.Padding[css.Top], s.Padding[css.Bottom] = css.Pts(px(3)), css.Pts(px(4))
		s.Margin[css.Top] = css.Pts(px(2))
		bd := css.Border{Width: 0.75, Style: css.Solid, Color: css.Color{A: 1}}
		s.Border = [4]css.Border{bd, bd, bd, bd}
	})
	tests := []struct {
		name      string
		f         float64
		kids      []*Node
		baselines [2]float64
	}{
		{"runs smaller than the font", 1, []*Node{el(small, txt(small, "ab")), nil, el(small, txt(small, "cd"))}, [2]float64{8, 18}},
		{"multiple", 1.5, []*Node{el(small, txt(small, "ab")), nil, el(small, txt(small, "cd"))}, [2]float64{8, 23}},
		{"empty line", 1, []*Node{nil, el(small, txt(small, "a"))}, [2]float64{28, 28}},
		// A 10px picture alone on a line over a 20px font: the picture's
		// height at 100%; at 150% the room of the font's 20px line, 10px,
		// below it.
		{"picture", 1, []*Node{el(small, txt(small, "a")), nil, img(), nil, el(small, txt(small, "b"))}, [2]float64{8, 28}},
		{"picture 150%", 1.5, []*Node{el(small, txt(small, "a")), nil, img(), nil, el(small, txt(small, "b"))}, [2]float64{8, 43}},
		// A run's padding, border and margin above and below grow its
		// line: 3 + 1 + 2 above the 8px ascent, 4 + 1 below the 2px
		// descent, so the next line's baseline is 2 + 5 + 8 lower.
		{"edges", 1, []*Node{el(edged, txt(edged, "ab")), nil, el(small, txt(small, "cd"))}, [2]float64{14, 29}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(multiple(tt.f), func(s *css.Style) { s.FontSize = px(20); s.WriterLines = true })
			kids := make([]*Node, len(tt.kids))
			for i, k := range tt.kids {
				kids[i] = k
				if k == nil {
					kids[i] = br(st)
				}
			}
			res := run(t, doc(el(st, kids...)), page(100, 200))
			_, pos := lineTexts(res, 1)
			if len(pos) == 0 || !near(pos[0][1], tt.baselines[0]) || !near(pos[len(pos)-1][1], tt.baselines[1]) {
				t.Errorf("baselines %v, want first %v and last %v", pos, tt.baselines[0], tt.baselines[1])
			}
		})
	}
}

// TestWriterRun takes a glyph run's metrics in Writer's sixths of a twip
// and its extent in whole twips, as LibreOffice prints single-spaced
// lines of these faces (hhea ascender, descender and line gap over the
// units per em, at the size in points).
func TestWriterRun(t *testing.T) {
	tests := []struct {
		name                 string
		upem, asc, desc, gap float64
		size                 float64
		above, height        float64 // in twips, as Writer prints them
	}{
		{"Liberation Serif 10", 2048, 1825, 443, 87, 10, 187, 231},
		{"Liberation Sans 13", 2048, 1854, 434, 67, 13, 244, 300},
		{"Liberation Sans 20.5", 2048, 1854, 434, 67, 20.5, 384, 471},
		{"Liberation Mono 25", 2048, 1705, 615, 0, 25, 416, 567},
		{"Liberation Mono 57", 2048, 1705, 615, 0, 57, 949, 1291},
		{"DejaVu Sans 12", 2048, 1901, 483, 0, 12, 223, 280},
		{"Carlito 44.5", 2048, 1950, 550, 0, 44.5, 847, 1086},
		{"Noto Sans 30", 1000, 1069, 293, 0, 30, 641, 817},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := tt.size / tt.upem
			above, below := writerRun(tt.asc*k, tt.desc*k, tt.gap*k)
			if !near(above*twips, tt.above) || !near((above+below)*twips, tt.height) {
				t.Errorf("above %v, height %v twips, want %v and %v", above*twips, (above+below)*twips, tt.above, tt.height)
			}
		})
	}
}

// TestWriterLines_Twips spaces Writer's lines in whole twips: a
// proportional spacing rounds the spaced height down to a twip, a fixed
// one puts the baseline four fifths of the height down, rounded down to
// a twip.
func TestWriterLines_Twips(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*css.Style)
		// baselines are the first two lines' baselines, in points.
		baselines [2]float64
	}{
		// A 7.5 point Ahem line is 150 twips: at 115%, 172.5 rounded
		// down.
		{"multiple", func(s *css.Style) {
			s.LineRule = css.LineRuleMultiple
			s.LineHeight = css.Dimension{Kind: css.Number, Value: 1.15}
		}, [2]float64{6, 6 + 8.6}},
		// At 65%, the first line of 150 twips is 97, its baseline 77
		// down; the line after the break 150 less 52, 98, its baseline
		// 78 down ([writerShrunk]).
		{"shrunk", func(s *css.Style) {
			s.LineRule = css.LineRuleMultiple
			s.LineHeight = css.Dimension{Kind: css.Number, Value: 0.65}
		}, [2]float64{3.85, 3.85 + 0.05*(97-77+78)}},
		// 283 twips: the baseline 226 down, where four fifths is 226.4.
		{"exact", func(s *css.Style) {
			s.LineRule = css.LineRuleExact
			s.LineHeight = css.Pts(14.15)
		}, [2]float64{11.3, 11.3 + 14.15}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := sty(tt.mod, func(s *css.Style) { s.FontSize = px(10); s.WriterLines = true })
			res := run(t, doc(el(st, txt(st, "ab"), br(st), txt(st, "cd"))), page(100, 200))
			_, pos := lineTexts(res, 1)
			if len(pos) != 2 || !near(pos[0][1]*css.Pt, tt.baselines[0]) || !near(pos[1][1]*css.Pt, tt.baselines[1]) {
				t.Errorf("baselines %v px, want %v pt", pos, tt.baselines)
			}
		})
	}
}

// TestWriterLines_SlackAtPageCut ends a page's last line at the cut when
// its glyphs end past it by less than a line may and stay on the page:
// the room a proportional spacing adds below it falls into the margin,
// and the next line starts the next page at its top.
func TestWriterLines_SlackAtPageCut(t *testing.T) {
	st := sty(func(s *css.Style) {
		s.LineRule = css.LineRuleMultiple
		s.LineHeight = css.Dimension{Kind: css.Number, Value: 1.5}
		s.WriterLines = true
		s.FontSize = px(10)
		s.Orphans, s.Widows = 1, 1
	})
	// The first line's glyphs, 10px tall, end 0.004pt past the 100px
	// page's end.
	filler := el(sty(func(s *css.Style) { s.Height = css.Pts(75 - 7.5 + 0.004) }))
	res := run(t, doc(filler, el(st, txt(st, "ab"), br(st), txt(st, "cd"))), page(100, 100))
	if got, _ := lineTexts(res, 1); len(got) != 1 {
		t.Fatalf("page 1 prints %q, want the first line", got)
	}
	if got, pos := lineTexts(res, 2); len(pos) != 1 || !near(pos[0][1], 8) {
		t.Errorf("page 2 prints %q at %v, want the second line on the page's top, baseline 8px", got, pos)
	}
}

// TestWordRules_ListLabel grows the first line of a list item under
// css.Style.WordRules by its outside label's ascent and line gap above the
// baseline, never below it ([inlineState.wordMarkerAbove]), on a document
// grid by the whole pitches the label's ascent needs.
func TestWordRules_ListLabel(t *testing.T) {
	grid := func(s *css.Style) {
		s.LineRule, s.LineHeight, s.GridPitch = css.LineRuleCentred, css.Pts(px(12)), px(12)
	}
	tests := []struct {
		name      string
		mods      []func(*css.Style)
		label     float64
		baselines [2]float64
	}{
		// The 10px text's line is 8 above and 2 below its baseline; a 30px
		// label's ascent is 24.
		{"smaller label", nil, 5, [2]float64{8, 18}},
		{"larger label", nil, 30, [2]float64{24, 34}},
		// 24 above and 2 below take three 12px pitches, the glyphs
		// centred: 24 + (36 - 26) / 2.
		{"grid", []func(*css.Style){grid}, 30, [2]float64{29, 45}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := sty(append([]func(*css.Style){display(css.ListItem), margin(0, 0, 0, 50), func(s *css.Style) {
				s.ListStylePosition = css.Outside
				s.FontSize = px(10)
				s.WordRules = 15
			}}, tt.mods...)...)
			mst := sty(func(s *css.Style) { s.Display = css.Inline; s.FontSize = px(tt.label) })
			li := el(item, txt(item, "ab"), br(item), txt(item, "cd"))
			li.Marker = el(mst, txt(mst, "1."))
			res := run(t, doc(li), page(200, 200))
			_, pos := lineTexts(res, 1)
			var got []float64
			for _, p := range pos {
				got = append(got, p[1])
			}
			if len(got) < 2 || !near(got[len(got)-2], tt.baselines[0]) || !near(got[len(got)-1], tt.baselines[1]) {
				t.Errorf("baselines %v, want the item's %v", got, tt.baselines)
			}
		})
	}
}

// TestWordRules_GridLinesFromRuns sizes the lines of a document grid by
// the runs they hold, not by their container's font, the paragraph mark,
// which sizes an empty line alone ([inlineState.gridExtent]).
func TestWordRules_GridLinesFromRuns(t *testing.T) {
	mark := sty(func(s *css.Style) {
		s.FontSize = px(40)
		s.WordRules = 15
		s.LineRule, s.LineHeight, s.GridPitch = css.LineRuleCentred, css.Pts(px(12)), px(12)
	})
	text := inlineSty(func(s *css.Style) { s.FontSize = px(20) })
	// 20px runs take two pitches, 24px; the empty line of a 40px mark four,
	// 48px.
	root := doc(el(mark, el(text, txt(text, "ab")), br(mark), el(text, txt(text, "cd"))), el(mark, br(mark)), el(mark, el(text, txt(text, "ef"))))
	res := run(t, root, page(200, 200))
	_, pos := lineTexts(res, 1)
	want := []float64{18, 42, 114}
	if len(pos) != 3 {
		t.Fatalf("lines %v, want 3", pos)
	}
	for i, w := range want {
		if !near(pos[i][1], w) {
			t.Errorf("baselines %v, want %v", pos, want)
			break
		}
	}
}

// TestWordRules_RunAlign aligns a 10px run beside a 20px one on a line of
// Word's rules (css.Office.RunAlign), Ahem's ascent 0.8 em and descent
// 0.2: on the baseline, raised 8px under top, the tops level, 3px
// under center, the middles of ascent and descent level, and lowered 1px
// under bottom, half the descents' difference; the 20px run
// keeps its baseline and the line its height. A line of an exact height
// keeps them on the baseline.
func TestWordRules_RunAlign(t *testing.T) {
	small := inlineSty(func(s *css.Style) { s.FontSize = px(10) })
	big := inlineSty(func(s *css.Style) { s.FontSize = px(20) })
	exact := func(s *css.Style) { s.LineRule = css.LineRuleExact; s.LineHeight = css.Pts(px(30)) }
	for _, tc := range []struct {
		name  string
		align css.RunAlign
		mods  []func(*css.Style)
		small float64
	}{
		{"baseline", css.RunAlignBaseline, nil, 16},
		{"top", css.RunAlignTop, nil, 8},
		{"center", css.RunAlignCenter, nil, 13},
		{"bottom", css.RunAlignBottom, nil, 17},
		{"exact", css.RunAlignTop, []func(*css.Style){exact}, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := sty(append([]func(*css.Style){func(s *css.Style) { s.FontSize = px(10); s.WordRules = 15; s.RunAlign = tc.align }}, tc.mods...)...)
			res := run(t, doc(el(st, el(big, txt(big, "B")), el(small, txt(small, "s")))), page(100, 200))
			var b, s float64
			for _, p := range texts(res, 1) {
				switch p.text {
				case "B":
					b = pxOf(p.y)
				case "s":
					s = pxOf(p.y)
				}
			}
			big := 16.0
			if tc.name == "exact" {
				big = 24
			}
			if b != big || s != tc.small {
				t.Errorf("baselines B %v s %v, want B %v s %v", b, s, big, tc.small)
			}
		})
	}
}

// TestWordRules_RunAlignGrowsTheLine top-aligns a 10px run of Word's Yu
// Gothic metrics beside a 20px Ahem one on a line of Word's rules: the
// run rises to the tops of its glyphs, its face's ascent of 2017/2048 em
// against Ahem's 0.8, and its line box, 0.15 of 2636/2048 em of room
// above the glyphs, reaches past the 20px run's, so the line grows by
// that room, unscaled by a proportional spacing; under center the run's
// box stays within the line's.
//
// # Corpus evidence
//
//   - litho/docx para-text-alignment: under top the baseline of a line
//     of Calibri 24 and SimSun 20 lies 2.9 points lower than the line
//     before puts it, the SimSun run's line box, raised 5.5 points,
//     reaching 2.83 points above the Calibri run's (0.15 em of 20 points
//     less 0.17); scaled by the spacing of 259/240 it would be 3.05.
func TestWordRules_RunAlignGrowsTheLine(t *testing.T) {
	lead := 0.15 * 2636 / 2048 * 10
	for _, tc := range []struct {
		name     string
		align    css.RunAlign
		multiple float64
		big      float64
		small    float64
	}{
		{"top", css.RunAlignTop, 0, 16 + lead, 16 + lead - (16 - 2017.0/2048*10)},
		{"top spaced", css.RunAlignTop, 1.5, 16 + lead, 16 + lead - (16 - 2017.0/2048*10)},
		{"center", css.RunAlignCenter, 0, 16, 16 - ((16-4)-((2017+0.15*2636)/2048*10-(619+0.15*2636)/2048*10))/2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			small := inlineSty(func(s *css.Style) {
				s.FontSize = px(10)
				s.FontFamilies = []string{"Yu Gothic", "Ahem"}
				s.WordRules = 15
			})
			big := inlineSty(func(s *css.Style) { s.FontSize = px(20) })
			st := sty(func(s *css.Style) {
				s.FontSize = px(10)
				s.WordRules = 15
				s.RunAlign = tc.align
				if tc.multiple > 0 {
					s.LineRule = css.LineRuleMultiple
					s.LineHeight = css.Dimension{Kind: css.Number, Value: tc.multiple}
				}
			})
			res := run(t, doc(el(st, el(big, txt(big, "B")), el(small, txt(small, "s")))), page(100, 200))
			var b, s float64
			for _, p := range texts(res, 1) {
				switch p.text {
				case "B":
					b = pxOf(p.y)
				case "s":
					s = pxOf(p.y)
				}
			}
			if math.Abs(b-tc.big) > 0.01 || math.Abs(s-tc.small) > 0.01 {
				t.Errorf("baselines B %v s %v, want B %v s %v", b, s, tc.big, tc.small)
			}
		})
	}
}

// TestWordRunAlign_EastAsianLead aligns the tops of runs of textAlignment
// top on their faces' own ascents: an East Asian run whose line box Word
// raises by a lead of 3 points rises to its glyphs' top, its line box
// reaching above the tallest run's; under center the lead cancels, and
// under bottom half of it counts below the run's glyphs.
//
// # Corpus evidence
//
//   - litho/docx para-text-alignment: under top Word raises a SimSun 20
//     run 5.5 points against a Calibri 24 one, its win ascent of 0.859
//     em against Calibri's 0.952 ([inlineState.wordRunAlign]).
func TestWordRunAlign_EastAsianLead(t *testing.T) {
	for _, tc := range []struct {
		align css.RunAlign
		want  float64
	}{
		// Calibri 24: ascent 22.85, descent 6.46; SimSun 20: ascent 20.18
		// with a lead of 3, descent 5.82.
		{css.RunAlignTop, 100 - (22.85 - 17.18)},
		{css.RunAlignCenter, 100 - ((22.85-6.46)-(20.18-5.82))/2},
		// Bottom: half of 6.46 less 5.82 less half the lead.
		{css.RunAlignBottom, 100 + (6.46-(5.82-1.5))/2},
	} {
		st := &css.Style{}
		st.WordRules = 15
		st.RunAlign = tc.align
		s := &inlineState{root: &box{st: st}}
		latin := &lineItem{text: &typeset.Text{}, baseline: 100, ascent: 22.85, descent: 6.46}
		cjk := &lineItem{text: &typeset.Text{}, baseline: 100, ascent: 20.18, descent: 5.82, lead: 3}
		l := &lineBox{baseline: 100, items: []*lineItem{latin, cjk}}
		s.wordRunAlign(l)
		if latin.baseline != 100 || math.Abs(cjk.baseline-tc.want) > 1e-9 {
			t.Errorf("align %v: baselines %v and %v, want 100 and %v", tc.align, latin.baseline, cjk.baseline, tc.want)
		}
	}
}

// TestWordRules_RunAlignManyRuns aligns a paragraph of 5,000 runs of
// sizes from 1 to 50 px under top and center: every glyph run stays on
// its page.
func TestWordRules_RunAlignManyRuns(t *testing.T) {
	for _, align := range []css.RunAlign{css.RunAlignTop, css.RunAlignCenter} {
		st := sty(func(s *css.Style) { s.FontSize = px(10); s.WordRules = 15; s.RunAlign = align })
		kids := make([]*Node, 5000)
		for i := range kids {
			rs := inlineSty(func(s *css.Style) { s.FontSize = px(float64(1 + i%50)) })
			kids[i] = el(rs, txt(rs, "x "))
		}
		res := run(t, doc(el(st, kids...)), page(400, 400))
		for n := range res.Pages {
			for _, p := range texts(res, n+1) {
				if p.y < 0 || p.y > px(400) {
					t.Fatalf("align %v: run %q at %v on page %d", align, p.text, p.y, n+1)
				}
			}
		}
	}
}

// TestWordRules_ListLabelStandsForAFace grows the first line of a list
// item under css.Style.WordRules by the ascent of the face its label
// stands for (css.Office.LabelAscent), in ems of the label's size, in
// place of the ascent of the face that draws it. A proportional spacing
// adds its room for the text alone, not for the label.
//
// # Corpus evidence
//
//   - poi/docx integration/stress017.docx: Word prints 11-point Arial list
//     items of 1.15 spacing under Symbol bullets 0.69 points further from
//     the lines around them, on average over 12 items, than the lines of
//     the same text without a label, the label's ascent over the text's
//     (0.74 points) unscaled; scaled by 1.15 the page's last line passes
//     the page's foot.
func TestWordRules_ListLabelStandsForAFace(t *testing.T) {
	for _, tt := range []struct {
		ascent, multiple float64
		baselines        [2]float64
	}{
		// The 10px text's line is 8 above its baseline and 2 below, the
		// label's face's too.
		{0, 0, [2]float64{8, 18}},
		{2, 0, [2]float64{20, 30}},
		// Double spacing: the first line's 20 above and 2 below take the
		// text's 10 more, the second line 10 + 10.
		{2, 2, [2]float64{20, 40}},
	} {
		item := sty(display(css.ListItem), margin(0, 0, 0, 50), func(s *css.Style) {
			s.ListStylePosition = css.Outside
			s.FontSize = px(10)
			s.WordRules = 15
			if tt.multiple > 0 {
				s.LineRule, s.LineHeight = css.LineRuleMultiple, css.Dimension{Kind: css.Number, Value: tt.multiple}
			}
		})
		mst := sty(func(s *css.Style) { s.Display = css.Inline; s.FontSize = px(10); s.LabelAscent = tt.ascent })
		li := el(item, txt(item, "ab"), br(item), txt(item, "cd"))
		li.Marker = el(mst, txt(mst, "1."))
		res := run(t, doc(li), page(200, 200))
		_, pos := lineTexts(res, 1)
		if len(pos) < 2 || !near(pos[len(pos)-2][1], tt.baselines[0]) || !near(pos[len(pos)-1][1], tt.baselines[1]) {
			t.Errorf("label ascent %v em, spacing %v: baselines %v, want %v", tt.ascent, tt.multiple, pos, tt.baselines)
		}
	}
}

// TestGridSlack lets the room under a grid line's glyphs, half of what
// their natural height leaves, hang past a page's foot ([gridSlack]).
func TestGridSlack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ h, above, below, want float64 }{
		{18, 10, 2.81, 2.595},
		{18, 11.11, 2.54, 2.175},
		{36, 20, 6, 5},
		{10, 9, 3, 0},
	} {
		if got := gridSlack(tc.h, tc.above, tc.below); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("gridSlack(%v, %v, %v) = %v, want %v", tc.h, tc.above, tc.below, got, tc.want)
		}
	}
}

// TestWordCentre_SidewaysRunOnTheUprightAxis centres a sideways run of a
// vertical line laid out by Word's rules on the middle of the em box of
// the line's upright glyphs ([inlineState.wordCentre]): a 4px square of
// Ahem beside an 8px upright one sits across the column at its middle,
// columns 10 to 13 of the 8 to 15 it takes, where the CSS rules put it on
// the line's alphabetic baseline.
func TestWordCentre_SidewaysRunOnTheUprightAxis(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rules int
		want  string
	}{
		{15, "__________BBBB__"},
		{0, "________?BBB?___"},
	} {
		block := sty(func(s *css.Style) { s.WordRules = tc.rules; s.FontSize = px(8) })
		up := inlineSty(fg(red), func(s *css.Style) { s.FontSize = px(8); s.TextOrientation = css.OrientUpright; s.WordRules = tc.rules })
		side := inlineSty(fg(blue), func(s *css.Style) { s.FontSize = px(4); s.WordRules = tc.rules })
		root := el(sty(), el(block, el(up, txt(up, "X")), el(side, txt(side, "X"))))
		SetWritingMode(context.Background(), root, css.VerticalRL)
		rows := grid(render(t, runWith(t, root, Options{Page: page(16, 30)}), 1))
		if got := rows[9]; got != tc.want {
			t.Errorf("rules %d: row 9 %q, want %q", tc.rules, got, tc.want)
		}
	}
}

// TestWordExactCentre_UprightMiddleFourFifthsIn sets the middle of the em
// box of a vertical line's upright glyphs, laid out by Word's rules, four
// fifths of an exact line height from the line's start
// ([inlineState.wordExactCentre]): an 8px square of Ahem in a 20px
// column of the right of a 24px page takes columns 4 to 11, its middle
// 16px from the page's right edge, where the CSS rules put the alphabetic
// baseline there and the square 2.4px further right.
func TestWordExactCentre_UprightMiddleFourFifthsIn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rules int
		want  string
	}{
		{15, "____RRRRRRRR____________"},
		{0, "______?RRRRRRR?_________"},
	} {
		block := sty(func(s *css.Style) {
			s.WordRules = tc.rules
			s.FontSize = px(8)
			s.LineRule = css.LineRuleExact
			s.LineHeight = css.Pts(px(20))
		})
		up := inlineSty(fg(red), func(s *css.Style) { s.FontSize = px(8); s.TextOrientation = css.OrientUpright; s.WordRules = tc.rules })
		root := el(sty(), el(block, el(up, txt(up, "X"))))
		SetWritingMode(context.Background(), root, css.VerticalRL)
		rows := grid(render(t, runWith(t, root, Options{Page: page(24, 30)}), 1))
		if got := rows[4]; got != tc.want {
			t.Errorf("rules %d: row 4 %q, want %q", tc.rules, got, tc.want)
		}
	}
}

// TestWordCentreUpright_SizesShareTheCentreLine centres the upright runs
// of every size of a vertical line laid out by Word's rules on one line
// ([inlineState.wordCentreUpright]): a 10px square of Ahem after a 20px
// one takes columns 17 to 26 of the 12 to 31 the larger takes, its
// middle on the larger's, where the CSS rules align their baselines and
// put it at columns 14 to 23.
func TestWordCentreUpright_SizesShareTheCentreLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rules int
		want  string
	}{
		{15, "_________________BBBBBBBBBB_____"},
		{0, "______________BBBBBBBBBB________"},
	} {
		block := sty(func(s *css.Style) { s.WordRules = tc.rules; s.FontSize = px(10) })
		big := inlineSty(fg(red), func(s *css.Style) { s.FontSize = px(20); s.TextOrientation = css.OrientUpright; s.WordRules = tc.rules })
		small := inlineSty(fg(blue), func(s *css.Style) { s.FontSize = px(10); s.TextOrientation = css.OrientUpright; s.WordRules = tc.rules })
		root := el(sty(), el(block, el(big, txt(big, "X")), el(small, txt(small, "X"))))
		SetWritingMode(context.Background(), root, css.VerticalRL)
		rows := grid(render(t, runWith(t, root, Options{Page: page(32, 40)}), 1))
		if got := rows[25]; got != tc.want {
			t.Errorf("rules %d: row 25 %q, want %q", tc.rules, got, tc.want)
		}
	}
}

// TestWordMid_LargestRunSetsTheCentreLine centres a vertical line laid
// out by Word's rules on its largest run, upright or sideways ([wordMid]):
// beside a 20px sideways square of Ahem, a 10px upright one and a 10px
// sideways one both take columns 17 to 26 of the 12 to 31 the larger
// takes. Centred on the upright run, the line put the larger at 9 to 28
// and the upright at 14 to 23; without upright text, the CSS rules and
// the tip align the baselines.
func TestWordMid_LargestRunSetsTheCentreLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		rules    int
		upright  bool
		big, sml string
	}{
		{"upright beside sideways", 15, true, "____________RRRRRRRRRRRRRRRRRRRR", "_________________BBBBBBBBBB_____"},
		{"sideways alone", 15, false, "____________RRRRRRRRRRRRRRRRRRRR", "_________________BBBBBBBBBB_____"},
		{"sideways alone, CSS rules", 0, false, "____________RRRRRRRRRRRRRRRRRRRR", "______________BBBBBBBBBB________"},
	} {
		block := sty(func(s *css.Style) { s.WordRules = tc.rules; s.FontSize = px(10) })
		big := inlineSty(fg(red), func(s *css.Style) { s.FontSize = px(20); s.WordRules = tc.rules })
		small := inlineSty(fg(blue), func(s *css.Style) {
			s.FontSize = px(10)
			s.WordRules = tc.rules
			if tc.upright {
				s.TextOrientation = css.OrientUpright
			}
		})
		root := el(sty(), el(block, el(big, txt(big, "X")), el(small, txt(small, "X"))))
		SetWritingMode(context.Background(), root, css.VerticalRL)
		rows := grid(render(t, runWith(t, root, Options{Page: page(32, 40)}), 1))
		if got := rows[5]; got != tc.big {
			t.Errorf("%s: row 5 %q, want %q", tc.name, got, tc.big)
		}
		if got := rows[25]; got != tc.sml {
			t.Errorf("%s: row 25 %q, want %q", tc.name, got, tc.sml)
		}
	}
}
