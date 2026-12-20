package pdf

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/filter"
)

// outlineAttributesPDF builds three pages under an outline whose items carry
// what ISO 32000-1, 12.3.3, Table 153 lets an item carry beyond a title and a
// page: a closed item with a colour and a style opening page 1 at a zoom, its
// child opening page 2 through a named destination, a URI action, a
// JavaScript action held in its own object, and a GoTo action opening page 3
// at a rectangle.
func outlineAttributesPDF() []byte {
	const script = "app.alert(1);"
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /Outlines 6 0 R /Names << /Dests 13 0 R >> >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Type /Outlines /First 7 0 R /Last 11 0 R /Count 4 >>",
		"<< /Title (Closed) /Parent 6 0 R /Next 9 0 R /First 8 0 R /Last 8 0 R /Count -1 /C [1 0 0] /F 2 /Dest [3 0 R /XYZ 72 700 2] >>",
		"<< /Title (Child) /Parent 7 0 R /Dest (chap2) >>",
		"<< /Title (Link) /Parent 6 0 R /Prev 7 0 R /Next 10 0 R /A << /S /URI /URI (https://example.com/) >> >>",
		"<< /Title (Script) /Parent 6 0 R /Prev 9 0 R /Next 11 0 R /A 12 0 R >>",
		"<< /Title (Third) /Parent 6 0 R /Prev 10 0 R /A << /S /GoTo /D [5 0 R /FitR 1 2 3 4] >> >>",
		"<< /S /JavaScript /JS 14 0 R >>",
		"<< /Names [(chap2) [4 0 R /FitH 500]] >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(script), script),
	})
}

// outlineItemSummaries reads the outline of data, depth first, as one line an
// item: its title, colour, style, /Count, the destination it opens with the
// page as its 1-based number, and the kind of any other action it runs, with
// a JavaScript action's script.
func outlineItemSummaries(t *testing.T, data []byte) []string {
	t.Helper()
	tree := readOutputTree(t, data)
	ctx := tree.ctx
	pageNum := make(map[int]int, len(tree.pages))
	for i, p := range tree.pages {
		pageNum[p.Ref.ObjectNum] = i + 1
	}
	text := func(obj ast.PdfObject) string {
		resolved, _ := document.ResolveObject(ctx, tree.doc, obj)
		switch v := resolved.(type) {
		case nil:
			return "-"
		case ast.PdfArray:
			parts := make([]string, len(v))
			for i, e := range v {
				if ref, isRef := e.(ast.PdfIndirectRef); isRef && i == 0 {
					parts[i] = fmt.Sprintf("p%d", pageNum[ref.ObjectNum])
					continue
				}
				if name, isName := e.(ast.PdfName); isName {
					parts[i] = string(name)
					continue
				}
				parts[i] = fmt.Sprint(e)
			}
			return "[" + strings.Join(parts, " ") + "]"
		case ast.PdfString:
			return string(v)
		case ast.PdfName:
			return string(v)
		}
		return fmt.Sprint(resolved)
	}
	// A named destination reads as the explicit destination it names.
	namedOrExplicit := func(obj ast.PdfObject) ast.PdfObject {
		if s, isString := mustResolve(ctx, tree.doc, obj).(ast.PdfString); isString {
			arr, err := document.ResolveNamedDest(ctx, tree.doc, string(s))
			if err != nil {
				t.Fatalf("resolving the named destination %q: %v", s, err)
			}
			return arr
		}
		return obj
	}
	catalog, err := document.ResolveCatalog(ctx, tree.doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	var out []string
	var walk func(first ast.PdfObject, depth int)
	walk = func(first ast.PdfObject, depth int) {
		for item, n := tree.dict(first), 0; item != nil && n < 32; item, n = tree.dict(item["Next"]), n+1 {
			dest := text(namedOrExplicit(item["Dest"]))
			action := "-"
			if a := tree.dict(item["A"]); a != nil {
				switch kind, _ := a["S"].(ast.PdfName); kind {
				case "GoTo":
					dest = text(namedOrExplicit(a["D"]))
				case "JavaScript":
					script := "?"
					if stream, isStream := mustResolve(ctx, tree.doc, a["JS"]).(ast.PdfStream); isStream {
						if b, err := filter.DecodeStream(ctx, stream); err == nil {
							script = string(b)
						}
					}
					action = "JavaScript " + script
				default:
					action = string(kind) + " " + text(a["URI"])
				}
			}
			out = append(out, fmt.Sprintf("%s%s C=%s F=%s Count=%s dest=%s action=%s",
				strings.Repeat("  ", depth), text(item["Title"]), text(item["C"]), text(item["F"]), text(item["Count"]), dest, action))
			walk(item["First"], depth+1)
		}
	}
	walk(tree.dict(catalog.Dict["Outlines"])["First"], 0)
	return out
}

// mustResolve returns obj resolved in doc, nil when it does not resolve.
func mustResolve(ctx context.Context, doc *document.Document, obj ast.PdfObject) ast.PdfObject {
	resolved, _ := document.ResolveObject(ctx, doc, obj)
	return resolved
}

// TestSplitAndMerge_CarryOutlineItemsWhole pins that a split and a merge
// write each outline item they carry as the source holds it, at the pages of
// the output: its colour and style, whether it is closed, the view its
// destination opens the page at, named destinations read to the page they
// name, and the actions that open no page.
//
// ISO 32000-1, 12.3.3, Table 153 gives an outline item its /C, /F and the sign
// of its /Count, and 12.3.2.2 the fit type and coordinates of a destination.
// Split and Merge rebuilt each item from its title and page alone, every one
// open on the whole page, and dropped an item opening no page.
//
// # Corpus evidence
//
//   - pdfjs outlines_for_editor.pdf: a merge wrote "External URL", "Remote
//     PDF link" and "Next Page action" with no action, and a split of every
//     page dropped them.
//   - pdfjs issue3214.pdf: a merge lost the colour and style of its items.
func TestSplitAndMerge_CarryOutlineItemsWhole(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src := outlineAttributesPDF()
	items := func(offset int, keepThird bool) []string {
		p := func(n int) string { return fmt.Sprintf("p%d", n+offset) }
		out := []string{
			"Closed C=[1 0 0] F=2 Count=-1 dest=[" + p(1) + " XYZ 72 700 2] action=-",
			"  Child C=- F=- Count=- dest=[" + p(2) + " FitH 500] action=-",
			"Link C=- F=- Count=- dest=- action=URI https://example.com/",
			"Script C=- F=- Count=- dest=- action=JavaScript app.alert(1);",
		}
		if keepThird {
			out = append(out, "Third C=- F=- Count=- dest=["+p(3)+" FitR 1 2 3 4] action=-")
		}
		return out
	}
	if got, want := outlineItemSummaries(t, src), items(0, true); !slices.Equal(got, want) {
		t.Fatalf("source outline reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	for _, tc := range []struct {
		name  string
		pages []int
		want  []string
	}{
		{"every page", []int{1, 2, 3}, items(0, true)},
		{"page 3 dropped", []int{1, 2}, items(0, false)},
	} {
		t.Run("split "+tc.name, func(t *testing.T) {
			t.Parallel()
			r := openBytes(t, src)
			defer r.Close()
			var out bytes.Buffer
			if err := Split(ctx, r, tc.pages, &out); err != nil {
				t.Fatalf("Split: %v", err)
			}
			if got := outlineItemSummaries(t, out.Bytes()); !slices.Equal(got, tc.want) {
				t.Errorf("outline\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}

	t.Run("merge", func(t *testing.T) {
		t.Parallel()
		first, second := openBytes(t, src), openBytes(t, src)
		defer first.Close()
		defer second.Close()
		var out bytes.Buffer
		if err := Merge(ctx, []*Reader{first, second}, &out); err != nil {
			t.Fatalf("Merge: %v", err)
		}
		want := append(items(0, true), items(3, true)...)
		if got := outlineItemSummaries(t, out.Bytes()); !slices.Equal(got, want) {
			t.Errorf("outline\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
}
