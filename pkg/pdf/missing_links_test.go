package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// The fixtures are LibreOffice exports of one six-page document whose first
// page links to chapters 2 and 6 and to a URI, and whose fifth page links to
// chapter 1: whole.pdf exported at once, parts.pdf exported two pages at a
// time and merged, which lost the links to chapter 6 and to chapter 1. The
// tagged- files are the same exports in PDF/UA-1, where each part keeps the
// Link element of the link it lost.

func openLinksFixture(t *testing.T, name string) *Reader {
	t.Helper()
	r, err := OpenFile(context.Background(), "testdata/links/"+name)
	if err != nil {
		t.Fatalf("OpenFile(%s): %v", name, err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// pageLinks returns each page's links as sorted strings of rectangle and
// target.
func pageLinks(t *testing.T, r *Reader) [][]string {
	t.Helper()
	ctx := context.Background()
	n, err := r.PageCount(ctx)
	if err != nil {
		t.Fatalf("PageCount: %v", err)
	}
	out := make([][]string, n)
	for p := 1; p <= n; p++ {
		annots, err := r.ExtractAnnotations(ctx, p)
		if err != nil {
			t.Fatalf("ExtractAnnotations(%d): %v", p, err)
		}
		for _, a := range annots {
			if a.Subtype != "Link" {
				continue
			}
			out[p-1] = append(out[p-1], fmt.Sprintf("%.1f,%.1f,%.1f,%.1f->%d%s", a.Rect[0], a.Rect[1], a.Rect[2], a.Rect[3], a.DestPage, a.URI))
		}
		slices.Sort(out[p-1])
	}
	return out
}

func addMissingLinks(t *testing.T, doc, layout *Reader, want models.MissingLinksReport) *Reader {
	t.Helper()
	ctx := context.Background()
	w := NewWriter(doc)
	t.Cleanup(func() { _ = w.Close() })
	report, err := w.AddMissingLinks(layout)
	if err != nil {
		t.Fatalf("AddMissingLinks: %v", err)
	}
	if *report != (models.MissingLinksReport{}) {
		t.Errorf("report before WriteTo = %+v, want zero", *report)
	}
	defer func() {
		if *report != want {
			t.Errorf("report = %+v, want %+v", *report, want)
		}
	}()
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func TestWriter_AddMissingLinks(t *testing.T) {
	for _, prefix := range []string{"", "tagged-"} {
		t.Run(prefix+"parts", func(t *testing.T) {
			whole := openLinksFixture(t, prefix+"whole.pdf")
			parts := openLinksFixture(t, prefix+"parts.pdf")
			want := pageLinks(t, whole)
			if slices.EqualFunc(pageLinks(t, parts), want, slices.Equal) {
				t.Fatal("the parts fixture lost no link")
			}
			got := pageLinks(t, addMissingLinks(t, parts, whole, models.MissingLinksReport{Applied: true, Added: 2}))
			if !slices.EqualFunc(got, want, slices.Equal) {
				t.Errorf("links = %v, want %v", got, want)
			}
		})
		t.Run(prefix+"whole", func(t *testing.T) {
			whole := openLinksFixture(t, prefix+"whole.pdf")
			want := pageLinks(t, whole)
			got := pageLinks(t, addMissingLinks(t, whole, openLinksFixture(t, prefix+"whole.pdf"), models.MissingLinksReport{Applied: true}))
			if !slices.EqualFunc(got, want, slices.Equal) {
				t.Errorf("links = %v, want %v", got, want)
			}
		})
	}
}

// TestWriter_AddMissingLinks_Tagged locks that each added link joins the
// Link element the part kept: the output meets as much of PDF/UA-1 as the
// whole export.
func TestWriter_AddMissingLinks_Tagged(t *testing.T) {
	ctx := context.Background()
	whole := openLinksFixture(t, "tagged-whole.pdf")
	fixed := addMissingLinks(t, openLinksFixture(t, "tagged-parts.pdf"), whole, models.MissingLinksReport{Applied: true, Added: 2})
	rules := func(r *Reader) map[string]bool {
		violations, err := r.ValidatePDFUAReport(ctx, models.PDFUA1)
		if err != nil {
			t.Fatalf("ValidatePDFUAReport: %v", err)
		}
		set := make(map[string]bool)
		for _, v := range violations {
			set[fmt.Sprintf("%s-%d", v.Clause, v.TestNumber)] = true
		}
		return set
	}
	want, got := rules(whole), rules(fixed)
	for rule := range got {
		if !want[rule] {
			t.Errorf("the output breaks PDF/UA-1 rule %s, which the whole export meets", rule)
		}
	}
}

// TestWriter_AddMissingLinks_TaggedNeedsElements locks that a tagged document
// gets no link whose Link element it cannot find: an untagged layout names no
// element.
func TestWriter_AddMissingLinks_TaggedNeedsElements(t *testing.T) {
	parts := openLinksFixture(t, "tagged-parts.pdf")
	want := pageLinks(t, parts)
	got := pageLinks(t, addMissingLinks(t, parts, openLinksFixture(t, "whole.pdf"), models.MissingLinksReport{Applied: true, Skipped: 2}))
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("links = %v, want %v", got, want)
	}
}

func TestWriter_AddMissingLinks_Errors(t *testing.T) {
	ctx := context.Background()
	parts := openLinksFixture(t, "parts.pdf")

	w := NewWriter(parts)
	defer func() { _ = w.Close() }()
	if report, err := w.AddMissingLinks(nil); report != nil || !errors.Is(err, ErrNilSource) {
		t.Errorf("AddMissingLinks(nil) = %v, %v, want ErrNilSource", report, err)
	}

	w = NewWriter(parts)
	defer func() { _ = w.Close() }()
	if err := w.DeletePages(6); err != nil {
		t.Fatalf("DeletePages: %v", err)
	}
	report, err := w.AddMissingLinks(openLinksFixture(t, "whole.pdf"))
	if err != nil {
		t.Fatalf("AddMissingLinks: %v", err)
	}
	err = w.WriteTo(ctx, &bytes.Buffer{})
	if !errors.Is(err, ErrPageCountMismatch) || !IsInvalidInput(err) {
		t.Errorf("WriteTo = %v, want an invalid-input ErrPageCountMismatch", err)
	}
	if report.Applied {
		t.Error("the report says the failed edit applied")
	}
}
