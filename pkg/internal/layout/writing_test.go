package layout

import (
	"context"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestWritingMode_Orthogonal lays the text of a box of a vertical writing
// mode along its height, turned a quarter turn: reading bottom to top,
// lines stacking left to right in sideways-lr; top to bottom, lines
// stacking left to right in vertical-lr, its runs reflected back across
// their line; top to bottom, lines stacking right to left otherwise; the
// box's width from its line count when auto, as Word and Writer draw a
// cell or a frame of vertical text.
//
// # Corpus evidence
//
//   - openxmlsdk/docx O15Conformance/WD/CommentExTest/Comments-Sample-15-12-01/Comment016.docx,
//     of compatibility mode 15: Word sets the line of its mongolianVert
//     text box at the box's left, 67.4 to 77.1 points across, the box
//     starting at 57.2; Comment015.docx and Comment048.docx hold the same
//     box.
//   - litho/docx: tables-text-direction-valign, of compatibility mode 15,
//     prints in Word its tbLrV cell top to bottom at the cell's left edge.
//   - probe, docx: vert-cell-box prints in Word its tbLrV cell's line at
//     the cell's left edge, 255.1 to 265.2 points across, its ideographs
//     upright and its Latin on its side, and its mongolianVert text box's
//     at the box's left, 298.2 to 308.3 points across.
func TestWritingMode_Orthogonal(t *testing.T) {
	t.Parallel()
	wm := func(m css.WritingMode) func(*css.Style) { return func(s *css.Style) { s.WritingMode = m } }
	two := func(m css.WritingMode, mods ...func(*css.Style)) *Node {
		st := sty(append([]func(*css.Style){font(2), wm(m)}, mods...)...)
		r := inlineSty(font(2), fg(red), wm(m))
		b := inlineSty(font(2), fg(blue), wm(m))
		return el(st, el(r, txt(r, "XXX")), txt(st, " "), el(b, txt(b, "XX")))
	}
	inline := func(s *css.Style) { s.Display = css.InlineBlock }
	tests := []struct {
		name string
		root *Node
		want string
	}{
		{"sideways-lr", doc(two(css.SidewaysLR, width(6), height(6))), `
			RR____
			RR____
			RRBB__
			RRBB__
			RRBB__
			RRBB__
			______`},
		{"vertical-rl", doc(two(css.VerticalRL, width(6), height(6))), `
			__BBRR
			__BBRR
			__BBRR
			__BBRR
			____RR
			____RR
			______`},
		{"vertical-lr", doc(two(css.VerticalLR, width(6), height(6))), `
			RRBB__
			RRBB__
			RRBB__
			RRBB__
			RR____
			RR____
			______`},
		{"sideways-rl", doc(two(css.SidewaysRL, width(6), height(6))), `
			__BBRR
			__BBRR
			__BBRR
			__BBRR
			____RR
			____RR
			______`},
		{"an inline block takes the width of its lines", doc(el(sty(font(2)), two(css.SidewaysLR, height(6), inline, bg(lime)), txt(sty(), ""))), `
			RRGG__
			RRGG__
			RRBB__
			RRBB__
			RRBB__
			RRBB__
			______`},
		{"a table cell takes its row's height and the width of its lines", doc(table(mods(font(2)), tr(mods(height(6)), el(sty(display(css.TableCell), font(2), wm(css.SidewaysLR), bg(lime)), txt(sty(font(2), fg(red)), "XXX XX"))))), `
			RRGG__
			RRGG__
			RRRR__
			RRRR__
			RRRR__
			RRRR__
			______`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertPixels(t, run(t, tt.root, page(6, 7)), 1, tt.want)
		})
	}
	for _, r := range texts(run(t, doc(two(css.VerticalLR, width(6), height(6))), page(6, 7)), 1) {
		if strings.TrimSpace(r.text) != "" && !r.run.Mirror {
			t.Errorf("run %q of vertical-lr not reflected back", r.text)
		}
	}
}

// TestWritingMode_MarginsStayInTheOrthogonalRoot keeps the margins of the
// content of an orthogonal flow root inside the root (CSS Writing Modes
// 4, 7.3): a block's margins collapse through no anonymous block, so the
// content turns about the root's content box and the block lands one
// margin in from its right and top edges.
func TestWritingMode_MarginsStayInTheOrthogonalRoot(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	kid := sty(wm, margin(1, 1, 1, 1), width(1), height(1), bg(lime))
	root := doc(el(sty(wm, width(6), height(6)), el(kid)))
	assertPixels(t, runWith(t, root, Options{Page: page(6, 7), BrowserRules: true}), 1, `
		______
		____G_
		______
		______
		______
		______
		______`)
}

// TestWritingMode_PhysicalSidesInATurnedFlow keeps the physical sides of
// a box inside a vertical flow on the sides of the page they name (CSS
// Writing Modes 4, 6): in vertical-rl a block's margin-right is its
// block-start margin and its margin-top its inline-start one, and its
// width its block size, however the layout turns the flow onto the page.
// Its margins stay inside the flow root (7.3).
func TestWritingMode_PhysicalSidesInATurnedFlow(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	kid := sty(wm, margin(1, 2, 0, 0), width(1), height(2), bg(lime))
	root := doc(el(sty(wm, width(6), height(6)), el(kid)))
	assertPixels(t, runWith(t, root, Options{Page: page(6, 7), BrowserRules: true}), 1, `
		______
		___G__
		___G__
		______
		______
		______
		______`)
}

// TestWritingMode_PicturesStandUpright draws the pictures of a vertical
// flow upright: a writing mode turns text, not the content of a replaced
// element (CSS Writing Modes 4, 7), and a background image keeps its
// physical position and size (CSS Backgrounds 3, 3.6 to 3.9). A 2 by 1 px
// picture, red then blue, reads red then blue on the page, as a block at
// the block-start (right) edge of a vertical-rl box and as its background
// at the top left.
func TestWritingMode_PicturesStandUpright(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, color.NRGBA{R: 255, A: 255})
	img.Set(1, 0, color.NRGBA{B: 255, A: 255})
	picture := &Picture{Source: source(img), Width: px(2), Height: px(1)}
	replaced := doc(el(sty(wm, width(6), height(3)), &Node{Kind: Replaced, Style: sty(wm), Picture: picture}))
	assertPixels(t, runWith(t, replaced, Options{Page: page(6, 3), BrowserRules: true}), 1, `
		____RB
		______
		______`)
	background := doc(el(sty(wm, width(6), height(3), func(s *css.Style) {
		s.BackgroundImage = "i.png"
		s.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
	})))
	res, err := Layout(context.Background(), background, ahem(t), Options{Page: page(6, 3), BrowserRules: true, Image: imageLoader()})
	if err != nil {
		t.Fatal(err)
	}
	assertPixels(t, res, 1, `
		RB____
		______
		______`)
}

// TestWritingMode_BlockSizeOfItsContent sizes a vertical block of width
// auto in a horizontal flow by its content: its width is its block size,
// its content's (CSS 2.1, 10.6.3, read in its writing mode; CSS Writing
// Modes 4, 7.3), and it sits at the start of its containing block.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) draws a vertical-rl div
//     of width auto holding one 20px Ahem column 20px wide at the left of
//     the body.
func TestWritingMode_BlockSizeOfItsContent(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	root := doc(el(sty(wm, height(2), bg(lime)), el(sty(wm, width(3), bg(blue)))))
	assertPixels(t, runWith(t, root, Options{Page: page(6, 2), BrowserRules: true}), 1, `
		BBB___
		BBB___`)
}

// TestWritingMode_CentralBaseline aligns an image in a vertical line of
// upright text on the central baseline, the dominant one there (CSS
// Inline 3, 4.2.1): its middle on the middle of the strut's em box, so a
// picture wider than the strut is the whole line box, where the
// alphabetic baseline would add the strut's descent beside it.
func TestWritingMode_CentralBaseline(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	img := &Node{Kind: Replaced, Style: inlineSty(wm), Picture: pic(color.NRGBA{R: 255, A: 255}, 20, 2)}
	root := doc(el(sty(wm, height(4), bg(lime)), img))
	assertPixels(t, runWith(t, root, Options{Page: page(24, 4), BrowserRules: true}), 1, `
		RRRRRRRRRRRRRRRRRRRR____
		RRRRRRRRRRRRRRRRRRRR____
		GGGGGGGGGGGGGGGGGGGG____
		GGGGGGGGGGGGGGGGGGGG____`)
}

// TestWritingMode_HorizontalInsideVertical lays a horizontal-tb block
// inside a vertical-rl flow out as an orthogonal flow root (CSS Writing
// Modes 4, 7.3): its content runs on the page as in a horizontal flow,
// its blocks stacking downwards, at the block-start (right) edge of its
// container, its width given, its height its content's.
func TestWritingMode_HorizontalInsideVertical(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	h := el(sty(width(3)), el(sty(height(1), bg(red))), el(sty(height(1), bg(blue))))
	root := doc(el(sty(wm, width(6), height(4)), h))
	assertPixels(t, runWith(t, root, Options{Page: page(6, 4), BrowserRules: true}), 1, `
		___RRR
		___BBB
		______
		______`)
}

// TestWritingMode_OrthogonalInlineBlockBaseline aligns an inline-block of
// a vertical writing mode in a horizontal line by the bottom of its margin
// box: its lines give no baseline in the line's writing mode (CSS Writing
// Modes 4, 4.3).
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.4.1) sets the bottom of a
//     vertical-rl inline-block 64px high on the baseline of the 16px Ahem
//     text around it.
func TestWritingMode_OrthogonalInlineBlockBaseline(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	ib := el(sty(wm, func(s *css.Style) { s.Display = css.InlineBlock }, height(20), bg(lime)), txt(inlineSty(wm), "X"))
	root := doc(el(sty(), txt(inlineSty(), "X"), ib))
	g := grid(render(t, runWith(t, root, Options{Page: page(40, 30), BrowserRules: true}), 1))
	// The inline-block, one 10px column 20px high, stands on the baseline
	// of the X before it, 8px below the top of its glyph.
	if g[19][15] != 'G' || g[20][15] == 'G' || g[12][5] != 'K' || g[11][5] == 'K' {
		t.Errorf("the inline-block does not end on the baseline:\n%s", strings.Join(g, "\n"))
	}
}

// TestWritingMode_OrthogonalRootFitsItsContainingBlockHeight fits the
// lines of an orthogonal flow root of auto height in its containing
// block's definite height, its available inline space (CSS Writing Modes
// 4, 7.3.1), not in the initial containing block's: a vertical-rl block in
// a box 3 px tall breaks "X X X X" into two lines of three pixels.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 breaks a
//     vertical-rl block of auto size in a 200px tall box into lines 200px
//     long, four lines of 16px/20px text.
func TestWritingMode_OrthogonalRootFitsItsContainingBlockHeight(t *testing.T) {
	t.Parallel()
	wm := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	st := sty(font(1), wm, fg(red))
	root := doc(el(sty(width(6), height(3), bg(lime)), el(st, txt(st, "X X X X"))))
	assertPixels(t, runWith(t, root, Options{Page: page(6, 8), BrowserRules: true}), 1, `
		RRGGGG
		GGGGGG
		RRGGGG
		______
		______
		______
		______
		______`)
}

// TestWritingMode_HorizontalRootFitsItsVerticalContainersWidth fits the
// lines of a horizontal block inside a vertical-lr block of definite width
// in that width: the vertical flow's block size is definite, and so is the
// containing block's height in it, the horizontal root's available inline
// space (CSS Writing Modes 4, 7.3.1), not the initial containing block's.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 breaks the lines
//     of a horizontal block with 10% margins in a vertical-lr block 500px
//     wide and 200px tall at 460px, and at 100px in one 200px wide and
//     500px tall.
func TestWritingMode_HorizontalRootFitsItsVerticalContainersWidth(t *testing.T) {
	t.Parallel()
	h := func(s *css.Style) { s.WritingMode = css.HorizontalTB }
	v := func(s *css.Style) { s.WritingMode = css.VerticalLR }
	st := sty(font(1), h, fg(red))
	root := doc(el(sty(v, width(6), height(3), bg(lime)), el(st, txt(st, "X X X X X X"))))
	assertPixels(t, runWith(t, root, Options{Page: page(10, 4), BrowserRules: true}), 1, `
		RGRGRG____
		RGRGRG____
		GGGGGG____
		__________`)
}

// TestWritingMode_GradientPointsAlongThePage draws the gradient of a box
// inside a vertical flow in the page's directions: its angle is physical
// (CSS Images 3, 3.1.1), so "to right" runs left to right on the page
// whatever the writing mode, as a background image stands upright.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 paints a
//     "to right" gradient of a box in a vertical-lr and in a vertical-rl
//     flow, and of a horizontal box in a vertical-lr flow, red on the left
//     half of the box.
func TestWritingMode_GradientPointsAlongThePage(t *testing.T) {
	t.Parallel()
	for name, wm := range map[string]css.WritingMode{"vertical-rl": css.VerticalRL, "vertical-lr": css.VerticalLR, "sideways-lr": css.SidewaysLR} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			grad := func(s *css.Style) {
				s.BackgroundGradient = &css.Gradient{Angle: 90, Stops: gstops(red, 2.0, blue, 2.0)}
			}
			flow := func(s *css.Style) { s.WritingMode = wm }
			root := doc(el(sty(flow, width(4), height(2)), el(sty(width(4), height(2), grad))))
			assertPixels(t, runWith(t, root, Options{Page: page(4, 2), BrowserRules: true}), 1, `
				RRBB
				RRBB`)
		})
	}
}

// TestWritingMode_OrthogonalCellAlignsInItsOwnBlockAxis aligns the content
// of a horizontal cell in a vertical-lr table by vertical-align along the
// cell's own block axis, down the page (CSS Writing Modes 4, 7.5; CSS
// Align 3, 5.1): top, middle and bottom put a 1px line at the top, the
// middle and the bottom of a cell 3px tall.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 puts the content
//     of horizontal cells 100px tall in a vertical-lr table at the top,
//     35px down and 70px down for 30px of content, by vertical-align top,
//     middle and bottom.
func TestWritingMode_OrthogonalCellAlignsInItsOwnBlockAxis(t *testing.T) {
	t.Parallel()
	v := func(s *css.Style) { s.WritingMode = css.VerticalLR }
	cell := func(k css.AlignKind) *Node {
		return td(mods(font(1), fg(red), func(s *css.Style) { s.WritingMode = css.HorizontalTB }, height(3), valign(k)), "X")
	}
	root := doc(table(mods(v, font(1)), tr(nil, cell(css.AlignTop), cell(css.Middle), cell(css.AlignBottom))))
	assertPixels(t, runWith(t, root, Options{Page: page(1, 9), BrowserRules: true}), 1, `
		R
		_
		_
		_
		R
		_
		_
		_
		R`)
}

// TestWritingMode_TurnedCellAlignsItsBlocks aligns the blocks a table cell
// of a vertical or sideways writing mode holds by its vertical-align,
// across its lines in its own block axis, as it aligns its lines (CSS
// Writing Modes 4, 7.5; CSS Align 3, 5.1): a 1px line of a paragraph in a
// sideways-lr cell 7px wide stands in its middle column.
//
// # Corpus evidence
//
//   - litho/docx: tables-text-direction-valign prints in Word its btLr
//     cell of vAlign center with the line's baseline 413.68 points across,
//     the middle of the cell's 75 points from 375; litho put it at 388.12,
//     on the cell's start.
func TestWritingMode_TurnedCellAlignsItsBlocks(t *testing.T) {
	t.Parallel()
	for _, browser := range []bool{false, true} {
		p := sty(font(1), fg(red))
		cell := el(sty(display(css.TableCell), font(1), width(7), valign(css.Middle), func(s *css.Style) { s.WritingMode = css.SidewaysLR }), el(p, txt(p, "X")))
		root := doc(table(mods(font(1)), tr(mods(height(2)), cell)))
		rows := grid(render(t, runWith(t, root, Options{Page: page(9, 3), BrowserRules: browser}), 1))
		if got := rows[1]; got != "___R_____" {
			t.Errorf("browser rules %v: row 1 %q, want the line in the cell's middle column", browser, got)
		}
	}
}

// TestWritingMode_OfficeCellAlignsSafely starts the turned content of a
// table cell of vertical-align middle at the cell's start under the Office
// rules when it is wider than the cell, where a centred flow would
// overflow it on both sides.
//
// # Corpus evidence
//
//   - libreoffice/docx: layout/tdf127118.docx prints in Word the two
//     columns of a btLr cell of vAlign center, wider than the cell, from
//     the cell's start.
func TestWritingMode_OfficeCellAlignsSafely(t *testing.T) {
	t.Parallel()
	p := sty(font(1), fg(red))
	cell := el(sty(display(css.TableCell), font(1), width(2), valign(css.Middle), func(s *css.Style) { s.WritingMode = css.SidewaysLR }),
		el(p, txt(p, "X")), el(p, txt(p, "X")), el(p, txt(p, "X")), el(p, txt(p, "X")))
	root := doc(el(sty(margin(0, 0, 0, 2)), table(mods(font(1), fixedLayout, width(2)), tr(mods(height(2)), cell))))
	rows := grid(render(t, runWith(t, root, Options{Page: page(9, 3)}), 1))
	if got := rows[1]; got != "__RRRR___" {
		t.Errorf("row 1 %q, want the four columns from the cell's start", got)
	}
}

// TestWritingMode_TwoToneBordersLitFromThePage shades the outset border of
// a box inside a vertical flow by the page side each border lies on: light
// on the top and the left of the page, dark on the bottom and the right,
// as on a horizontal page.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.4.1 draws the outset
//     border of a box and of a table in vertical-lr, vertical-rl and
//     sideways-lr flows light on the top and left of the page.
func TestWritingMode_TwoToneBordersLitFromThePage(t *testing.T) {
	t.Parallel()
	for name, wm := range map[string]css.WritingMode{"vertical-rl": css.VerticalRL, "vertical-lr": css.VerticalLR, "sideways-lr": css.SidewaysLR} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			flow := func(s *css.Style) { s.WritingMode = wm }
			root := doc(el(sty(flow, width(16), height(16)), el(sty(width(8), height(8), border(4, css.Outset, blue)))))
			img := render(t, runWith(t, root, Options{Page: page(16, 16), BrowserRules: true}), 1)
			light := func(c color.NRGBA) int { return int(c.R) + int(c.G) + int(c.B) }
			top, right, bottom, left := at(img, 8, 0), at(img, 15, 8), at(img, 8, 15), at(img, 0, 8)
			if light(top) <= light(bottom) || light(left) <= light(right) || !similar(top, left) || !similar(bottom, right) {
				t.Errorf("top %v, left %v, bottom %v, right %v: want top and left light, bottom and right dark", top, left, bottom, right)
			}
		})
	}
}

// TestWritingMode_CanvasStandsUpright paints the canvas of a document whose
// principal writing mode is vertical on the paper as it stands (CSS
// Backgrounds 3, 2.11.2 and 3.6 to 3.9): the root's image is positioned in
// the root's box, which a vertical-rl root of width 2px puts on the right
// of the page and a vertical-lr one on the left (CSS Writing Modes 4,
// 3.1), and repeat-y repeats it down the paper; the colour covers the
// whole canvas. A horizontal page is unmoved.
func TestWritingMode_CanvasStandsUpright(t *testing.T) {
	t.Parallel()
	repeatY := func(s *css.Style) {
		s.BackgroundImage = "i.png"
		s.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatRepeat}
	}
	corner := func(s *css.Style) {
		s.BackgroundImage = "i.png"
		s.BackgroundRepeat = [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
		s.BackgroundPosition = [2]css.Dimension{{Kind: css.Percent, Value: 1}, {Kind: css.Percent, Value: 1}}
	}
	tests := []struct {
		name string
		wm   css.WritingMode
		mods []func(*css.Style)
		want string
	}{
		{"horizontal-tb repeated", css.HorizontalTB, []func(*css.Style){width(2), repeatY}, "RB____\nRB____\nRB____"},
		{"vertical-rl repeated", css.VerticalRL, []func(*css.Style){width(2), repeatY}, "____RB\n____RB\n____RB"},
		{"vertical-lr repeated", css.VerticalLR, []func(*css.Style){width(2), repeatY}, "RB____\nRB____\nRB____"},
		{"horizontal-tb positioned", css.HorizontalTB, []func(*css.Style){width(3), height(3), bg(lime), corner}, "GGGGGG\nGGGGGG\nGRBGGG"},
		{"vertical-rl positioned", css.VerticalRL, []func(*css.Style){width(3), bg(lime), corner}, "GGGGGG\nGGGGGG\nGGGGRB"},
		{"vertical-lr positioned", css.VerticalLR, []func(*css.Style){width(3), bg(lime), corner}, "GGGGGG\nGGGGGG\nGRBGGG"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			flow := func(s *css.Style) { s.WritingMode = tt.wm }
			root := el(sty(append([]func(*css.Style){flow}, tt.mods...)...), el(sty(flow)))
			res, err := Layout(context.Background(), root, ahem(t), Options{Page: page(6, 3), BrowserRules: true, Image: imageLoader()})
			if err != nil {
				t.Fatal(err)
			}
			assertPixels(t, res, 1, tt.want)
		})
	}
}

// TestWritingMode_TurnedFlowPaintsUnderPositionedBoxes paints the content
// of an orthogonal flow with the in-flow content around it, under an
// absolutely positioned box of z-index auto that comes before it in tree
// order (CSS 2.1, Appendix E: positioned descendants paint after the
// in-flow blocks): the turn that lays the flow onto the page makes no
// stacking context.
//
// # Corpus evidence
//
//   - probe, html: Chromium of gotenberg/gotenberg:9.10.3 paints an
//     absolute green box over a following in-flow vertical-rl table and
//     over the child of a following vertical-rl div.
func TestWritingMode_TurnedFlowPaintsUnderPositionedBoxes(t *testing.T) {
	t.Parallel()
	vrl := func(s *css.Style) { s.WritingMode = css.VerticalRL }
	abs := func(s *css.Style) { s.Position = css.Absolute }
	root := doc(el(sty(abs, width(2), height(2), bg(lime))), el(sty(vrl, width(2), height(2)), el(sty(width(2), height(2), bg(red)))))
	assertPixels(t, runWith(t, root, Options{Page: page(2, 2), BrowserRules: true}), 1, `
		GG
		GG`)
}

// TestTable_WordTurnedSpanTakesItsRows lays the lines of a cell that
// turns its text across rows it spans by Word's rules at the height of
// those rows on its first page, its rows keeping their heights and the
// part past a page break holding none of its text.
func TestTable_WordTurnedSpanTakesItsRows(t *testing.T) {
	t.Parallel()
	turned := func(s *css.Style) { s.WritingMode, s.WordRules = css.SidewaysLR, 15 }
	tbl := func(n int, text string) *Node {
		rows := make([]*Node, n)
		for i := range rows {
			kids := []*Node{td(mods(height(2), width(1), bg(blue)), "")}
			if i == 0 {
				kids = append([]*Node{spans(td(mods(font(2), fg(red), turned), text), 1, n)}, kids...)
			}
			rows[i] = tr(mods(height(2)), kids...)
		}
		return table(mods(spacing(0, 0), font(2)), rows...)
	}
	t.Run("within a page", func(t *testing.T) {
		t.Parallel()
		assertPixels(t, run(t, doc(tbl(3, "XXX XXX")), page(6, 7)), 1, `
			RRRRB_
			RRRRB_
			RRRRB_
			RRRRB_
			RRRRB_
			RRRRB_
			______`)
	})
	t.Run("across a page break", func(t *testing.T) {
		t.Parallel()
		res := run(t, doc(tbl(5, "XXX XXX XXX")), page(8, 6))
		if len(res.Pages) != 2 {
			t.Fatalf("%d pages, want 2", len(res.Pages))
		}
		assertPixels(t, res, 1, `
			RRRRRRB_
			RRRRRRB_
			RRRRRRB_
			RRRRRRB_
			RRRRRRB_
			RRRRRRB_`)
		assertPixels(t, res, 2, `
			______B_
			______B_
			______B_
			______B_
			________
			________`)
	})
}

// TestWritingMode_WordCombinesInSidewaysLines sets a run of
// text-combine-upright: all in a sideways line as one upright character
// by Word's rules, as text-combine-upright has no effect there by CSS's.
func TestWritingMode_WordCombinesInSidewaysLines(t *testing.T) {
	t.Parallel()
	for _, wm := range []css.WritingMode{css.SidewaysRL, css.SidewaysLR} {
		for _, rules := range []int{0, 15} {
			mode := func(s *css.Style) { s.WritingMode, s.WordRules = wm, rules }
			tcy := inlineSty(font(2), mode, func(s *css.Style) { s.TextCombineUpright = css.CombineAll })
			root := doc(el(sty(font(2), mode, width(6), height(6)), txt(sty(font(2), mode), "X"), el(tcy, txt(tcy, "12"))))
			combined := false
			for _, r := range texts(run(t, root, page(6, 7)), 1) {
				if r.text == "12" && r.run.Combined {
					combined = true
				}
			}
			if combined != (rules > 0) {
				t.Errorf("writing mode %v, Word rules %d: combined %v", wm, rules, combined)
			}
		}
	}
}
