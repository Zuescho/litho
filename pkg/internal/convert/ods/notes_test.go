package ods

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// TestNotes_PrintedAsThePageStyleAsks reads a cell's office:annotation as
// its note, its paragraphs a line each and whether Calc shows it, and the
// page style's style:print with annotations as notes printed at the end
// (ODF 1.3, Part 3, 14.1 and 20.325).
func TestNotes_PrintedAsThePageStyleAsks(t *testing.T) {
	t.Parallel()
	for _, print := range []string{"", "annotations grid"} {
		props := ``
		if print != "" {
			props = ` style:print="` + print + `"`
		}
		doc, w := read(t, flat{
			auto:   `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm"` + props + `/></style:page-layout>`,
			master: `<style:master-page style:name="Default" style:page-layout-name="pm1"/>`,
			body: table("S", `<table:table-row><table:table-cell office:value-type="string"><office:annotation office:display="true"><dc:creator>Ada</dc:creator>`+
				`<text:p>One<text:s text:c="2"/>two</text:p><text:p>Three</text:p></office:annotation><text:p>x</text:p></table:table-cell></table:table-row>`),
		}.bytes())
		if len(w) > 0 {
			t.Errorf("%q: warnings %v", print, w)
		}
		sh := doc.Sheets[0]
		if len(sh.Notes) != 1 || sh.Notes[0].Text != "One  two\nThree" || !sh.Notes[0].Shown || sh.Notes[0].Row != 0 || sh.Notes[0].Column != 0 {
			t.Errorf("%q: notes %+v", print, sh.Notes)
		}
		if want := print != ""; (sh.Page.Notes == sheet.NotesAtEnd) != want {
			t.Errorf("%q: notes print %v", print, sh.Page.Notes)
		}
	}
}

// TestNotes_CommentsOfTheirAnnotations reads, when the conversion writes
// them, each note as the comment of its annotation: dc:creator its
// author, dc:date its date, zoned when it states an offset, its
// paragraphs its text; a note without text writes none. Without the
// option no note carries one.
func TestNotes_CommentsOfTheirAnnotations(t *testing.T) {
	t.Parallel()
	data := flat{body: table("S", `<table:table-row><table:table-cell><office:annotation><dc:creator>Ada</dc:creator><dc:date>2026-11-09T10:00:00+02:00</dc:date>`+
		`<text:p>One</text:p><text:p>Two</text:p></office:annotation><text:p>x</text:p></table:table-cell>`+
		`<table:table-cell><office:annotation><text:p/></office:annotation></table:table-cell></table:table-row>`)}.bytes()
	doc, _, err := Read(context.Background(), data, nil, office.Options{Comments: models.CommentsAnnotations})
	if err != nil {
		t.Fatal(err)
	}
	notes := doc.Sheets[0].Notes
	if len(notes) != 2 || notes[1].Comment != nil {
		t.Fatalf("notes %+v, want two, the empty one without a comment", notes)
	}
	c := notes[0].Comment
	if c == nil || c.Author != "Ada" || c.Text != "One\nTwo" || !c.Zoned || !c.Date.Equal(time.Date(2026, 11, 9, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("comment %+v", c)
	}
	doc, _ = read(t, data)
	if doc.Sheets[0].Notes[0].Comment != nil {
		t.Error("a note carries a comment the conversion does not write")
	}
}

// TestNotes_CommentsCapped reaches typeset.MaxComments: past it a note
// keeps printing as its sheet asks and writes no annotation, with a
// warning.
func TestNotes_CommentsCapped(t *testing.T) {
	t.Parallel()
	var sb strings.Builder
	cell := `<table:table-cell><office:annotation><text:p>n</text:p></office:annotation></table:table-cell>`
	for range typeset.MaxComments / 100 {
		sb.WriteString(`<table:table-row>` + strings.Repeat(cell, 100) + `</table:table-row>`)
	}
	data := flat{body: table("A", sb.String()) + table("B", `<table:table-row>`+cell+`</table:table-row>`)}.bytes()
	doc, w, err := Read(context.Background(), data, nil, office.Options{Comments: models.CommentsAnnotations})
	if err != nil {
		t.Fatal(err)
	}
	if n := doc.Sheets[1].Notes; len(n) != 1 || n[0].Comment != nil || doc.Sheets[0].Notes[typeset.MaxComments-1].Comment == nil {
		t.Errorf("the note past the cap: %+v", n)
	}
	if !hasWarning(w, warn.LimitReached) {
		t.Errorf("no warning past the cap: %v", w)
	}
}
