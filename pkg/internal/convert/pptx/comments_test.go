package pptx

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/models"
)

// TestSlideComments_LegacyAndModern reads a slide's comments as their
// annotations write them: a p:cm at its p:pos in eighths of a point, its
// author from the comment authors, its dt, a p15:parentCm making it a
// reply; a modern p188:cm at its pos in EMUs from the top-left corner of
// the shape its ac:spMk names, with its replies and its resolved status.
// Without the option no comment is read.
func TestSlideComments_LegacyAndModern(t *testing.T) {
	t.Parallel()
	const p15 = `xmlns:p15="http://schemas.microsoft.com/office/powerpoint/2012/main"`
	d := testDeck{slides: []testSlide{{
		tree: phShape("Box", "", -1, 1270000, 2540000, 1270000, 635000, para("x")),
		rels: `<Relationship Id="rIdC" Type="` + relComments + `" Target="../comments/comment1.xml"/>` +
			`<Relationship Id="rIdM" Type="` + relModernComments + `" Target="../comments/modernComment1.xml"/>`,
	}}, parts: map[string]string{
		"ppt/commentAuthors.xml": `<p:cmAuthorLst ` + nsDecl + `><p:cmAuthor id="1" name="Jane" initials="J" lastIdx="1" clrIdx="0"/><p:cmAuthor id="2" name="John" initials="J" lastIdx="1" clrIdx="1"/></p:cmAuthorLst>`,
		"ppt/authors.xml":        `<p188:authorLst xmlns:p188="` + nsP188 + `"><p188:author id="{A}" name="Ada"/></p188:authorLst>`,
		"ppt/comments/comment1.xml": `<p:cmLst ` + nsDecl + ` ` + p15 + `><p:cm authorId="1" dt="2026-11-09T10:00:00.000" idx="1"><p:pos x="800" y="400"/><p:text>Title?</p:text></p:cm>` +
			`<p:cm authorId="2" dt="2026-11-09T11:00:00.000" idx="1"><p:pos x="0" y="0"/><p:text>Yes.</p:text><p:extLst><p:ext uri="{C676402C-5697-4E1C-873F-D02D1690AC5C}"><p15:threadingInfo><p15:parentCm authorId="1" idx="1"/></p15:threadingInfo></p:ext></p:extLst></p:cm></p:cmLst>`,
		"ppt/comments/modernComment1.xml": `<p188:cmLst xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:p188="` + nsP188 + `" xmlns:ac="` + nsAC + `">` +
			`<p188:cm id="{C}" authorId="{A}" created="2026-11-09T12:00:00.000Z" status="resolved"><ac:deMkLst xmlns:pc="x"><pc:docMk/><ac:spMk id="9"/></ac:deMkLst><p188:pos x="127000" y="254000"/>` +
			`<p188:replyLst><p188:reply id="{R}" authorId="{A}" created="2026-11-09T12:05:00.000Z"><p188:txBody><a:bodyPr/><a:p><a:r><a:t>Done.</a:t></a:r></a:p></p188:txBody></p188:reply></p188:replyLst>` +
			`<p188:txBody><a:bodyPr/><a:p><a:r><a:t>Shape</a:t></a:r></a:p><a:p><a:r><a:t>note</a:t></a:r></a:p></p188:txBody></p188:cm></p188:cmLst>`,
	}}
	files := deckFiles(d)
	files["ppt/_rels/presentation.xml.rels"] = strings.Replace(files["ppt/_rels/presentation.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdCA" Type="`+relCommentAuthors+`" Target="commentAuthors.xml"/><Relationship Id="rIdMA" Type="`+relModernAuthors+`" Target="authors.xml"/></Relationships>`, 1)
	data := zipFiles(t, files)
	doc, _, _, err := load(context.Background(), bytes.NewReader(data), testFonts(t), office.Options{Comments: models.CommentsAnnotations})
	if err != nil {
		t.Fatal(err)
	}
	cs := doc.Slides[0].Comments
	if len(cs) != 2 {
		t.Fatalf("%d comments, want the legacy thread and the modern one", len(cs))
	}
	legacy := cs[0]
	if legacy.At.X != 100 || legacy.At.Y != 50 || legacy.Comment.Author != "Jane" || legacy.Comment.Text != "Title?" ||
		!legacy.Comment.Date.Equal(time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("legacy comment at %+v: %+v", legacy.At, legacy.Comment)
	}
	if r := legacy.Comment.Replies; len(r) != 1 || r[0].Author != "John" || r[0].Text != "Yes." {
		t.Errorf("legacy replies %+v", r)
	}
	modern := cs[1]
	// The shape "Box" has id 9 at (100, 200) points; pos adds 10 and 20.
	if modern.At.X != 110 || modern.At.Y != 220 || modern.Comment.Author != "Ada" || modern.Comment.Text != "Shape\nnote" || !modern.Comment.Resolved || !modern.Comment.Zoned {
		t.Errorf("modern comment at %+v: %+v", modern.At, modern.Comment)
	}
	if r := modern.Comment.Replies; len(r) != 1 || r[0].Text != "Done." {
		t.Errorf("modern replies %+v", r)
	}
	plain := loadFiles(t, files)
	if len(plain.Slides[0].Comments) != 0 {
		t.Error("comments read without the option")
	}
}
