package mutations

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/fieldname"
)

// deepFieldObjs returns a one-page document whose fields f0 to f(levels-2)
// each parent the next, the last a text field named leaf: listed in /Fields
// with registered, shown on the page with shown.
func deepFieldObjs(levels int, registered, shown bool) ([]string, string) {
	fields, annots := "[]", ""
	if registered {
		fields = "[4 0 R]"
	}
	if shown {
		annots = fmt.Sprintf(" /Annots [%d 0 R]", 3+levels)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields " + fields + " /DA (/Helv 10 Tf 0 g) >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792]" + annots + " >>",
	}
	parts := make([]string, 0, levels)
	for i := range levels - 1 {
		parent := "/FT /Tx "
		if i > 0 {
			parent = fmt.Sprintf("/Parent %d 0 R ", 3+i)
		}
		objs = append(objs, fmt.Sprintf("<< /T (f%d) %s/Kids [%d 0 R] >>", i, parent, 5+i))
		parts = append(parts, fmt.Sprintf("f%d", i))
	}
	objs = append(objs, fmt.Sprintf("<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /P 3 0 R /Parent %d 0 R /T (leaf) /FT /Tx /V (1) >>", 2+levels))
	return objs, strings.Join(append(parts, "leaf"), ".")
}

// TestSetFormFieldPastItsDepthIsNotNotFound pins that SetFormField answers
// fieldname.ErrFormTooLarge, not ErrFormFieldNotFound, for a field its search
// cannot reach for its depth bound: below maxFieldParentDepth in /Fields with
// no widget on a page, or shown only on a page under a /Parent chain past
// maxFieldTreeDepth. A field within the bounds is set, and a name no field
// begins is not found.
func TestSetFormFieldPastItsDepthIsNotNotFound(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name               string
		levels             int
		registered, shown  bool
		tooLarge, notFound bool
	}{
		{"in /Fields within the bound", maxFieldParentDepth + 1, true, false, false, false},
		{"in /Fields past the bound", maxFieldParentDepth + 2, true, false, true, false},
		{"in /Fields past the bound, shown on the page", maxFieldParentDepth + 2, true, true, false, false},
		{"on the page within the bound", maxFieldTreeDepth, false, true, false, false},
		{"on the page past the bound", maxFieldTreeDepth + 1, false, true, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			objs, name := deepFieldObjs(tc.levels, tc.registered, tc.shown)
			ctx, doc, alloc := setFormDoc(t, objs)
			err := SetFormField(ctx, alloc, doc, name, "2", FieldOptions{})
			switch {
			case tc.tooLarge && !errors.Is(err, fieldname.ErrFormTooLarge):
				t.Errorf("SetFormField = %v, want ErrFormTooLarge", err)
			case !tc.tooLarge && err != nil:
				t.Errorf("SetFormField = %v, want the field set", err)
			}

			ctx, doc, alloc = setFormDoc(t, objs)
			if err := SetFormField(ctx, alloc, doc, "absent", "2", FieldOptions{}); !errors.Is(err, ErrFormFieldNotFound) {
				t.Errorf("SetFormField on a name no field begins = %v, want ErrFormFieldNotFound", err)
			}
		})
	}
}
