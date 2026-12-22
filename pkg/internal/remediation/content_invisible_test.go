package remediation

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// invisibleDoc holds an optional content configuration with group 4 off and
// group 5 on, and an image and a form, object 6 and 7, the image under group
// 4.
func invisibleDoc(t *testing.T) (*invisibleFilter, ast.PdfDict) {
	t.Helper()
	doc := userUnitDoc(t, []string{
		"<< /Type /Catalog /Pages 2 0 R /OCProperties << /OCGs [4 0 R 5 0 R] /D << /OFF [4 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Type /OCG /Name (off) >>",
		"<< /Type /OCG /Name (on) >>",
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /OC 4 0 R /Length 1 >>\nstream\n\x00\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Length 0 >>\nstream\n\nendstream",
	})
	res := ast.PdfDict{
		"ExtGState": ast.PdfDict{
			"Z":  ast.PdfDict{"ca": ast.PdfInt(0), "CA": ast.PdfInt(0)},
			"F":  ast.PdfDict{"ca": ast.PdfInt(0)},
			"K":  ast.PdfDict{"CA": ast.PdfReal(0)},
			"O":  ast.PdfDict{"ca": ast.PdfInt(1), "CA": ast.PdfInt(1)},
			"H":  ast.PdfDict{"ca": ast.PdfReal(0.5)},
			"LW": ast.PdfDict{"LW": ast.PdfInt(2)},
		},
		"Properties": ast.PdfDict{"Off": ast.PdfIndirectRef{ObjectNum: 4}, "On": ast.PdfIndirectRef{ObjectNum: 5}},
		"XObject":    ast.PdfDict{"Im": ast.PdfIndirectRef{ObjectNum: 6}, "Fm": ast.PdfIndirectRef{ObjectNum: 7}},
	}
	f := &invisibleFilter{ctx: context.Background(), alloc: writer.NewDocumentAllocator(context.Background(), doc), doc: doc}
	return f, res
}

// operators returns the operators of data, space-separated.
func operators(t *testing.T, data string) string {
	t.Helper()
	ops, err := content.ParseStreamData(context.Background(), []byte(data), content.ForRepair())
	if err != nil {
		t.Fatalf("ParseStreamData: %v", err)
	}
	names := make([]string, len(ops))
	for i, op := range ops {
		names[i] = op.Operator
	}
	return strings.Join(names, " ")
}

// TestInvisibleFilterLeavesOutPaintUnderZeroAlpha pins what a constant alpha
// of 0 leaves out (ISO 32000-1, 11.3.7.2): the half of a painting it governs,
// an image, a shading, an inline image, and text, which keeps its place in
// rendering mode 3 or 7. A form, which may set its own alpha, and text in a
// form before it sets a rendering mode stay, counted as left.
func TestInvisibleFilterLeavesOutPaintUnderZeroAlpha(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, in, want string
		form           bool
		removed, left  int
	}{
		{name: "fill and stroke", in: "/Z gs 0 0 9 9 re f 0 0 9 9 re S 0 0 9 9 re B", want: "gs re n re n re n", removed: 3},
		{name: "fill alone", in: "/F gs 0 0 9 9 re B 0 0 9 9 re b* 0 0 9 9 re S", want: "gs re S re s re S", removed: 2},
		{name: "stroke alone", in: "/K gs 0 0 9 9 re B* 0 0 9 9 re b 0 0 9 9 re f", want: "gs re f* re f re f", removed: 2},
		{name: "clip kept", in: "/Z gs 0 0 9 9 re W f", want: "gs re W n", removed: 1},
		{name: "restored by Q", in: "q /Z gs 0 0 9 9 re f Q 0 0 9 9 re f", want: "q gs re n Q re f", removed: 1},
		{name: "reset by a later state", in: "/Z gs /O gs 0 0 9 9 re f", want: "gs gs re f"},
		{name: "state without alpha keeps it", in: "/Z gs /LW gs 0 0 9 9 re f", want: "gs gs re n", removed: 1},
		{name: "partial alpha stays", in: "/H gs 0 0 9 9 re f", want: "gs re f"},
		{name: "image shading inline image", in: "/F gs /Im Do /Sh sh BI /W 1 /H 1 /CS /G /BPC 8 ID \x00 EI 1 g", want: "gs g", removed: 3},
		{name: "form left", in: "/Z gs /Fm Do", want: "gs Do", left: 1},
		{name: "text fill", in: "/F gs BT /F1 9 Tf (a) Tj ET", want: "gs BT Tf Tr Tj Tr ET", removed: 1},
		{name: "text clip mode", in: "/Z gs BT 4 Tr (a) Tj ET", want: "gs BT Tr Tr Tj Tr ET", removed: 1},
		{name: "text in a form before Tr", in: "/F gs BT (a) Tj ET", form: true, want: "gs BT Tj ET", left: 1},
		{name: "text in a form after Tr", in: "/F gs BT 2 Tr (a) Tj ET", form: true, want: "gs BT Tr Tr Tj Tr ET", removed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, res := invisibleDoc(t)
			f.alpha = true
			out, changed := f.filter([]byte(tc.in), res, tc.form)
			got := tc.in
			if changed {
				got = string(out)
			}
			if ops := operators(t, got); ops != tc.want {
				t.Errorf("operators %q, want %q (output %q)", ops, tc.want, got)
			}
			if f.removed != tc.removed || f.left != tc.left {
				t.Errorf("removed %d, left %d; want %d, %d", f.removed, f.left, tc.removed, tc.left)
			}
		})
	}
}

// TestInvisibleFilterLeavesOutHiddenOptionalContent pins what optional
// content off under the default configuration leaves out: the painting in a
// BDC /OC sequence it hides, nested and unbalanced ones included, an XObject
// whose /OC is off, and hidden text whose advance places nothing visible, and
// that every /OC sequence loses its marks, other marked content keeping
// them. Hidden text placing visible
// text is drawn in mode 3, and left in a form, where the mode is inherited.
func TestInvisibleFilterLeavesOutHiddenOptionalContent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, in, want string
		form           bool
		removed, left  int
	}{
		{name: "hidden sequence", in: "/OC /Off BDC 0 0 9 9 re W f /Fm Do EMC 0 0 9 9 re f", want: "re W n re f", removed: 2},
		{name: "shown sequence", in: "/OC /On BDC 0 0 9 9 re f EMC", want: "re f"},
		{name: "other marked content", in: "/Span BMC /P << /MCID 0 >> BDC 0 0 9 9 re f EMC EMC", want: "BMC BDC re f EMC EMC"},
		{name: "nested in a hidden one", in: "/OC /Off BDC /Span BMC 0 0 9 9 re S EMC EMC", want: "BMC re n EMC", removed: 1},
		{name: "unbalanced to the end", in: "/OC /Off BDC 0 0 9 9 re f", want: "re n", removed: 1},
		{name: "image off", in: "/Im Do /Fm Do", want: "Do", removed: 1},
		{name: "inline OCMD", in: "/OC << /Type /OCMD /OCGs /Off >> BDC 0 0 9 9 re f EMC", want: "re n", removed: 1},
		{name: "hidden text alone on its line", in: "BT /OC /Off BDC (a) Tj EMC 0 -9 Td (b) Tj ET", want: "BT Td Tj ET", removed: 1},
		{name: "quote operators", in: "BT /OC /Off BDC (a) ' 1 2 (b) \" EMC ET", want: "BT T* Tw Tc T* ET", removed: 2},
		{name: "hidden text placing visible text", in: "BT /OC /Off BDC (a) Tj EMC (b) Tj ET", want: "BT Tr Tj Tr Tj ET", removed: 1},
		{name: "hidden text placing visible text in a form", in: "BT /OC /Off BDC (a) Tj EMC (b) Tj ET", form: true, want: "BT Tj Tj ET", left: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, res := invisibleDoc(t)
			f.oc = true
			out, changed := f.filter([]byte(tc.in), res, tc.form)
			got := tc.in
			if changed {
				got = string(out)
			}
			if ops := operators(t, got); ops != tc.want {
				t.Errorf("operators %q, want %q (output %q)", ops, tc.want, got)
			}
			if f.removed != tc.removed || f.left != tc.left {
				t.Errorf("removed %d, left %d; want %d, %d", f.removed, f.left, tc.removed, tc.left)
			}
		})
	}
}

// TestDropInvisiblePaintKeepsKnockoutElements pins that paint under a constant
// alpha of 0 stays in a knockout group (ISO 32000-1, 11.4.6), and in a form
// with no group that one draws, where it takes away what was painted before
// it, and goes from a group that is not knockout.
func TestDropInvisiblePaintKeepsKnockoutElements(t *testing.T) {
	t.Parallel()
	form := func(dict, data string) string {
		return fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 9 9] /Resources << /ExtGState << /Z << /ca 0 >> >> "+
			"/XObject << /In %s >> >> %s /Length %d >>\nstream\n%s\nendstream", "7 0 R", dict, len(data), data)
	}
	const paint = "/Z gs 0 0 9 9 re f"
	doc := userUnitDoc(t, []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /XObject << /K 5 0 R /N 6 0 R >> >> >>",
		"<< /Length 11 >>\nstream\n/K Do /N Do\nendstream",
		form("/Group << /S /Transparency /K true >>", paint+" /In Do"),
		form("/Group << /S /Transparency >>", paint),
		form("", paint),
	})
	ctx := context.Background()
	alloc := writer.NewDocumentAllocator(ctx, doc)
	n, err := DropInvisiblePaint(ctx, alloc, doc)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d operations left out, want the one of the group that is not knockout", n)
	}
	for num, want := range map[int]bool{5: false, 6: true, 7: false} {
		if _, rewritten := alloc.Pending()[num]; rewritten != want {
			t.Errorf("form %d rewritten = %v, want %v", num, rewritten, want)
		}
	}
}
