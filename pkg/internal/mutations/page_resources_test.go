package mutations

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// resourcesPDF returns two pages sharing the /Resources at object 5. page goes
// into the first page, and filter into its content stream, object 6; the second page
// uses /Im2 alone. extra objects start at 10.
func resourcesPDF(resources, page, filter, content string, extra ...string) []byte {
	stream := func(dict, data string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
	}
	image := stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "x")
	return fieldObjsPDF(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /MediaBox [0 0 200 200] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R " + page + " >>",
		"<< /Type /Page /Parent 2 0 R /Contents 7 0 R /Resources 5 0 R >>",
		resources,
		stream(filter, content),
		stream("", "/Im2 Do"),
		image,
		image,
	}, extra...))
}

// separate runs [SeparatePageResources] and returns how many pages changed and
// the names the first page's own dictionary holds, with the entries that are no
// category or an empty one, nil when it has none.
func separate(t *testing.T, data []byte) (int, []string) {
	t.Helper()
	ctx := context.Background()
	doc, _, alloc := bakeDoc(t, data)
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		t.Fatal(err)
	}
	n, err := SeparatePageResources(ctx, alloc, doc, pages)
	if err != nil {
		t.Fatalf("SeparatePageResources: %v", err)
	}
	return n, ownNames(alloc, pages[0])
}

func ownNames(alloc *writer.ObjAllocator, page *document.Page) []string {
	res, ok := latestPageDict(alloc, page)["Resources"].(ast.PdfDict)
	if !ok {
		return nil
	}
	names := []string{}
	for key, obj := range res {
		category, ok := obj.(ast.PdfDict)
		if !ok || len(category) == 0 {
			names = append(names, string(key))
		}
		for name := range category {
			names = append(names, string(key)+"/"+string(name))
		}
	}
	slices.Sort(names)
	return names
}

func TestSeparatePageResources(t *testing.T) {
	t.Parallel()
	const (
		images = "/XObject << /Im1 8 0 R /Im2 9 0 R >>"
		shares = "/Resources 5 0 R"
		form   = "<< /Type /XObject /Subtype /Form /BBox [0 0 9 9] /Length 7 %s >>\nstream\n/Im2 Do\nendstream"
	)
	own := fmt.Sprintf(form, "/Resources << /XObject << /Im2 9 0 R >> >>")
	bare := fmt.Sprintf(form, "")

	for _, tc := range []struct {
		name, resources, page, content, filter string
		extra                                  []string
		pages                                  int
		want                                   string
	}{
		{name: "each page its image", resources: images + " /ProcSet [/PDF]", page: shares, content: "/Im1 Do", pages: 2, want: "ProcSet XObject/Im1"},
		{name: "a name written with a code", resources: images, page: shares, content: "/#49m1 Do", pages: 2, want: "XObject/Im1"},
		{name: "a page that uses nothing", resources: images, page: shares, content: "0 0 9 9 re f", pages: 2, want: "XObject"},
		{name: "a page that uses all of it", resources: images, page: shares, content: "/Im1 Do /Im2 Do", pages: 1},
		{name: "default colour spaces apply unnamed", resources: images + " /ColorSpace << /DefaultRGB [/ICCBased 10 0 R] /CS1 /DeviceRGB >>", page: shares, content: "1 0 0 rg /Im1 Do", pages: 2, want: "ColorSpace/DefaultRGB XObject/Im1"},
		{name: "a dictionary of its own", resources: images, page: "/Resources << " + images + " >>", content: "/Im1 Do", want: "XObject/Im1 XObject/Im2"},
		{name: "content that does not decode", resources: images, page: shares, content: "/Im1 Do", filter: "/Filter /FlateDecode", pages: 1},
		{name: "a form with resources", resources: "/XObject << /Im1 8 0 R /Im2 9 0 R /Fm 10 0 R >>", page: shares, content: "/Fm Do", extra: []string{own}, pages: 2, want: "XObject/Fm"},
		{name: "a form that borrows", resources: "/XObject << /Im1 8 0 R /Im2 9 0 R /Fm 10 0 R >>", page: shares, content: "/Fm Do", extra: []string{bare}, pages: 1},
		{name: "a nested form that borrows", resources: "/XObject << /Im1 8 0 R /Im2 9 0 R /Fm 10 0 R >>", page: shares, content: "/Fm Do", extra: []string{fmt.Sprintf(form, "/Resources << /XObject << /A 10 0 R /B 11 0 R >> >>"), bare}, pages: 1},
		{name: "a form that draws itself", resources: "/XObject << /Im1 8 0 R /Im2 9 0 R /Fm 10 0 R >>", page: shares, content: "/Fm Do", extra: []string{fmt.Sprintf(form, "/Resources << /XObject << /A 10 0 R >> >>")}, pages: 2, want: "XObject/Fm"},
		{name: "a soft mask that borrows", resources: images + " /ExtGState << /G << /SMask << /S /Alpha /G 10 0 R >> >> >>", page: shares, content: "/G gs", extra: []string{bare}, pages: 1},
		{name: "a Type 3 font that borrows", resources: images + " /Font << /T3 << /Type /Font /Subtype /Type3 >> >>", page: shares, content: "/T3 9 Tf", pages: 1},
		{name: "a Type 3 font of a graphics state", resources: images + " /ExtGState << /G << /Font [10 0 R 9] >> >>", page: shares, content: "/G gs", extra: []string{"<< /Type /Font /Subtype /Type3 >>"}, pages: 1},
		{name: "an appearance that borrows", resources: images, page: shares + " /Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N << /On 10 0 R >> >> >>]", content: "/Im1 Do", extra: []string{bare}, pages: 1},
		{name: "an appearance with resources", resources: images, page: shares + " /Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 9 9] /AP << /N 10 0 R >> >>]", content: "/Im1 Do", extra: []string{own}, pages: 2, want: "XObject/Im1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			n, names := separate(t, resourcesPDF("<< "+tc.resources+" >>", tc.page, tc.filter, tc.content, tc.extra...))
			if n != tc.pages || strings.Join(names, " ") != tc.want {
				t.Errorf("SeparatePageResources = %d pages, the first with %q, want %d and %q", n, names, tc.pages, tc.want)
			}
		})
	}
}

// Pages that inherit one dictionary from the page tree share it too.
func TestSeparatePageResources_Inherited(t *testing.T) {
	t.Parallel()
	data := resourcesPDF("<< /XObject << /Im1 8 0 R /Im2 9 0 R >> >>", "", "", "/Im1 Do")
	text := strings.Replace(string(data), "/Contents 7 0 R /Resources 5 0 R", "/Contents 7 0 R                 ", 1)
	text = strings.Replace(text, "/MediaBox [0 0 200 200]", "/MediaBox [0 0 9 9]/Resources 5 0 R", 1)
	n, names := separate(t, []byte(text))
	if n != 2 || strings.Join(names, " ") != "XObject/Im1" {
		t.Errorf("SeparatePageResources = %d pages, the first with %q, want 2 and XObject/Im1", n, names)
	}
}

// Pages that share one content stream naming many resources stop getting a
// dictionary each once [maxSeparatedResources] is spent.
func TestSeparatePageResources_StaysInItsBudget(t *testing.T) {
	t.Parallel()
	const pages, names = 60, 50_000
	var kids, xobjects, content strings.Builder
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", 6+i)
	}
	for i := range names {
		fmt.Fprintf(&xobjects, "/I%d 5 0 R ", i)
		fmt.Fprintf(&content, "/I%d Do ", i)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 9 9] /Resources 3 0 R >>", kids.String(), pages),
		"<< /XObject << /Unused 5 0 R " + xobjects.String() + ">> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", content.Len(), content.String()),
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1 >>\nstream\nx\nendstream",
	}
	for range pages {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>")
	}
	if n, _ := separate(t, fieldObjsPDF(objs)); n != maxSeparatedResources/names {
		t.Errorf("SeparatePageResources = %d pages, want %d", n, maxSeparatedResources/names)
	}
}
