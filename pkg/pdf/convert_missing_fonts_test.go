package pdf

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// asciiFace builds a face of family covering U+0020 to U+007E.
func asciiFace(family string) []byte {
	glyphs := []fontbuild.Glyph{{Name: "space", Unicode: ' ', Advance: 500, Empty: true}}
	for r := rune('!'); r <= '~'; r++ {
		glyphs = append(glyphs, fontbuild.Glyph{Name: fmt.Sprintf("uni%04X", r), Unicode: r, Advance: 500})
	}
	return fontbuild.TrueType{
		PostScriptName: strings.ReplaceAll(family, " ", "") + "-Regular",
		Family:         family,
		Subfamily:      "Regular",
		NotdefAdvance:  500,
		Glyphs:         glyphs,
	}.Build()
}

// missingFontsDir returns a directory holding the test face, Convert
// Serif, and faces named Carlito and Liberation Sans.
func missingFontsDir(t *testing.T) string {
	t.Helper()
	dir := convertFontDir(t)
	for name, family := range map[string]string{"carlito.ttf": "Carlito", "liberation_sans.ttf": "Liberation Sans"} {
		if err := os.WriteFile(filepath.Join(dir, name), asciiFace(family), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// odfFonts returns the font declarations of a flat ODF document naming
// families, each declared under its own name.
func odfFonts(families ...string) string {
	var b strings.Builder
	b.WriteString(`<office:font-face-decls>`)
	for _, f := range families {
		fmt.Fprintf(&b, `<style:font-face style:name="%s" svg:font-family="'%s'"/>`, f, f)
	}
	b.WriteString(`</office:font-face-decls>`)
	return b.String()
}

// flatODFWithFonts is [flatODF] with font declarations and text styles.
func flatODFWithFonts(kind, fonts, styles, auto, master, body string) string {
	doc := flatODF(kind, auto, master, body)
	return strings.Replace(doc, `<office:automatic-styles>`, fonts+`<office:styles>`+styles+`</office:styles><office:automatic-styles>`, 1)
}

// odfTextStyle returns an ODF text style named name, set in family.
func odfTextStyle(name, family string) string {
	return `<style:style style:name="` + name + `" style:family="text"><style:text-properties style:font-name="` + family + `"/></style:style>`
}

func TestConvert_MissingFontsByFormat(t *testing.T) {
	t.Parallel()
	dir := missingFontsDir(t)
	run := func(font, text string) string {
		return `<w:r><w:rPr><w:rFonts w:ascii="` + font + `" w:hAnsi="` + font + `"/></w:rPr><w:t>` + text + `</w:t></w:r>`
	}
	docx := docxOfBody(t, `<w:p>`+run("Calibri", "Body text")+run("Gill Sans MT", " in Gill Sans")+run("Convert Serif", " installed")+`</w:p>`)
	odfStyles := odfTextStyle("T1", "Calibri") + odfTextStyle("T2", "Gill Sans MT") + odfTextStyle("T3", "Unused Face") + odfTextStyle("T4", "Convert Serif")
	odfDecls := odfFonts("Calibri", "Gill Sans MT", "Unused Face", "Convert Serif")
	spans := `<text:span text:style-name="T1">Body text</text:span><text:span text:style-name="T2"> in Gill Sans</text:span><text:span text:style-name="T4"> installed</text:span>`
	odt := flatODFWithFonts("text", odfDecls, odfStyles, pageLayout("pm1", "21cm", "29.7cm", ""),
		`<style:master-page style:name="Standard" style:page-layout-name="pm1"/>`, `<office:text><text:p>`+spans+`</text:p></office:text>`)
	ods := flatODFWithFonts("spreadsheet", odfDecls, odfStyles, pageLayout("pm1", "21cm", "29.7cm", ""),
		`<style:master-page style:name="Default" style:page-layout-name="pm1"/>`,
		`<office:spreadsheet><table:table table:name="S"><table:table-row><table:table-cell office:value-type="string"><text:p>`+spans+`</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet>`)
	odp := flatODFWithFonts("presentation", odfDecls, odfStyles, pageLayout("PM1", "28cm", "21cm", ""),
		`<style:master-page style:name="Default" style:page-layout-name="PM1"/>`,
		`<office:presentation><draw:page draw:name="S1" draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="20cm" svg:height="3cm"><draw:text-box><text:p>`+spans+`</text:p></draw:text-box></draw:frame></draw:page></office:presentation>`)
	html := `<p style="font-family: Calibri, sans-serif">Body text</p>` +
		`<p style="font-family: 'Gill Sans MT', 'Convert Serif'">listed after</p>` +
		`<p style="font-family: 'Gill Sans MT', Foo, serif">in Gill Sans</p>` +
		`<p style="font-family: -apple-system, BlinkMacSystemFont, system-ui">system</p>` +
		`<p style="font-family: 'Unused Face'"></p>`
	calibri := models.MissingFont{Family: "Calibri", Replacement: "Carlito", Compatible: true}
	gill := models.MissingFont{Family: "Gill Sans MT", Replacement: "Liberation Sans"}
	for _, tc := range []struct {
		name   string
		format testFormat
		src    string
		want   []models.MissingFont
	}{
		{"docx", formatDOCX, docx, []models.MissingFont{calibri, gill}},
		{"odt", formatODT, odt, []models.MissingFont{calibri, gill}},
		{"ods", formatODS, ods, []models.MissingFont{calibri, gill}},
		{"odp", formatODP, odp, []models.MissingFont{calibri, gill}},
		{"html", formatHTML, html, []models.MissingFont{calibri, gill}},
		// A workbook that names no font is set in Excel's default.
		{"xlsx", formatXLSX, string(testXLSX(t)), []models.MissingFont{calibri}},
		{"pptx", formatPPTX, string(testPPTX(t)), []models.MissingFont{}},
		{"markdown", formatMarkdown, "# Title\n\nBody text.\n", []models.MissingFont{}},
		{"csv", formatCSV, "a,b\n1,2\n", []models.MissingFont{}},
	} {
		rep, err := fromFormat(tc.format, strings.NewReader(tc.src), WithConvertFontDirs(dir)).WriteTo(context.Background(), io.Discard)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !slices.Equal(rep.MissingFonts, tc.want) || rep.MissingFonts == nil {
			t.Errorf("%s: MissingFonts = %+v, want %+v", tc.name, rep.MissingFonts, tc.want)
		}
	}
}

func TestConvert_MissingFontsJSONIsAList(t *testing.T) {
	t.Parallel()
	_, rep := convertText(t, convertFontDir(t), "Body text", WithFontFamilies("Convert Serif"))
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"missingFonts":[]`) {
		t.Errorf("report JSON %s, want an empty missingFonts list", b)
	}
	_, rep = convertText(t, convertFontDir(t), "Body text", WithFontFamilies("Gill Sans MT", "Convert Serif"))
	if want := []models.MissingFont{{Family: "Gill Sans MT", Replacement: "Convert Serif"}}; !slices.Equal(rep.MissingFonts, want) {
		t.Errorf("text: MissingFonts = %+v, want %+v", rep.MissingFonts, want)
	}
}

func TestConvert_MissingFontsLeavesLoadedFacesOut(t *testing.T) {
	t.Parallel()
	face := base64.StdEncoding.EncodeToString(asciiFace("Loaded Face"))
	html := `<style>@font-face { font-family: "Web Face"; src: url(data:font/ttf;base64,` + face + `); }</style>` +
		`<p style="font-family: 'Web Face'">Loaded</p><p style="font-family: 'Gone Face', 'Convert Serif'">Listed</p>`
	rep, err := FromHTML(strings.NewReader(html), WithConvertFontDirs(missingFontsDir(t))).WriteTo(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.MissingFonts) != 0 {
		t.Errorf("MissingFonts = %+v, want none: one family loads, the other list ends on an installed one", rep.MissingFonts)
	}
}

func TestConvert_MissingFontsOfAnSVGImage(t *testing.T) {
	t.Parallel()
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="50"><text x="10" y="30" font-family="Gill Sans MT">Label</text></svg>`
	rep, err := FromImage(strings.NewReader(svg), WithConvertFontDirs(missingFontsDir(t))).WriteTo(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.MissingFonts) != 1 || rep.MissingFonts[0].Family != "Gill Sans MT" || rep.MissingFonts[0].Compatible {
		t.Errorf("MissingFonts = %+v, want Gill Sans MT", rep.MissingFonts)
	}
}

// TestConvert_MissingFontsCap holds a document naming more families than
// the report keeps to the families whose names sort first.
func TestConvert_MissingFontsCap(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	const n = 1000
	for i := n - 1; i >= 0; i-- {
		fmt.Fprintf(&b, `<p style="font-family: 'Family %04d'">Text</p>`, i)
	}
	rep, err := FromHTML(&b, WithConvertFontDirs(missingFontsDir(t))).WriteTo(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.MissingFonts) != 256 {
		t.Fatalf("%d families reported, want the cap, 256", len(rep.MissingFonts))
	}
	for i, f := range rep.MissingFonts {
		if want := fmt.Sprintf("Family %04d", i); f.Family != want {
			t.Fatalf("MissingFonts[%d] = %q, want %q", i, f.Family, want)
		}
	}
}
