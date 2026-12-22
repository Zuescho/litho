package pdf

import (
	"bytes"
	"context"
	"image"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestWriter_SeparatePageResources locks the edit on the export it is for:
// shared.pdf is a tagged document of three pages LibreOffice wrote, with one
// picture on each page and one /Resources for all. Every page then names its
// own picture alone, and draws what it drew.
func TestWriter_SeparatePageResources(t *testing.T) {
	ctx := context.Background()
	before, err := OpenFile(ctx, "testdata/resources/shared.pdf")
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	t.Cleanup(func() { _ = before.Close() })

	w := NewWriter(before)
	t.Cleanup(func() { _ = w.Close() })
	w.SeparatePageResources()
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	after := openBytes(t, out.Bytes())

	var named []string
	for page := 1; page <= 3; page++ {
		if got := xObjectNames(t, before, page); len(got) != 3 {
			t.Fatalf("page %d of the source names %q, want the pictures of all pages", page, got)
		}
		got := xObjectNames(t, after, page)
		if len(got) != 1 || slices.Contains(named, got[0]) {
			t.Errorf("page %d names %q, want its own picture alone", page, got)
		}
		named = append(named, got...)
		if !slices.Equal(pixels(t, before, page), pixels(t, after, page)) {
			t.Errorf("page %d draws something else", page)
		}
	}
}

// xObjectNames returns the names of the page's /XObject dictionary.
func xObjectNames(t *testing.T, r *Reader, page int) []string {
	t.Helper()
	ctx := context.Background()
	resolved, err := r.resolvePage(ctx, page)
	if err != nil {
		t.Fatalf("resolvePage(%d): %v", page, err)
	}
	xobjects, err := document.ResolveDict(ctx, r.doc, resolved.DrawResources["XObject"])
	if err != nil {
		t.Fatalf("page %d /XObject: %v", page, err)
	}
	var names []string
	for name := range xobjects {
		names = append(names, string(name))
	}
	return names
}

func pixels(t *testing.T, r *Reader, page int) []byte {
	t.Helper()
	img, err := r.RenderPage(context.Background(), page, WithRenderDPI(50))
	if err != nil {
		t.Fatalf("RenderPage(%d): %v", page, err)
	}
	return img.(*image.NRGBA).Pix
}
