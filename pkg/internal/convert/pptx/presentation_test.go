package pptx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// title returns a title placeholder of text s.
func title(s string) string { return phShape("Title 1", "title", -1, 0, 0, 0, 0, para(s)) }

// textBox returns a text box named name at x, y, w, h EMU with the text
// body body.
func textBox(name string, x, y, w, h int, body string) string {
	return `<p:sp><p:nvSpPr><p:cNvPr id="5" name="` + name + `"/><p:cNvSpPr txBox="1"/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm>` +
		`<a:off x="` + itoa(x) + `" y="` + itoa(y) + `"/><a:ext cx="` + itoa(w) + `" cy="` + itoa(h) + `"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr>` +
		`<p:txBody>` + body + `</p:txBody></p:sp>`
}

// itoa formats n.
func itoa(n int) string { return strconv.Itoa(n) }

func TestPresentation_Slides(t *testing.T) {
	t.Parallel()
	d := testDeck{
		sldSz: `<p:sldSz cx="12192000" cy="6858000"/>`,
		slides: []testSlide{
			{tree: title("First")},
			{tree: title("Second"), attrs: `show="0"`, cSldAttrs: `name="Named"`},
			{tree: textBox("TB", 0, 0, 914400, 914400, para("no title")), notes: phShape("Notes", "body", 3, 0, 0, 0, 0, para("NOTE-ONE", "NOTE-TWO"))},
		},
	}
	files := deckFiles(d)
	// Reorder the slide list: the show order is sldIdLst's, not the parts'.
	files["ppt/presentation.xml"] = strings.Replace(files["ppt/presentation.xml"],
		`<p:sldId id="256" r:id="rIdS1"/><p:sldId id="257" r:id="rIdS2"/>`, `<p:sldId id="257" r:id="rIdS2"/><p:sldId id="256" r:id="rIdS1"/>`, 1)
	doc, _, _, err := load(context.Background(), bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Width != 960 || doc.Height != 540 || doc.NotesWidth != 540 || doc.NotesHeight != 720 {
		t.Errorf("sizes %v x %v, notes %v x %v", doc.Width, doc.Height, doc.NotesWidth, doc.NotesHeight)
	}
	if doc.Meta.Title != "Test deck" || doc.Meta.Author != "litho" {
		t.Errorf("meta %+v", doc.Meta)
	}
	var titles, names []string
	var hidden []bool
	for _, s := range doc.Slides {
		titles, names, hidden = append(titles, s.Title), append(names, s.Name), append(hidden, s.Hidden)
	}
	if want := []string{"Second", "First", ""}; !slices.Equal(titles, want) {
		t.Errorf("titles %q, want %q", titles, want)
	}
	for i, s := range doc.Slides {
		var headings []bool
		for _, sh := range s.Shapes {
			if sh.Text != nil {
				headings = append(headings, sh.Text.Heading)
			}
		}
		if want := i < 2; len(headings) != 1 || headings[0] != want {
			t.Errorf("slide %d: text headings %v, want [%v]", i+1, headings, want)
		}
	}
	if want := []string{"Second", "First", "Slide 3"}; !slices.Equal(names, want) {
		t.Errorf("names %q, want %q", names, want)
	}
	if want := []bool{true, false, false}; !slices.Equal(hidden, want) {
		t.Errorf("hidden %v, want %v", hidden, want)
	}
	notes := doc.Slides[2].Notes
	if len(notes) != 2 || notes[0].Runs[0].Text != "NOTE-ONE" || notes[1].Runs[0].Style.Size != 12 {
		t.Errorf("notes %+v", notes)
	}
	if doc.Slides[0].Notes != nil {
		t.Errorf("a slide without notes has %+v", doc.Slides[0].Notes)
	}
}

func TestPresentation_Errors(t *testing.T) {
	t.Parallel()
	good := deckFiles(testDeck{slides: []testSlide{{tree: title("x")}}})
	for _, tc := range []struct {
		name   string
		mutate func(map[string]string)
		want   error
	}{
		{"not a zip", nil, office.ErrMalformed},
		{"main part is a workbook", func(f map[string]string) {
			f["ppt/presentation.xml"] = `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"/>`
		}, office.ErrMalformed},
		{"no main part", func(f map[string]string) { delete(f, "ppt/presentation.xml") }, office.ErrMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := []byte("not a zip")
			if tc.mutate != nil {
				files := map[string]string{}
				maps.Copy(files, good)
				tc.mutate(files)
				data = zipFiles(t, files)
			}
			_, _, _, err := load(context.Background(), bytes.NewReader(data), testFonts(t), office.Options{})
			if !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
		})
	}
}

func TestPresentation_BrokenSlideIsSkipped(t *testing.T) {
	t.Parallel()
	files := deckFiles(testDeck{slides: []testSlide{{tree: title("a")}, {tree: title("b")}}})
	files["ppt/slides/slide1.xml"] = `<p:sld ` + nsDecl + `><p:cSld>`
	doc, _, warnings, err := load(context.Background(), bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Slides) != 1 || doc.Slides[0].Title != "b" {
		t.Fatalf("slides %+v", doc.Slides)
	}
	if !hasWarning(warnings, warn.PartMalformed) {
		t.Errorf("warnings %+v", warnings)
	}
}

func TestPresentation_Warnings(t *testing.T) {
	t.Parallel()
	_, warnings := readDeck(t, testDeck{slides: []testSlide{{
		tree:  title("x"),
		after: `<p:transition spd="slow"/><p:timing/>`,
	}}})
	for _, want := range []string{"slide transitions do not print", "slide animations do not print"} {
		found := false
		for _, w := range warnings {
			found = found || strings.HasPrefix(w.Message, want)
		}
		if !found {
			t.Errorf("no warning %q in %+v", want, warnings)
		}
	}
}

// hasWarning reports a warning of code.
func hasWarning(ws []typeset.Warning, code warn.Code) bool {
	for _, w := range ws {
		if w.Code == code {
			return true
		}
	}
	return false
}

// shapeNames returns the names of shapes.
func shapeNames(shapes []*slides.Shape) []string {
	var out []string
	for _, s := range shapes {
		out = append(out, s.Name)
	}
	return out
}

func TestPresentation_NotesLayout(t *testing.T) {
	files := deckFiles(testDeck{slides: []testSlide{
		{},
		{notes: phShape("Notes", "body", 3, 0, 0, 0, 0, para("N")) + `<p:sp><p:nvSpPr><p:cNvPr id="9" name="Num"/><p:cNvSpPr/><p:nvPr><p:ph type="sldNum" idx="5"/></p:nvPr></p:nvSpPr><p:spPr/>` +
			`<p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:fld id="{2}" type="slidenum"><a:t>2</a:t></a:fld></a:p></p:txBody></p:sp>`},
	}})
	files["ppt/notesMasters/notesMaster1.xml"] = `<p:notesMaster ` + nsDecl + `><p:cSld><p:spTree>` + spGroup +
		phShape("Image", "sldImg", 2, 1143000, 685800, 4572000, 3429000, ``) +
		phShape("Body", "body", 3, 685800, 4343400, 5486400, 4114800, `<a:bodyPr/><a:lstStyle/><a:p><a:endParaRPr/></a:p>`) +
		phShape("Footer", "ftr", 4, 0, 8685213, 2971800, 457200, `<a:bodyPr/><a:lstStyle/><a:p><a:r><a:t>FOOT</a:t></a:r></a:p>`) +
		phShape("Number", "sldNum", 5, 3884613, 8685213, 2971800, 457200, `<a:bodyPr/><a:lstStyle/><a:p><a:fld id="{1}" type="slidenum"><a:t>‹#›</a:t></a:fld></a:p>`) +
		sp("Rule", `<a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>`, "") +
		`</p:spTree></p:cSld><p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/></p:notesMaster>`
	doc := loadFiles(t, files)
	if doc.NotesSlideBox != (typeset.Rect{X: 90, Y: 54, Width: 360, Height: 270}) || doc.NotesTextBox != (typeset.Rect{X: 54, Y: 342, Width: 432, Height: 324}) {
		t.Errorf("slide box %+v, text box %+v", doc.NotesSlideBox, doc.NotesTextBox)
	}
	if doc.Slides[0].HasNotes || !doc.Slides[1].HasNotes {
		t.Errorf("has notes %v %v, want the second slide alone", doc.Slides[0].HasNotes, doc.Slides[1].HasNotes)
	}
	var names []string
	for _, s := range doc.NotesShapes {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"Rule", "Num"}) {
		t.Fatalf("notes shapes %q, want the master's decoration and the slide number the notes slide holds", names)
	}
	num := doc.NotesShapes[1]
	if num.Box.Y < 683 || num.Box.Y > 684 || num.Text == nil || num.Text.Paragraphs[0].Runs[0].Field != slides.FieldSlideNumber {
		t.Errorf("slide number %+v %+v", num.Box, num.Text)
	}
}

// TestPresentation_Bookmarks checks that a slide's bookmark is PowerPoint's
// "Slide n: title", n counting hidden slides from firstSlideNum, and that
// the section list names each listed slide's section, marking its first.
func TestPresentation_Bookmarks(t *testing.T) {
	t.Parallel()
	d := testDeck{
		slides: []testSlide{
			{tree: title("Hello")},
			{tree: title("Hidden"), attrs: `show="0"`},
			{tree: textBox("TB", 0, 0, 914400, 914400, para("no title"))},
			{tree: title("Hello")},
		},
		presExtra: `<p:extLst><p:ext uri="{521415D9-36F7-43E2-AB2F-B90AF26B5E84}"><p14:sectionLst xmlns:p14="http://schemas.microsoft.com/office/powerpoint/2010/main">` +
			`<p14:section name="One" id="{1}"><p14:sldIdLst><p14:sldId id="256"/><p14:sldId id="257"/></p14:sldIdLst></p14:section>` +
			`<p14:section name="Empty" id="{2}"><p14:sldIdLst/></p14:section>` +
			`<p14:section name="Two" id="{3}"><p14:sldIdLst><p14:sldId id="258"/><p14:sldId id="259"/></p14:sldIdLst></p14:section>` +
			`</p14:sectionLst></p:ext></p:extLst>`,
	}
	files := deckFiles(d)
	files["ppt/presentation.xml"] = strings.Replace(files["ppt/presentation.xml"], `<p:presentation `, `<p:presentation firstSlideNum="10" `, 1)
	doc := loadFiles(t, files)
	var got []string
	for _, s := range doc.Slides {
		got = append(got, fmt.Sprintf("%s|%s|%v", s.Bookmark, s.Section, s.SectionStart))
	}
	want := []string{"Slide 10: Hello|One|true", "Slide 11: Hidden|One|false", "Slide 12|Two|true", "Slide 13: Hello|Two|false"}
	if !slices.Equal(got, want) {
		t.Errorf("bookmarks %q, want %q", got, want)
	}
	if doc.FirstNumber != 10 {
		t.Errorf("first number %d, want 10", doc.FirstNumber)
	}
}

// TestPresentation_LanguageOfTheDefaultTextStyle locks the language of a
// presentation whose core properties name none: the lang of its default
// text style's default run properties, of its default paragraph
// properties, else of its first level (ECMA-376 Part 1, 19.2.1.8), as
// the language its runs take when they state none; "" when neither does.
//
// # Corpus evidence
//
//   - libreoffice/pptx, litho/pptx, openxmlsdk/pptx, poi/pptx: 553
//     presentations state a language in their default text style or
//     their runs and none in their core properties; their conversions
//     left all their text in no language (ISO 14289-1, 7.2), which a
//     PDF/UA remediation then declared English, the Polish of
//     chart2/CustomDataLabel_tdf115107.pptx included.
func TestPresentation_LanguageOfTheDefaultTextStyle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, extra, want string }{
		{"default paragraph", `<p:defaultTextStyle><a:defPPr><a:defRPr lang="pl-PL"/></a:defPPr><a:lvl1pPr><a:defRPr lang="en-US"/></a:lvl1pPr></p:defaultTextStyle>`, "pl-PL"},
		{"first level", `<p:defaultTextStyle><a:defPPr/><a:lvl1pPr><a:defRPr lang="de-DE"/></a:lvl1pPr></p:defaultTextStyle>`, "de-DE"},
		{"none", `<p:defaultTextStyle><a:defPPr><a:defRPr lang="x-none"/></a:defPPr></p:defaultTextStyle>`, ""},
	} {
		doc, _ := readDeck(t, testDeck{presExtra: tc.extra, slides: []testSlide{{tree: title("T")}}})
		if doc.Meta.Lang != tc.want {
			t.Errorf("%s: language %q, want %q", tc.name, doc.Meta.Lang, tc.want)
		}
	}
}
