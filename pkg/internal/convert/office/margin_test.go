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
	if err := m.Page(pg); err != nil {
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
				for _, g := range v.Glyphs {
					texts[v.Parent] += g.Text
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
	if len(boxes) != 1 || math.Abs(boxes[0].X-(450+marginColumnGap)) > 1e-9 || math.Abs(boxes[0].Width-marginBoxWidth) > 1e-9 || math.Abs(boxes[0].Height-marginBoxHeight) > 1e-9 || math.Abs(boxes[0].Y-250) > 1e-9 {
		t.Errorf("Ada's box %+v, want it in the column at the commented line's top", boxes)
	}
}

// TestPlaceNotes_AsWriterArrangesThem holds the arrangement of the boxes
// of a page: each at the top of the text it comments; one that meets the
// box above moves that box up when it has room, else moves down; boxes
// that do not fit the page's height shrink, down to marginMinBoxHeight.
func TestPlaceNotes_AsWriterArrangesThem(t *testing.T) {
	notes := []*note{{want: 100, hasAnchor: true}, {want: 110, hasAnchor: true}, {want: 120, hasAnchor: true}}
	if h := placeNotes(notes, 800); h != marginBoxHeight {
		t.Fatalf("box height %v", h)
	}
	// The second moves the first up; the third finds no room above the
	// second and moves down.
	want := []float64{110 - marginBoxHeight - marginBoxGap, 110, 110 + marginBoxHeight + marginBoxGap}
	for i, n := range notes {
		if math.Abs(n.top-want[i]) > 1e-9 {
			t.Errorf("box %d at %v, want %v", i, n.top, want[i])
		}
	}
	many := make([]*note, 30)
	for i := range many {
		many[i] = &note{want: 10}
	}
	if h := placeNotes(many, 400); h != marginMinBoxHeight {
		t.Errorf("thirty boxes on 400 points %v tall, want the least height", h)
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
	if err := NewMarginNotes(context.Background(), fonts, "Liberation Serif", 12).Page(pg); err != nil {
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
				for _, g := range v.Glyphs {
					b.WriteString(g.Text)
				}
			}
		}
	}
	walk(pg.Content)
	if got := b.String(); len(got) > marginMaxText || !strings.HasSuffix(got, "...") {
		t.Errorf("box text of %d bytes ending %q", len(got), got[max(0, len(got)-8):])
	}
}
