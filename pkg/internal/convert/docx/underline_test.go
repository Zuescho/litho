package docx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// filledPaths returns the filled paths of frags and the groups inside
// them, in paint order.
func filledPaths(frags []typeset.Fragment) []*typeset.Path {
	var out []*typeset.Path
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Path:
			if v.Fill != nil {
				out = append(out, v)
			}
		case *typeset.Group:
			out = append(out, filledPaths(v.Content)...)
		}
	}
	return out
}

// TestWrapper_DrawsNoDecoration locks that a hyperlink and a comment's
// range draw no decoration of their own: an underlined run inside one is
// underlined once, and a run without an underline beside it none.
//
// # Corpus evidence
//
//   - litho/docx: hyperlinks, openxmlsdk/docx: hyperlink/hyperlink.docx,
//     poi/docx: document/delins.docx, 57312.docx: litho filled each
//     hyperlink's underline twice, the link element repeating its first
//     run's; Word prints one rectangle.
func TestWrapper_DrawsNoDecoration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"hyperlink", `<w:p><w:bookmarkStart w:id="1" w:name="h"/><w:bookmarkEnd w:id="1"/><w:hyperlink w:anchor="h"><w:r><w:rPr><w:u w:val="single"/></w:rPr><w:t>Link</w:t></w:r></w:hyperlink></w:p>`, 1},
		{"hyperlink, second run plain", `<w:p><w:bookmarkStart w:id="1" w:name="h"/><w:bookmarkEnd w:id="1"/><w:hyperlink w:anchor="h"><w:r><w:rPr><w:u w:val="single"/></w:rPr><w:t xml:space="preserve">Link </w:t></w:r><w:r><w:t>plain</w:t></w:r></w:hyperlink></w:p>`, 1},
		{"plain hyperlink", `<w:p><w:bookmarkStart w:id="1" w:name="h"/><w:bookmarkEnd w:id="1"/><w:hyperlink w:anchor="h"><w:r><w:t>Link</w:t></w:r></w:hyperlink></w:p>`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := convertBytes(t, docx(t, tc.body, nil), office.Options{})
			if got := len(filledPaths(doc.Pages[0].Content)); got != tc.want {
				t.Errorf("%d filled paths, want %d", got, tc.want)
			}
		})
	}
}
