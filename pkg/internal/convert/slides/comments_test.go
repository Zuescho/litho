package slides

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// TestCommentMarks_OnTheSlidesPage places a slide's comments on its page:
// each at its marker's box, moved onto the slide when it lies past an
// edge, scaled and centred with the slide on a paper it is fitted to, an
// Annot element of the slide's Sect.
func TestCommentMarks_OnTheSlidesPage(t *testing.T) {
	a, b := &typeset.Comment{Text: "a"}, &typeset.Comment{Text: "b"}
	s := &Slide{Comments: []Comment{
		{At: typeset.Rect{X: 10, Y: 20, Width: 20, Height: 10}, Comment: a},
		{At: typeset.Rect{X: 2000, Y: -5, Width: 20, Height: 10}, Comment: b},
	}}
	doc := deck(s)
	doc.Width, doc.Height = 720, 540
	out := convert(t, doc, office.Options{})
	got := out.Pages[0].Comments
	if len(got) != 2 || got[0].At != (typeset.Rect{X: 10, Y: 20, Width: 20, Height: 10}) || got[1].At != (typeset.Rect{X: 700, Y: 0, Width: 20, Height: 10}) {
		t.Fatalf("marks %+v", got)
	}
	sect := out.Structure.Kids[0]
	for _, m := range got {
		if m.Parent == nil || m.Parent.Role != "Annot" || len(sect.Kids) == 0 || sect.Kids[len(sect.Kids)-1].Role != "Annot" {
			t.Errorf("mark's element %+v is no Annot of the slide's Sect", m.Parent)
		}
	}
	// On a paper half the slide's size the slide shrinks to half.
	half := convert(t, doc, office.Options{PageWidth: 360, PageHeight: 270})
	if m := half.Pages[0].Comments[0]; m.At != (typeset.Rect{X: 5, Y: 10, Width: 10, Height: 5}) {
		t.Errorf("mark on a smaller paper %+v", m.At)
	}
}

// TestCommentMarks_CappedPerPage reaches typeset.MaxCommentMarksPerPage:
// a slide holding more comments writes that many annotations, and warns
// of the rest.
func TestCommentMarks_CappedPerPage(t *testing.T) {
	s := &Slide{}
	for range typeset.MaxCommentMarksPerPage + 1 {
		s.Comments = append(s.Comments, Comment{At: typeset.Rect{Width: 10, Height: 10}, Comment: &typeset.Comment{Text: "c"}})
	}
	out := convert(t, deck(s), office.Options{})
	if n := len(out.Pages[0].Comments); n != typeset.MaxCommentMarksPerPage {
		t.Errorf("%d marks, want the cap", n)
	}
	warned := false
	for _, w := range out.Warnings {
		warned = warned || w.Code == warn.LimitReached
	}
	if !warned {
		t.Error("no warning past the cap")
	}
}

// TestFields_OnTheSlidesPage places a slide's form fields on its page:
// each widget at its control's box, scaled and centred with the slide on
// a paper it is fitted to, its appearance drawn by the control's face,
// its Form element under the slide's Sect.
func TestFields_OnTheSlidesPage(t *testing.T) {
	face := func(_ context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment) {
		return box, []typeset.Fragment{&typeset.Path{Ops: rectOps(box), Fill: &typeset.Fill{Color: typeset.Black}}}, nil
	}
	s := &Slide{Fields: []FormField{{Box: typeset.Rect{X: 100, Y: 50, Width: 200, Height: 20}, Field: typeset.Field{Kind: typeset.FieldText, Name: "T"}, Face: face}}}
	out := convert(t, deck(s), office.Options{PageWidth: 360, PageHeight: 270})
	fs := out.Pages[0].Fields
	if len(fs) != 1 || fs[0].Rect != (typeset.Rect{X: 50, Y: 25, Width: 100, Height: 10}) || len(fs[0].Appearance) != 1 {
		t.Fatalf("fields %+v", fs)
	}
	if p := fs[0].Parent; p == nil || p.Role != "Form" || out.Structure.Kids[0].Kids[len(out.Structure.Kids[0].Kids)-1] != p {
		t.Errorf("field's element %+v is no Form of the slide's Sect", p)
	}
}

// TestFields_ChargedAsTheyAreDrawn charges what each form control of a
// slide draws, on the page and in its widget, to the conversion's budget:
// a slide of many controls is refused within it.
func TestFields_ChargedAsTheyAreDrawn(t *testing.T) {
	draw := func(box typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Path{Ops: rectOps(box), Fill: &typeset.Fill{Color: typeset.Black}}}
	}
	face := func(_ context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment) {
		return box, draw(box), draw(box)
	}
	page := func(_ context.Context, box typeset.Rect) []typeset.Fragment { return draw(box) }
	s := &Slide{}
	for i := range 20_000 {
		s.Fields = append(s.Fields, FormField{Box: typeset.Rect{X: float64(i % 100), Y: 50, Width: 20, Height: 20}, Field: typeset.Field{Kind: typeset.FieldCheckBox, Name: "C"}, Face: face, Page: page})
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	_, err := Convert(ctx, deck(s), pinnedFonts(t), office.Options{FormFields: true})
	if err == nil || !errors.Is(mem.Err(), limits.ErrMemoryBudget) {
		t.Errorf("Convert: %v, budget %v, want the budget's refusal", err, mem.Err())
	}
}
