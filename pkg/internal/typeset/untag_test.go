package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// untagDoc is [streamDoc] with, on each page, a transparency group whose
// form holds tagged content, a comment and a check box.
func untagDoc(t *testing.T, n int) *typeset.Document {
	t.Helper()
	doc := streamDoc(t, n)
	for i, pg := range doc.Pages {
		p := &typeset.StructElem{Role: "P", Kids: []*typeset.StructElem{{Role: "Annot"}, {Role: "Form"}}}
		doc.Structure.Kids[i].Kids = append(doc.Structure.Kids[i].Kids, p)
		shown := run(t, sans, 11, typeset.Point{X: 72, Y: 300}, "Behind glass")
		shown.Parent = p
		pg.Content = append(pg.Content, &typeset.Group{Transform: typeset.Identity, Opacity: 0.5, Transparency: &typeset.TransparencyGroup{}, Content: []typeset.Fragment{
			&typeset.Path{Ops: rect(72, 280, 90, 30), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}, shown,
		}})
		pg.Comments = []typeset.CommentMark{{Comment: &typeset.Comment{Text: "Look", Author: "A"}, At: typeset.Rect{X: 72, Y: 400, Width: 10, Height: 10}, Parent: p.Kids[0]}}
		pg.Fields = []typeset.Field{{Kind: typeset.FieldCheckBox, Name: fmt.Sprintf("box%d", i), Rect: typeset.Rect{X: 72, Y: 450, Width: 10, Height: 10}, Parent: p.Kids[1]}}
	}
	return doc
}

// fileIdent matches the file identifier, which hashes the pages as they were
// first written.
var fileIdent = regexp.MustCompile(`/ID ?\[[^\]]*\]`)

// TestStream_WritesPastTheElementCapWithoutTags locks that a document
// whose structure tree passes its cap is written as an untagged one
// whenever the Stream learns it: before the first page, between two pages,
// from the elements the pages name, or from the tree at the end, with the
// streams in memory or in the spool file. Each way writes the same file,
// its identifier aside, which holds nothing of a structure and keeps the
// links, the outline, the comments and the fields.
func TestStream_WritesPastTheElementCapWithoutTags(t *testing.T) {
	ctx := context.Background()
	const pages = 5
	all := int(typeset.CountElems(untagDoc(t, pages).Structure))
	write := func(v typeset.Version, spool int64, limit, tell int, sel []int) ([]byte, []typeset.Warning) {
		t.Helper()
		doc := untagDoc(t, pages)
		s, err := typeset.NewStream(ctx, typeset.Options{Version: v, Spool: spool, TempDir: t.TempDir(), MaxStructElems: limit}, true)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Abort()
		if sel != nil {
			s.Select(func(int) ([]int, error) { return sel, nil })
		}
		for i, pg := range doc.Pages {
			if i == tell {
				if tagged, err := s.Elements(ctx, int64(all)); err != nil || tagged {
					t.Fatalf("Elements = %v, %v, want untagged", tagged, err)
				}
			}
			if err := s.Page(ctx, pg); err != nil {
				t.Fatal(err)
			}
		}
		tail := *doc
		tail.Pages = nil
		var out bytes.Buffer
		if err := s.Close(ctx, &tail, &out); err != nil {
			t.Fatal(err)
		}
		return fileIdent.ReplaceAll(out.Bytes(), nil), tail.Warnings
	}
	for _, v := range []typeset.Version{typeset.Version14, typeset.Version17, typeset.Version20} {
		for _, spool := range []int64{-1, 1} {
			want, warnings := write(v, spool, all-1, 0, nil)
			if len(warnings) != 4 || warnings[0].Code != warn.LimitReached || !strings.Contains(warnings[0].Message, "without tags") {
				t.Errorf("warnings %+v, want the missing tags first", warnings)
			}
			for _, key := range []string{"/StructTreeRoot", "/MarkInfo", "/StructParent", "/StructElem", "/Tabs"} {
				if bytes.Contains(objects(t, want), []byte(key)) {
					t.Errorf("%s: the untagged file holds %s", v, key)
				}
			}
			for _, key := range []string{"/Outlines", "/Subtype /Link", "/Subtype /Widget", "/Subtype /Text", "/DisplayDocTitle"} {
				if !bytes.Contains(objects(t, want), []byte(key)) {
					t.Errorf("%s: the untagged file lacks %s", v, key)
				}
			}
			for name, got := range map[string]func() ([]byte, []typeset.Warning){
				"between two pages": func() ([]byte, []typeset.Warning) { return write(v, spool, all-1, 3, nil) },
				"from the pages":    func() ([]byte, []typeset.Warning) { return write(v, spool, 9, -1, nil) },
				"at the end":        func() ([]byte, []typeset.Warning) { return write(v, spool, all-1, -1, nil) },
				"every page held":   func() ([]byte, []typeset.Warning) { return write(v, spool, all-1, -1, []int{1, 2, 3, 4, 5}) },
			} {
				if out, _ := got(); !bytes.Equal(out, want) {
					t.Errorf("%s, spool %d, %s: %d bytes, not the %d of the file untagged from its start", v, spool, name, len(out), len(want))
				}
			}
		}
	}
	// A selection decides on the elements of the pages it keeps.
	if out, warnings := write(typeset.Version17, 0, all-1, -1, []int{2, 3}); !bytes.Contains(objects(t, out), []byte("/StructTreeRoot")) || len(warnings) != 3 {
		t.Errorf("two pages of five, within the cap, lost their tags: %+v", warnings)
	}
	if out, _ := write(typeset.Version17, 0, all, -1, nil); !bytes.Contains(objects(t, out), []byte("/StructTreeRoot")) {
		t.Error("a tree at the cap lost its tags")
	}
}

// TestStream_RefusesPastTheElementCapUnderStrictLimits locks that a budget
// of strict limits refuses the document it would write without tags.
func TestStream_RefusesPastTheElementCapUnderStrictLimits(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	mem.SetStrict()
	doc := untagDoc(t, 2)
	s, err := typeset.NewStream(ctx, typeset.Options{MaxStructElems: 10}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Abort()
	var out bytes.Buffer
	for _, pg := range doc.Pages {
		if err = s.Page(ctx, pg); err != nil {
			break
		}
	}
	if err == nil {
		tail := *doc
		tail.Pages = nil
		err = s.Close(ctx, &tail, &out)
	}
	if !errors.Is(err, typeset.ErrLimitExceeded) || !strings.Contains(err.Error(), "more than 10 structure elements") {
		t.Errorf("err = %v, want typeset.ErrLimitExceeded naming the cap", err)
	}
	if out.Len() > 0 {
		t.Errorf("%d bytes written", out.Len())
	}
}

// TestStream_UntaggingGivesBackItsCharge locks that writing the pages again
// without their tags leaves the budget charged with nothing once the file
// is written, and with the streams kept in memory alone before.
func TestStream_UntaggingGivesBackItsCharge(t *testing.T) {
	for _, spool := range []int64{-1, 1} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		doc := untagDoc(t, 5)
		s, err := typeset.NewStream(ctx, typeset.Options{Spool: spool, TempDir: t.TempDir(), MaxStructElems: 20}, true)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Abort()
		for i, pg := range doc.Pages {
			if i == 3 {
				before := mem.Held()
				if tagged, err := s.Elements(ctx, 21); err != nil || tagged {
					t.Fatalf("Elements = %v, %v, want untagged", tagged, err)
				}
				if held := mem.Held(); held > before {
					t.Errorf("spool %d: %d bytes held once untagged, %d before", spool, held, before)
				}
			}
			if err := s.Page(ctx, pg); err != nil {
				t.Fatal(err)
			}
		}
		tail := *doc
		tail.Pages = nil
		var out bytes.Buffer
		if err := s.Close(ctx, &tail, &out); err != nil {
			t.Fatal(err)
		}
		if held := mem.Held(); held != 0 {
			t.Errorf("spool %d: %d bytes held after Close, want 0", spool, held)
		}
	}
}

// TestStream_UntagsWhenTheEndPassesTheBudget locks the tags the budget
// takes back for the fonts, once every page is written with them: the file
// is the one untagged from its first page.
func TestStream_UntagsWhenTheEndPassesTheBudget(t *testing.T) {
	const tags = 1 << 20
	for _, v := range []typeset.Version{typeset.Version14, typeset.Version17, typeset.Version20} {
		write := func(atEnd bool) []byte {
			t.Helper()
			ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
			defer done()
			if err := mem.ChargeTags(1, tags); err != nil {
				t.Fatal(err)
			}
			doc := untagDoc(t, 5)
			// The end gives back what the comments cost before it charges the
			// fonts: one comment costs less than they do.
			for _, pg := range doc.Pages[1:] {
				pg.Comments = nil
			}
			s, err := typeset.NewStream(ctx, typeset.Options{Version: v, Spool: -1}, true)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Abort()
			// room leaves the account no more than n bytes.
			room := func(n int64) {
				t.Helper()
				if err := mem.Charge(8<<20-mem.Held()-n, "the rest"); err != nil {
					t.Fatal(err)
				}
			}
			if !atEnd {
				room(1)
			}
			for _, pg := range doc.Pages {
				if err := s.Page(ctx, pg); err != nil {
					t.Fatal(err)
				}
			}
			if mem.TagsRefused() == atEnd {
				t.Fatalf("tags refused %v once the pages are written", !atEnd)
			}
			if atEnd {
				room(1)
			}
			tail := *doc
			tail.Pages = nil
			var out bytes.Buffer
			if err := s.Close(ctx, &tail, &out); err != nil {
				t.Fatal(err)
			}
			if !mem.TagsRefused() || !strings.Contains(tail.Warnings[0].Message, "memory budget of 8388608 bytes; the PDF is written without tags") {
				t.Errorf("tags refused %v, warnings %+v", mem.TagsRefused(), tail.Warnings)
			}
			return fileIdent.ReplaceAll(out.Bytes(), nil)
		}
		want, got := write(false), write(true)
		if !bytes.Equal(got, want) || bytes.Contains(objects(t, got), []byte("/StructParent")) {
			t.Errorf("%s: %d bytes, not the %d of the file untagged from its first page", v, len(got), len(want))
		}
	}
}
