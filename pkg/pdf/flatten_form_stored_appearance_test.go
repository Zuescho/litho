package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// omegaFieldPDF builds a form that asks the viewer to regenerate its
// appearances and holds a text field whose value, "Ω1", lies outside
// WinAnsiEncoding, so no standard font draws it anew. Its stored appearance is
// content, drawing drawn with a font whose code 128 is the glyph Omega, and
// form, when not empty, is a form XObject the appearance paints as /FRM.
func omegaFieldPDF(content, form string) []byte {
	stream := func(dict, data string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
	}
	const font = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding << /Type /Encoding /Differences [128 /Omega] >> >>"
	formObj := "null"
	if form != "" {
		formObj = stream("/Type /XObject /Subtype /Form /BBox [0 0 100 20] /Resources << /Font << /F1 7 0 R >> >>", form)
	}
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /NeedAppearances true /DA (/Helv 12 Tf 0 g) >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (omega) /V <FEFF03A90031> /Rect [100 700 200 720] /F 4 /AP << /N 5 0 R >> >>",
		stream("/Type /XObject /Subtype /Form /BBox [0 0 100 20] /Resources << /Font << /F1 7 0 R >> /XObject << /FRM 6 0 R >> >>", content),
		formObj,
		font,
	})
}

// flattenOmega flattens the form of data and returns the output, or WriteTo's
// error.
func flattenOmega(t *testing.T, data []byte) ([]byte, error) {
	t.Helper()
	r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w := NewWriter(r)
	w.FlattenForm()
	var out bytes.Buffer
	err = w.WriteTo(context.Background(), &out)
	return out.Bytes(), err
}

// TestFlattenForm_BakesTheStoredAppearanceThatDrawsTheValue pins that a
// value no font draws anew is baked from the widget's stored appearance when
// that appearance draws the very value: with the ' operator, which a look for
// Tj and TJ misses, or in a form it paints. The page then reads the value.
// A stored appearance that draws another text fails the flatten with
// ErrFlattenIncomplete, as a value nothing draws does.
func TestFlattenForm_BakesTheStoredAppearanceThatDrawsTheValue(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, content, form string
		baked               bool
	}{
		{"quote operator", "/Tx BMC BT /F1 12 Tf 0 14 TL 2 20 Td (\\2001) ' ET EMC", "", true},
		{"painted form", "/Tx BMC q /FRM Do Q EMC", "BT /F1 12 Tf 2 5 Td (\\200 1) Tj ET", true},
		{"stale value", "/Tx BMC BT /F1 12 Tf 0 14 TL 2 20 Td (\\2002) ' ET EMC", "", false},
		{"nothing drawn", "/Tx BMC EMC", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := flattenOmega(t, omegaFieldPDF(tc.content, tc.form))
			if !tc.baked {
				if !errors.Is(err, ErrFlattenIncomplete) {
					t.Errorf("WriteTo: %v, want ErrFlattenIncomplete", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("WriteTo: %v", err)
			}
			r, err := Open(context.Background(), bytes.NewReader(out), int64(len(out)))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			fields, err := r.FormFields(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(fields) != 0 {
				t.Errorf("%d fields left after the flatten, want none", len(fields))
			}
			text, err := r.ExtractText(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(strings.Fields(text), ""); got != "Ω1" {
				t.Errorf("page text = %q, want the value Ω1", text)
			}
		})
	}
}
