package annotation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/models"
)

// fieldChain returns the objects of a chain of levels fields, numbered from
// first on, each the parent of the next, the last a text field storing 1:
// its fully qualified name has levels parts, and the descent from the first
// reads it at depth levels-1. The root states the field type too, which a
// widget no /Fields lists is found by.
func fieldChain(first, levels int) []string {
	objs := make([]string, levels)
	for i := range levels - 1 {
		parent := "/FT /Tx "
		if i > 0 {
			parent = fmt.Sprintf("/Parent %d 0 R ", first+i-1)
		}
		objs[i] = fmt.Sprintf("<< /T (f%d) %s/Kids [%d 0 R] >>", i, parent, first+i+1)
	}
	objs[levels-1] = fmt.Sprintf("<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /Parent %d 0 R /T (leaf) /FT /Tx /V (1) >>", first+levels-2)
	return objs
}

// listings are the two listings of a form, each of which fails whole.
var listings = map[string]func(context.Context, *document.Document) ([]models.FormField, error){
	"ExtractFormFields": ExtractFormFields,
	"ExtractFormData":   ExtractFormData,
}

// TestFormDepthFailsTheListing pins that a field below maxFieldTreeDepth
// fails both listings with fieldname.ErrFormTooLarge, reached from /Fields
// and from the page's widget alone, and that a tree just within it lists its
// field: the bound on depth is a cut of the listing, not a skipped subtree.
// The cycle guards are no cut: the tests of cyclic /Kids and /Parent chains
// list their forms without an error.
func TestFormDepthFailsTheListing(t *testing.T) {
	t.Parallel()

	head := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields %s >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [%d 0 R] >>",
	}
	doc := func(t *testing.T, levels int, registered bool) *document.Document {
		t.Helper()
		fields := "[]"
		if registered {
			fields = "[4 0 R]"
		}
		objs := append([]string{fmt.Sprintf(head[0], fields), head[1], fmt.Sprintf(head[2], 3+levels)}, fieldChain(4, levels)...)
		_, d := widgetDoc(t, objs)
		return d
	}
	for _, registered := range []bool{true, false} {
		t.Run(fmt.Sprintf("registered %v", registered), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()

			fields, err := ExtractFormFields(ctx, doc(t, maxFieldTreeDepth+1, registered))
			if err != nil || len(fields) != 1 || fields[0].Value != "1" {
				t.Fatalf("a tree of %d levels = %+v, %v; want its one field", maxFieldTreeDepth+1, fields, err)
			}
			deep := doc(t, maxFieldTreeDepth+2, registered)
			for call, list := range listings {
				got, err := list(ctx, deep)
				if !errors.Is(err, fieldname.ErrFormTooLarge) || got != nil {
					t.Errorf("%s on a tree of %d levels = %d fields, %v; want none and ErrFormTooLarge", call, maxFieldTreeDepth+2, len(got), err)
				}
			}
		})
	}
}

// TestFormXFAPastItsBoundFailsTheListing pins that an XFA packet past
// maxXFADataSize fails the listing: the fields its data alone names would be
// missing. A malformed packet still leaves the AcroForm fields listed.
func TestFormXFAPastItsBoundFailsTheListing(t *testing.T) {
	t.Parallel()

	build := func(xfa []byte) *document.Document {
		return scriptDoc(t, false,
			[]byte("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /XFA 5 0 R >> >>"),
			[]byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
			[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"),
			[]byte("<< /FT /Tx /T (name) /V (1) >>"),
			streamObject(t, xfa, true),
		)
	}
	ctx := context.Background()
	large := build(bytes.Repeat([]byte(" "), maxXFADataSize+1))
	for call, list := range listings {
		got, err := list(ctx, large)
		if !errors.Is(err, fieldname.ErrFormTooLarge) || got != nil {
			t.Errorf("%s past the XFA bound = %d fields, %v; want none and ErrFormTooLarge", call, len(got), err)
		}
	}
	got, err := ExtractFormFields(ctx, build([]byte("<xdp:xdp><xfa:datasets><xfa:data><broken")))
	if err != nil || len(got) != 1 || got[0].Name != "name" {
		t.Errorf("a malformed XFA packet = %+v, %v; want the AcroForm field", got, err)
	}
}

// TestFormXFAPathsCountAgainstTheTextBound pins that the dotted paths of an
// XFA data tree count against the text bound of the listing: a tree 20
// elements deep, each named 100 bytes, over 100 leaves, repeats a path of
// 2 KB at every leaf, 200 KB in all, and fails both listings under a text
// bound of 64 KiB; under the default bound it lists every leaf.
func TestFormXFAPathsCountAgainstTheTextBound(t *testing.T) {
	t.Parallel()

	var x bytes.Buffer
	x.WriteString("<xdp:xdp><xfa:datasets><xfa:data>")
	name := bytes.Repeat([]byte("n"), 100)
	for range 20 {
		fmt.Fprintf(&x, "<%s>", name)
	}
	for i := range 100 {
		fmt.Fprintf(&x, "<x%d>v</x%d>", i, i)
	}
	for range 20 {
		fmt.Fprintf(&x, "</%s>", name)
	}
	x.WriteString("</xfa:data></xfa:datasets></xdp:xdp>")
	build := func(bounded bool) *document.Document {
		return scriptDoc(t, bounded,
			[]byte("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /XFA 5 0 R >> >>"),
			[]byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
			[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"),
			[]byte("<< /FT /Tx /T (name) /V (1) >>"),
			streamObject(t, x.Bytes(), true),
		)
	}
	ctx := context.Background()
	all, err := ExtractFormFields(ctx, build(false))
	if err != nil || len(all) != 101 {
		t.Fatalf("default bound: %d fields, %v; want the field and 100 XFA leaves", len(all), err)
	}
	bounded := build(true)
	for call, list := range listings {
		got, err := list(ctx, bounded)
		if !errors.Is(err, fieldname.ErrFormTooLarge) || got != nil {
			t.Errorf("%s past the text bound = %d fields, %v; want none and ErrFormTooLarge", call, len(got), err)
		}
	}
}
