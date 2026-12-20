package office

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// marginFonts returns the fixture fonts, skipping the test when they are
// not fetched.
func marginFonts(t *testing.T) *text.Fonts {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts", "gotenberg")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
	}
	f, err := text.NewFonts(context.Background(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestMarginNotes_PageAsWriterPrintsIt holds the page Writer prints with
// its comments in the margin: the content at marginScale from the left
// edge and centred on the height, a link moved with it, the marks dropped,
// a box in the column for the comment and one for its reply, its text
// real text under a Note of the element of the commented text, which
// becomes a Span, the date as MM/DD/YYYY HH:MM.
func TestMarginNotes_PageAsWriterPrintsIt(t *testing.T) {
	fonts := marginFonts(t)
	span := &typeset.StructElem{Role: "Annot"}
	c := &typeset.Comment{Author: "Ada", Text: "Check this.", Date: time.Date(2026, 3, 1, 10, 30, 0, 0, time.UTC),
		Replies: []*typeset.Comment{{Author: "Grace", Text: "Done."}}}
	pg := &typeset.Page{Width: 600, Height: 800,
		Content:  []typeset.Fragment{&typeset.Path{Ops: rectOps(typeset.Rect{X: 100, Y: 100, Width: 10, Height: 10}), Fill: &typeset.Fill{Color: typeset.Black}}},
		Links:    []typeset.Link{{Rect: typeset.Rect{X: 100, Y: 200, Width: 40, Height: 20}, URI: "https://example.com"}},
		Comments: []typeset.CommentMark{{Comment: c, Lines: []typeset.Rect{{X: 100, Y: 200, Width: 80, Height: 14}}, Parent: span}},
	}
	m := NewMarginNotes(context.Background(), fonts, "Liberation Serif", 12)
	if err := m.Page(0, pg); err != nil {
		t.Fatal(err)
	}
	if len(pg.Comments) != 0 || span.Role != "Span" {
		t.Errorf("marks %d, element %q: want none and a Span", len(pg.Comments), span.Role)
	}
	if g, ok := pg.Content[0].(*typeset.Group); !ok || g.Transform != (typeset.Matrix{A: 0.75, D: 0.75, F: 100}) {
		t.Errorf("content not scaled: %#v", pg.Content[0])
	}
	if l := pg.Links[0].Rect; l != (typeset.Rect{X: 75, Y: 250, Width: 30, Height: 15}) {
		t.Errorf("link at %+v", l)
	}
	if len(span.Kids) != 2 || span.Kids[0].Role != "Note" || span.Kids[1].Role != "Note" {
		t.Fatalf("notes %+v, want one a box", span.Kids)
	}
	texts := map[*typeset.StructElem]string{}
	var boxes []typeset.Rect
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Text:
				for gi := range v.Glyphs {
					texts[v.Parent] += v.GlyphText(gi)
				}
				texts[v.Parent] += " "
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Color == marginLight[1] && len(v.Ops) == 5 {
					boxes = append(boxes, typeset.Rect{X: v.Ops[0].P[0].X, Y: v.Ops[0].P[0].Y, Width: v.Ops[1].P[0].X - v.Ops[0].P[0].X, Height: v.Ops[2].P[0].Y - v.Ops[0].P[0].Y})
				}
			}
		}
	}
	walk(pg.Content[1:])
	first := strings.Join(strings.Fields(texts[span.Kids[0]]), " ")
	if !strings.Contains(first, "Check this.") || !strings.Contains(first, "Ada") || !strings.Contains(first, "03/01/2026 10:30") {
		t.Errorf("first box reads %q", first)
	}
	if reply := strings.Join(strings.Fields(texts[span.Kids[1]]), " "); !strings.Contains(reply, "Done.") || !strings.Contains(reply, "Grace") {
		t.Errorf("reply box reads %q", reply)
	}
	if len(boxes) != 1 || math.Abs(boxes[0].X-(450+marginColumnGap)) > 1e-9 || math.Abs(boxes[0].Width-marginBoxWidth) > 1e-9 || math.Abs(boxes[0].Height-marginBoxHeight) > 1e-9 || math.Abs(boxes[0].Y-(250-marginAnchorRise-marginBoxHeight-marginReplyGap)) > 1e-9 {
		t.Errorf("Ada's box %+v, want it in the column, moved up from the commented line's top by its reply", boxes)
	}
}

// TestPlaceNotes_AsWriterArrangesThem replays the first page of
// LibreOffice's print of litho/odt comments-margin: a comment in a text
// box at the column's top, then four comments whose boxes meet, which
// Writer arranges by moving a box up as far as the ones above leave room
// and the next down by the rest, pass after pass, a footnote's comment
// alone at its line; a reply sits marginReplyGap under its comment, a
// resolved comment's box is a line taller. Boxes that do not fit their
// page shrink, down to marginMinBoxHeight.
//
// # Corpus evidence
//
//   - litho/odt: comments-margin, page 1, LibreOffice's boxes start at
//     108.05, 154.15, 200.3, 246.45, 292.55 and 682.9 points; page 2's at
//     107.8, 153.9, 200.05, 242.2 (the reply), 288.3 (the resolved
//     comment, 48.4 tall), 341.2 and 387.3.
func TestPlaceNotes_AsWriterArrangesThem(t *testing.T) {
	const h = 841.89
	plain := func(want float64) *note {
		return &note{want: want, hasAnchor: true, height: marginBoxHeight, gap: marginBoxGap}
	}
	notes := []*note{plain(math.Inf(-1)), plain(197.0 - marginAnchorRise), plain(212.7 - marginAnchorRise), plain(227.3 - marginAnchorRise), plain(287.5 - marginAnchorRise), plain(685.8 - marginAnchorRise)}
	if f := placeNotes(notes, h); f != 1 {
		t.Fatalf("boxes shrank by %v", f)
	}
	pitch := marginBoxHeight + marginBoxGap
	top := h*(1-marginScale)/2 + marginColumnTop
	want := []float64{top, top + pitch, top + 2*pitch, top + 3*pitch, top + 4*pitch, 685.8 - marginAnchorRise}
	for i, n := range notes {
		if math.Abs(n.top-want[i]) > 1e-6 {
			t.Errorf("box %d at %v, want %v", i, n.top, want[i])
		}
	}
	parent := plain(300)
	reply := &note{want: 300, height: marginBoxHeight, gap: marginReplyGap}
	resolved := &note{want: 300, hasAnchor: true, height: noteHeight(&typeset.Comment{Resolved: true}), gap: marginBoxGap}
	thread := []*note{parent, reply, resolved}
	placeNotes(thread, h)
	if math.Abs(reply.top-(parent.top+marginBoxHeight+marginReplyGap)) > 1e-6 || math.Abs(resolved.height-(marginBoxHeight+marginResolvedLine)) > 1e-9 {
		t.Errorf("reply at %v under its comment at %v; resolved box %v tall", reply.top, parent.top, resolved.height)
	}
	many := make([]*note, 30)
	for i := range many {
		many[i] = plain(10)
	}
	if f := placeNotes(many, 400); math.Abs(float64(f*marginBoxHeight)-marginMinBoxHeight) > 1e-9 {
		t.Errorf("thirty boxes on 400 points shrank by %v, want to the least height", f)
	}
}

// TestPageHeights_OnlyInTheMargin holds that destinations move only when
// the comments print in the margin.
func TestPageHeights_OnlyInTheMargin(t *testing.T) {
	pages := []*typeset.Page{{Width: 100, Height: 200}}
	if PageHeights(pages, models.CommentsAnnotations) != nil {
		t.Error("heights under annotations")
	}
	if h := PageHeights(pages, models.CommentsMargin); len(h) != 1 || h[0] != 200 {
		t.Errorf("heights %v", h)
	}
	if x, y := MarginPoint(100, 100, 200); x != 75 || y != 100 {
		t.Errorf("point at (%v, %v)", x, y)
	}
}

// TestMarginNotes_LongCommentCut reaches marginMaxText: a comment far
// longer than its box lays out no more than the cap and marks the cut.
func TestMarginNotes_LongCommentCut(t *testing.T) {
	fonts := marginFonts(t)
	span := &typeset.StructElem{Role: "Annot"}
	c := &typeset.Comment{Text: strings.Repeat("word ", 4*typeset.MaxCommentText/5)}
	pg := &typeset.Page{Width: 600, Height: 800, Comments: []typeset.CommentMark{{Comment: c, At: typeset.Rect{X: 10, Y: 10, Width: 5, Height: 5}, Parent: span}}}
	if err := NewMarginNotes(context.Background(), fonts, "Liberation Serif", 12).Page(0, pg); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Text:
				for gi := range v.Glyphs {
					b.WriteString(v.GlyphText(gi))
				}
			}
		}
	}
	walk(pg.Content)
	if got := b.String(); len(got) > marginMaxText || !strings.HasSuffix(got, "...") {
		t.Errorf("box text of %d bytes ending %q", len(got), got[max(0, len(got)-8):])
	}
}
