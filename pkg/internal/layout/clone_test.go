package layout

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestClone_AcrossPages draws a paragraph whose decorations clone at page
// breaks with its whole border on every page, its lines leaving room for
// the bottom edge before the cut and starting below the top edge after
// it.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.0.0, a .fodt paragraph with
//     a 2pt border and 4pt padding running over seven pages draws its four
//     borders on every page, the text 4pt inside them.
func TestClone_AcrossPages(t *testing.T) {
	small := func(s *css.Style) { s.FontSize = px(2); s.Orphans, s.Widows = 1, 1 }
	st := sty(small, border(1, css.Solid, red), fg(blue), func(s *css.Style) { s.BoxDecorationBreak = css.DecorationCloneAll })
	p := el(st, txt(st, "a"), br(st), txt(st, "a"), br(st), txt(st, "a"), br(st), txt(st, "a"))
	res := run(t, doc(p), page(6, 8))
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		RRRRRR
		RBB__R
		RBB__R
		RBB__R
		RBB__R
		RBB__R
		RBB__R
		RRRRRR`)
	assertPixels(t, res, 2, `
		RRRRRR
		RBB__R
		RBB__R
		RRRRRR
		______
		______
		______
		______`)
}

// TestClone_CSSAcrossPages draws a block of box-decoration-break: clone
// with its whole border on every page under the browser rules, its lines
// and those of the blocks inside it leaving room for its bottom edge
// before the cut and starting below its top edge after it, as Chromium
// prints it; the Office rules slice it.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) breaks a cloned div of
//     4pt borders and 6pt padding, holding lines or paragraphs, with its
//     bottom border at the page's foot and its next line 10pt below the
//     next page's top.
func TestClone_CSSAcrossPages(t *testing.T) {
	small := func(s *css.Style) { s.FontSize = px(2); s.Orphans, s.Widows = 1, 1 }
	st := sty(small, border(1, css.Solid, red), fg(blue), func(s *css.Style) { s.BoxDecorationBreak = css.DecorationClone })
	line := sty(small, fg(blue))
	p := el(st, el(line, txt(line, "a")), el(line, txt(line, "a")), el(line, txt(line, "a")), el(line, txt(line, "a")))
	res := runWith(t, doc(p), Options{Page: page(6, 8), BrowserRules: true})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	assertPixels(t, res, 1, `
		RRRRRR
		RBB__R
		RBB__R
		RBB__R
		RBB__R
		RBB__R
		RBB__R
		RRRRRR`)
	assertPixels(t, res, 2, `
		RRRRRR
		RBB__R
		RBB__R
		RRRRRR
		______
		______
		______
		______`)
	res = run(t, doc(p), page(6, 8))
	assertPixels(t, res, 2, `
		RBB__R
		RBB__R
		RRRRRR
		______
		______
		______
		______
		______`)
}
