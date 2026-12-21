package remediation

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// contentArtifactPDF builds a tagged one-page document drawing body, with two
// forms: /Tagged marks its content, /Plain does not.
func contentArtifactPDF(body string) []byte {
	const (
		tagged = "/P <</MCID 1>> BDC 0 0 m 1 1 l S EMC"
		plain  = "0 0 m 1 1 l S"
	)
	stream := func(dict, data string) string {
		return "<< " + dict + " /Length " + strconv.Itoa(len(data)) + " >>\nstream\n" + data + "\nendstream"
	}
	return buildStructPDF(
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R"+
			" /Resources << /XObject << /Tagged 6 0 R /Plain 7 0 R >>"+
			" /Properties << /Named << /MCID 2 >> /Layer << /Type /OCG /Name (L) >> >> >> >>",
		stream("", body),
		"<< /Type /StructTreeRoot >>",
		stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", tagged),
		stream("/Type /XObject /Subtype /Form /BBox [0 0 1 1]", plain),
	)
}

// TestFixContentArtifact pins that a tagged page's graphics outside every
// marked-content sequence go in /Artifact sequences (ISO 14289-1, 7.1 t3), a
// path whole, and that text the page cannot tag, a page with no marked
// content, a form that marks content and the source stream are left alone.
func TestFixContentArtifact(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	const tag = "/P <</MCID 0>> BDC BT /F1 9 Tf (body) Tj ET EMC\n"
	for _, tc := range []struct {
		name  string
		body  string
		want  string
		fixed bool
	}{
		{
			name:  "a path is an artifact, and text with no /ParentTree array to tag it stays",
			body:  tag + "q 1 0 0 RG 0 0 m 10 0 l S Q BT /F1 9 Tf 0 0 Td (footer) Tj ET 0 0 5 5 re f",
			want:  "BDC BT Tf Tj ET EMC q RG BMC m l S EMC Q BT Tf Td Tj ET BMC re f EMC",
			fixed: true,
		},
		{
			name:  "consecutive paths share one sequence",
			body:  tag + "0 0 m 1 1 l S 0 0 5 5 re f",
			want:  "BDC BT Tf Tj ET EMC BMC m l S re f EMC",
			fixed: true,
		},
		{
			name: "a clip path ended by n is no painting",
			body: tag + "0 0 5 5 re W n",
			want: "BDC BT Tf Tj ET EMC re W n",
		},
		{
			name:  "a form marking nothing is an artifact",
			body:  tag + "/Plain Do",
			want:  "BDC BT Tf Tj ET EMC BMC Do EMC",
			fixed: true,
		},
		{
			name: "a form marking content stays as it is",
			body: tag + "/Tagged Do",
			want: "BDC BT Tf Tj ET EMC Do",
		},
		{
			name:  "content in an optional content sequence is wrapped inside it",
			body:  tag + "/OC /Layer BDC 0 0 m 1 1 l S EMC",
			want:  "BDC BT Tf Tj ET EMC BDC BMC m l S EMC EMC",
			fixed: true,
		},
		{
			name:  "an MCID named from /Properties tags",
			body:  "/P /Named BDC 0 0 m 1 1 l S EMC 0 0 5 5 re f",
			want:  "BDC m l S EMC BMC re f EMC",
			fixed: true,
		},
		{
			name: "a page whose sequences tag nothing is left alone",
			body: "/OC /Layer BDC 0 0 m 1 1 l S EMC BT /F1 9 Tf (text) Tj ET",
			want: "BDC m l S EMC BT Tf Tj ET",
		},
		{
			name: "content under an artifact stays as it is",
			body: tag + "/Artifact BMC /Span <<>> BDC 0 0 m 1 1 l S EMC EMC",
			want: "BDC BT Tf Tj ET EMC BMC BDC m l S EMC EMC",
		},
		{
			name: "a page holding no marked content is left to content-tag",
			body: "0 0 m 1 1 l S",
			want: "m l S",
		},
		{
			name: "a page fully tagged is left alone",
			body: tag,
			want: "BDC BT Tf Tj ET EMC",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, alloc := newTestDoc(t, contentArtifactPDF(tc.body))
			descs, err := fixContentArtifact(ctx, alloc, doc, Options{}, nil, "PDF/UA-1")
			if err != nil {
				t.Fatalf("fixContentArtifact: %v", err)
			}
			if _, written := alloc.Pending()[4]; written {
				t.Error("the source stream was rewritten")
			}
			page := resolveFromAllocOrDoc(ctx, alloc, doc, ast.PdfIndirectRef{ObjectNum: 3})
			data, err := liveContentBytes(ctx, alloc, doc, page["Contents"])
			if err != nil {
				t.Fatalf("page content: %v", err)
			}
			ops, err := content.ParseStreamData(ctx, data)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			got := make([]string, 0, len(ops))
			for _, op := range ops {
				got = append(got, op.Operator)
				if op.Operator == "BMC" && (len(op.Operands) != 1 || op.Operands[0] != ast.PdfName("Artifact")) {
					t.Errorf("BMC operands = %v, want /Artifact", op.Operands)
				}
			}
			if strings.Join(got, " ") != tc.want {
				t.Errorf("page reads %q, want %q", strings.Join(got, " "), tc.want)
			}
			if got := len(descs) == 1; got != tc.fixed {
				t.Errorf("descriptions = %v, want a fix: %v", descs, tc.fixed)
			}
		})
	}
}
