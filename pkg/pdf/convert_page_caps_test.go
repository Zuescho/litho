package pdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_CommentsPastThePageCapOfAText holds what [WithComments]
// states of a page of a text document: past 2,048 comments on one page the
// rest are left out with a warning, and the conversion goes on.
func TestConvert_CommentsPastThePageCapOfAText(t *testing.T) {
	if raceEnabled {
		t.Skip("runs in one goroutine, where the race detector has nothing to report")
	}
	t.Parallel()
	const n = 2049
	var body, notes strings.Builder
	body.WriteString(`<w:p><w:pPr><w:spacing w:after="0" w:line="60" w:lineRule="exact"/></w:pPr>`)
	for i := range n {
		fmt.Fprintf(&body, `<w:commentRangeStart w:id="%d"/><w:r><w:rPr><w:sz w:val="4"/></w:rPr><w:t xml:space="preserve">w </w:t></w:r>`+
			`<w:commentRangeEnd w:id="%d"/><w:r><w:rPr><w:sz w:val="4"/></w:rPr><w:commentReference w:id="%d"/></w:r>`, i, i, i)
		fmt.Fprintf(&notes, `<w:comment w:id="%d" w:author="A" w:date="2026-01-01T00:00:00Z"><w:p><w:r><w:t>c%d</w:t></w:r></w:p></w:comment>`, i, i)
	}
	body.WriteString(`</w:p>`)
	src := commentedDOCX(t, body.String(), notes.String())
	ctx := context.Background()
	var out bytes.Buffer
	rep, err := FromDOCX(bytes.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithComments(models.CommentsAnnotations)).WriteTo(ctx, &out)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if rep.Pages != 1 {
		t.Fatalf("pages = %d, want the comments on one page", rep.Pages)
	}
	warned := false
	for _, w := range rep.Warnings {
		warned = warned || w.Code == models.WarningLimitReached
	}
	if !warned {
		t.Errorf("warnings = %v, want a %s", rep.Warnings, models.WarningLimitReached)
	}
	r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	annots, err := r.ExtractAnnotations(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(annots) != 2048 {
		t.Errorf("annotations = %d, want 2048", len(annots))
	}
}

// TestConvert_FormFieldsPastThePageCapOfAText holds what [WithFormFields]
// states of a text document: past 4,096 fields on one page the rest print
// without their fields, with a warning, and the conversion goes on.
func TestConvert_FormFieldsPastThePageCapOfAText(t *testing.T) {
	if raceEnabled {
		t.Skip("runs in one goroutine, where the race detector has nothing to report")
	}
	t.Parallel()
	box := `<w:r><w:rPr><w:sz w:val="6"/></w:rPr><w:fldChar w:fldCharType="begin"><w:ffData><w:name w:val=""/><w:enabled/>` +
		`<w:checkBox><w:size w:val="6"/><w:default w:val="0"/></w:checkBox></w:ffData></w:fldChar></w:r>` +
		`<w:r><w:rPr><w:sz w:val="6"/></w:rPr><w:instrText xml:space="preserve"> FORMCHECKBOX </w:instrText></w:r>` +
		`<w:r><w:rPr><w:sz w:val="6"/></w:rPr><w:fldChar w:fldCharType="end"/></w:r>`
	src := wordDOCX(t, `<w:p><w:pPr><w:spacing w:after="0" w:line="80" w:lineRule="exact"/></w:pPr>`+strings.Repeat(box, 4097)+`</w:p>`)
	ctx := context.Background()
	var out bytes.Buffer
	rep, err := FromDOCX(bytes.NewReader(src), WithConvertFontDirs(convertFontDir(t)), WithFormFields(true)).WriteTo(ctx, &out)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if rep.Pages != 1 {
		t.Fatalf("pages = %d, want the controls on one page", rep.Pages)
	}
	warned := false
	for _, w := range rep.Warnings {
		warned = warned || w.Code == models.WarningLimitReached
	}
	if !warned {
		t.Errorf("warnings = %v, want a %s", rep.Warnings, models.WarningLimitReached)
	}
	r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	annots, err := r.ExtractAnnotations(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(annots) != 4096 {
		t.Errorf("widgets = %d, want 4096", len(annots))
	}
}

// commentedDOCX returns a DOCX whose body is body and whose comments part
// holds comments.
func commentedDOCX(t *testing.T, body, comments string) []byte {
	t.Helper()
	w := `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	return zipParts(t, map[string]string{
		"[Content_Types].xml": `<Types ` + ctNS + `>` + ctXML +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
			`<Override PartName="/word/comments.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.comments+xml"/></Types>`,
		"_rels/.rels": `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relDoc + `" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<Relationships ` + relsNS + `><Relationship Id="rC" ` +
			`Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments" Target="comments.xml"/></Relationships>`,
		"word/document.xml": `<w:document ` + w + `><w:body>` + body + `</w:body></w:document>`,
		"word/comments.xml": `<w:comments ` + w + `>` + comments + `</w:comments>`,
	})
}
