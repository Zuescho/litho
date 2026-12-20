package docx

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestFields_ButtonDisplayText prints the display text of MACROBUTTON and
// GOTOBUTTON fields, what follows the keyword and the macro or bookmark
// name, in the formatting of the instruction runs that hold it, a field
// nested in it showing its result, and no cached result.
func TestFields_ButtonDisplayText(t *testing.T) {
	t.Parallel()
	begin := `<w:r><w:fldChar w:fldCharType="begin"/></w:r>`
	sep := `<w:r><w:fldChar w:fldCharType="separate"/></w:r>`
	end := `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	instr := func(rpr, s string) string {
		return `<w:r>` + rpr + `<w:instrText xml:space="preserve">` + s + `</w:instrText></w:r>`
	}
	for _, tc := range []struct{ name, para, want string }{
		{"complex", begin + instr("", ` MACROBUTTON NoMacro [Click here and type] `) + end, "[Click here and type] "},
		{"goto", begin + instr("", ` GOTOBUTTON  l5 Line  5 `) + end, "Line  5 "},
		{"quoted name", begin + instr("", ` GOTOBUTTON "Mark" Go there`) + end, "Go there"},
		{"accept", begin + instr("", ` MACROBUTTON AcceptAllChangesShown [Accept all]`) + end, "[Accept all]"},
		{"split", begin + instr("", ` MACRO`) + instr("", `BUTTON No`) + instr("", `Macro `) + instr("", ` [x]`) + end, "[x]"},
		{"simple", `<w:fldSimple w:instr=" MACROBUTTON NoMacro [Name] "/>`, "[Name] "},
		{"simple cached", `<w:fldSimple w:instr=" GOTOBUTTON Mark Top "><w:r><w:t>old</w:t></w:r></w:fldSimple>`, "Top "},
		{"cached", begin + instr("", ` MACROBUTTON NoMacro Shown`) + sep + `<w:r><w:t>old</w:t></w:r>` + end, "Shown"},
		{"nested", begin + instr("", ` MACROBUTTON NoMacro `) + begin + instr("", ` REF total `) + sep + `<w:r><w:t>42</w:t></w:r>` + end +
			instr("", ` items`) + end, "42 items"},
		{"other field", begin + instr("", ` REF total `) + sep + `<w:r><w:t>42</w:t></w:r>` + end, "42"},
		{"no text", begin + instr("", ` MACROBUTTON NoMacro`) + end, ""},
	} {
		body := `<w:p><w:r><w:t>A</w:t></w:r>` + tc.para + `<w:r><w:t>B</w:t></w:r></w:p>`
		if got := textOf(role(build(t, body, nil).root, "P")[0]); got != "A"+tc.want+"B" {
			t.Errorf("%s: paragraph %q, want %q", tc.name, got, "A"+tc.want+"B")
		}
	}
	body := `<w:p>` + begin + instr("", ` MACROBUTTON NoMacro `) + instr(`<w:rPr><w:b/></w:rPr>`, `[Click`) +
		instr(`<w:rPr><w:i/></w:rPr>`, ` here]`) + end + `</w:p>`
	root := build(t, body, nil).root
	if st := runWith(t, root, "[Click").Style; st.FontWeight < 600 || st.FontStyle != css.FontNormal {
		t.Errorf("[Click weight %d style %d, want bold upright", st.FontWeight, st.FontStyle)
	}
	if st := runWith(t, root, "here]").Style; st.FontWeight >= 600 || st.FontStyle == css.FontNormal {
		t.Errorf("here] weight %d style %d, want italic", st.FontWeight, st.FontStyle)
	}
}

func TestFields_ReferenceLinks(t *testing.T) {
	t.Parallel()
	field := func(instr, result string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` + instr + ` </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + result + `</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	body := `<w:p><w:bookmarkStart w:id="1" w:name="Mark"/><w:r><w:t>target</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:p>` + field(`REF Mark \h`, "one") + field(`PAGEREF Mark \h`, "two") + field(`NOTEREF Mark \f \h`, "three") +
		field(`REF Mark`, "plain") + field(`Mark`, "bare") + `<w:fldSimple w:instr=" REF Mark \r \h "><w:r><w:t>simple</w:t></w:r></w:fldSimple></w:p>` +
		`<w:p><w:hyperlink w:anchor="Mark"><w:r><w:t xml:space="preserve">entry </w:t></w:r>` + field(`PAGEREF Mark \h`, "4") + `</w:hyperlink></w:p>`
	links := role(build(t, body, nil).root, "Link")
	var got []string
	for _, l := range links {
		if l.Href != "#Mark" {
			t.Errorf("link %q to %q", textOf(l), l.Href)
		}
		got = append(got, textOf(l))
	}
	want := []string{"one", "two", "three", "simple", "entry 4"}
	if len(got) != len(want) {
		t.Fatalf("links %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("link %d is %q, want %q", i, got[i], want[i])
		}
	}
}

// TestFields_HiddenResults prints nothing for an ASK or SET field, whatever
// result Word cached, and the cached result of a REF to the bookmark
// either assigns.
func TestFields_HiddenResults(t *testing.T) {
	t.Parallel()
	field := func(instr, result string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` + instr + ` </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + result + `</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	body := `<w:p><w:r><w:t>A</w:t></w:r>` + field(`ASK foo "What is foo?"`, "bar") + `<w:r><w:t>B</w:t></w:r>` +
		field(`SET baz "qux"`, "qux") + field(`REF foo`, "bar") + `<w:r><w:t>C</w:t></w:r></w:p>`
	if got := textOf(role(build(t, body, nil).root, "P")[0]); got != "ABbarC" {
		t.Errorf("paragraph %q, want ABbarC", got)
	}
}

// TestFieldFormat applies a field's numeric and case format switches
// together (ECMA-376 Part 1, 17.16.4.3).
func TestFieldFormat(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		instr string
		n     int
		want  string
	}{
		{`NUMPAGES \* roman \* Upper`, 3, "III"},
		{`PAGE \* Roman`, 4, "IV"},
		{`PAGE \* roman`, 4, "iv"},
		{`PAGE \* CardText`, 21, "twenty-one"},
		{`PAGE \* CardText \* Caps`, 21, "Twenty-One"},
		{`PAGE \* OrdText \* FirstCap`, 2, "Second"},
		{`PAGE \* Ordinal`, 3, "3rd"},
		{`PAGE \* ArabicDash`, 7, "- 7 -"},
		{`PAGE \* ALPHABETIC`, 28, "BB"},
		{`PAGE \* alphabetic \* Upper`, 2, "B"},
		{`PAGE \* MERGEFORMAT`, 5, "5"},
	} {
		words := strings.Fields(tc.instr)
		if got := fieldCase(fieldNumber(tc.n, "decimal", words), words); got != tc.want {
			t.Errorf("%s of %d = %q, want %q", tc.instr, tc.n, got, tc.want)
		}
	}
}

// TestFieldFormat_Fixture states the footer Word prints on the first page
// of litho/docx fields-page.
func TestFieldFormat_Fixture(t *testing.T) {
	t.Parallel()
	doc, err := Convert(context.Background(), bytes.NewReader(corpusPackage(t, "fields-page")), pinnedFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := artifactText(doc.Pages[0]), "Page 1 of 3 | section 1 | i | - 1 - | a | one | 1st | III"; !strings.Contains(got, want) {
		t.Errorf("footer %q, want %q", got, want)
	}
}
