package pdf

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvertWarnings_Families converts, through the public API, one source
// for each family of codes and checks that the conversion reports the code
// with a message naming the construct.
func TestConvertWarnings_Families(t *testing.T) {
	t.Parallel()

	dir := convertFontDir(t)
	fonts := WithConvertFontDirs(dir)
	html := func(src string, opts ...HTMLOption) func() *Conversion {
		return func() *Conversion {
			base := []HTMLOption{fonts, WithResources(fstest.MapFS{"bad.png": {Data: []byte("\x89PNG\r\n\x1a\nbroken")}})}
			return FromHTML(strings.NewReader(src), append(base, opts...)...)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "gone", http.StatusGone)
	}))
	t.Cleanup(server.Close)

	svm := base64.StdEncoding.EncodeToString([]byte("VCLMTF0000000000000000"))
	frame := func(image string) string {
		return `<text:p><draw:frame text:anchor-type="as-char" svg:width="1cm" svg:height="1cm">` + image + `</draw:frame></text:p>`
	}
	odt := func(body string) func() *Conversion {
		return func() *Conversion { return FromODT(strings.NewReader(wordODT("", body)), fonts) }
	}

	for _, tc := range []struct {
		family string
		conv   func() *Conversion
		code   models.ConvertWarningCode
		about  string
	}{
		{"text and fonts", func() *Conversion { return FromText(strings.NewReader("café"), fonts) }, models.WarningMissingGlyph, "U+00E9"},
		{"text and fonts", html(`<style>@font-face { font-family: Gone; src: url(gone.woff) } p { font-family: Gone }</style><p>x`), models.WarningFontNotLoaded, "Gone"},
		{"style sheets", html(`<style>p { frobnicate: 1 }</style><p>x`), models.WarningCSSUnsupported, "frobnicate"},
		{"style sheets", html(`<style>p { width: red }</style><p>x`), models.WarningCSSInvalid, "width"},
		{"resources", func() *Conversion { return FromHTML(strings.NewReader(`<img src="a.png" alt=a>`), fonts) }, models.WarningResourceRefused, "a.png"},
		{"resources", html(`<img src="https://example.com/a.png" alt=a>`), models.WarningResourceNoNetwork, "example.com"},
		{"resources", html(`<img src="`+server.URL+`/a.png" alt=a>`, WithHTTPClient(server.Client())), models.WarningResourceHTTPStatus, "410"},
		{"resources", html(`<img src="gone.png" alt=a>`), models.WarningResourceFailed, "gone.png"},
		{"pictures", html(`<img src="bad.png" alt=a>`), models.WarningPictureUnreadable, "bad.png"},
		{"pictures", odt(frame(`<draw:image><office:binary-data>` + svm + `</office:binary-data></draw:image>`)), models.WarningPictureFormatUnsupported, "SVM"},
		{"pictures", odt(frame(`<draw:image xlink:href="Pictures/gone.png" xmlns:xlink="http://www.w3.org/1999/xlink"/>`)), models.WarningPictureMissing, "Pictures/gone.png"},
		{"pictures", odt(frame(`<draw:image><office:binary-data>!!!</office:binary-data></draw:image>`)), models.WarningPictureUnreadable, "base64"},
		{"charts", func() *Conversion { return FromODS(strings.NewReader(chartODS), fonts) }, models.WarningChartNoCache, "no values"},
		{"packages", func() *Conversion { return FromXLSX(bytes.NewReader(brokenSheetXLSX(t)), fonts) }, models.WarningPartMalformed, "does not parse"},
		{"forms", odt(`<text:p><draw:control text:anchor-type="as-char" svg:width="1cm" svg:height="1cm" draw:control="nowhere"/></text:p>`), models.WarningFormWidgetOmitted, "form control"},
		{"links", html(`<p><a href="#nowhere">x</a>`), models.WarningLinkUnresolved, "nowhere"},
		{"value formats", func() *Conversion { return FromXLSX(bytes.NewReader(brokenSheetXLSX(t)), fonts) }, models.WarningValueFormatUnsupported, "[Bogus]"},
		{"page setup", html(`<style>@page { size: 20000in }</style><p>x`), models.WarningPageSetupUnsupported, "@page size"},
		{"other content", html(`<p>a<audio controls>i</audio>`), models.WarningContentUnsupported, "<audio>"},
		{"limits", func() *Conversion { return FromText(strings.NewReader(strings.Repeat("a", 1<<16+1)), fonts) }, models.WarningLimitReached, ""},
	} {
		var out bytes.Buffer
		rep, err := tc.conv().WriteTo(context.Background(), &out)
		if err != nil {
			t.Errorf("%s, %s: %v", tc.family, tc.code, err)
			continue
		}
		found := false
		for _, w := range rep.Warnings {
			found = found || w.Code == tc.code && strings.Contains(w.Message, tc.about)
			if w.Effect != models.EffectOmitted && w.Effect != models.EffectApproximated {
				t.Errorf("%s: the %s warning %q has the effect %q", tc.family, w.Code, w.Message, w.Effect)
			}
		}
		if !found {
			t.Errorf("%s: no %s warning about %q in %+v", tc.family, tc.code, tc.about, rep.Warnings)
		}
	}
}

// TestConvertWarnings_EffectTellsLossFromApproximation converts two HTML
// documents whose warnings share a code: one whose picture does not load,
// which loses content, and one whose stylesheet does not load, which
// prints all its content without the styles. The effect alone tells them
// apart.
func TestConvertWarnings_EffectTellsLossFromApproximation(t *testing.T) {
	t.Parallel()

	fonts := WithConvertFontDirs(convertFontDir(t))
	effect := func(src string) models.ConvertWarningEffect {
		t.Helper()
		var out bytes.Buffer
		rep, err := FromHTML(strings.NewReader(src), fonts, WithResources(fstest.MapFS{})).WriteTo(context.Background(), &out)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Warnings) != 1 || rep.Warnings[0].Code != models.WarningResourceFailed {
			t.Fatalf("want one %s warning, got %+v", models.WarningResourceFailed, rep.Warnings)
		}
		return rep.Warnings[0].Effect
	}
	if got := effect(`<p>a<img src="gone.png" alt="">`); got != models.EffectOmitted {
		t.Errorf("a picture left out: effect %q, want %q", got, models.EffectOmitted)
	}
	if got := effect(`<link rel="stylesheet" href="gone.css"><p>a`); got != models.EffectApproximated {
		t.Errorf("a stylesheet left out: effect %q, want %q", got, models.EffectApproximated)
	}
}

// chartODS is a flat ODS whose chart has a series over a sheet the
// document does not hold, so neither the chart nor the cells give its
// values.
var chartODS = flatODF("spreadsheet", "", "", `<office:spreadsheet><table:table table:name="S"><table:shapes>`+
	`<draw:frame svg:x="0cm" svg:y="0cm" svg:width="8cm" svg:height="5cm"><draw:object>`+
	`<office:document office:mimetype="application/vnd.oasis.opendocument.chart" xmlns:chart="urn:oasis:names:tc:opendocument:xmlns:chart:1.0">`+
	`<office:body><office:chart><chart:chart chart:class="chart:bar"><chart:plot-area>`+
	`<chart:series chart:values-cell-range-address="Nowhere.A1:Nowhere.A2"/></chart:plot-area></chart:chart></office:chart></office:body></office:document>`+
	`</draw:object></draw:frame></table:shapes><table:table-row><table:table-cell office:value-type="float" office:value="1"><text:p>1</text:p></table:table-cell></table:table-row>`+
	`</table:table></office:spreadsheet>`)

// brokenSheetXLSX returns a workbook of two sheets: the first holds a cell
// of a number format no reader knows, the second's part does not parse.
func brokenSheetXLSX(t *testing.T) []byte {
	t.Helper()
	const ns = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	return zipParts(t, map[string]string{
		"[Content_Types].xml": `<Types ` + ctNS + `>` + ctXML +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/></Types>`,
		"_rels/.rels":     `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relDoc + `" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml": `<workbook ` + ns + `><sheets><sheet name="Good" sheetId="1" r:id="rId1"/><sheet name="Broken" sheetId="2" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships ` + relsNS + `>` +
			`<Relationship Id="rId1" Type="` + relR + `worksheet" Target="worksheets/sheet1.xml"/>` +
			`<Relationship Id="rId2" Type="` + relR + `worksheet" Target="worksheets/sheet2.xml"/>` +
			`<Relationship Id="rId3" Type="` + relR + `styles" Target="styles.xml"/></Relationships>`,
		"xl/styles.xml": `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<numFmts count="1"><numFmt numFmtId="164" formatCode="[Bogus]0"/></numFmts>` +
			`<cellXfs count="2"><xf numFmtId="0"/><xf numFmtId="164" applyNumberFormat="1"/></cellXfs></styleSheet>`,
		"xl/worksheets/sheet1.xml": `<worksheet ` + ns + `><sheetData><row r="1"><c r="A1" s="1"><v>1</v></c></row></sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml": `<worksheet ` + ns + `><sheetData><row`,
	})
}

// TestConvertWarnings_QuoteCutNames converts sources that name a
// resource, a picture and an element with names of a hundred kilobytes:
// each warning quotes the name cut, so the report does not grow with the
// names.
func TestConvertWarnings_QuoteCutNames(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	long := strings.Repeat("n", 100<<10)
	for name, conv := range map[string]func() *Conversion{
		"html image": func() *Conversion {
			return FromHTML(strings.NewReader(`<img src="`+long+`.png" alt=a>`), fonts, WithResources(fstest.MapFS{}))
		},
		"odt picture": func() *Conversion {
			return FromODT(strings.NewReader(wordODT("", `<text:p><draw:frame text:anchor-type="as-char" svg:width="1cm" svg:height="1cm"><draw:image xlink:href="Pictures/`+long+`.png" xmlns:xlink="http://www.w3.org/1999/xlink"/></draw:frame></text:p>`)), fonts)
		},
		"odt element": func() *Conversion {
			return FromODT(strings.NewReader(wordODT("", `<text:p>a</text:p><text:`+long+`/><text:p>b</text:p>`)), fonts)
		},
	} {
		rep, err := conv().WriteTo(context.Background(), &bytes.Buffer{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(rep.Warnings) == 0 {
			t.Errorf("%s: no warning", name)
		}
		for _, w := range rep.Warnings {
			if len(w.Message) > 1<<10 {
				t.Errorf("%s: a %s warning of %d bytes", name, w.Code, len(w.Message))
			}
		}
	}
}

// TestConvertWarnings_ReportCapped converts a source of more distinct
// constructs than the report holds warnings: the report lists the first
// 1,024 and one more counting the rest, so it does not grow with the
// source.
func TestConvertWarnings_ReportCapped(t *testing.T) {
	t.Parallel()
	var body strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&body, `<text:p>p</text:p><text:x%d/>`, i)
	}
	rep, err := FromODT(strings.NewReader(wordODT("", body.String())), WithConvertFontDirs(convertFontDir(t))).WriteTo(context.Background(), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(rep.Warnings); n != 1025 {
		t.Fatalf("%d warnings, want 1,024 and one counting the rest", n)
	}
	if last := rep.Warnings[1024]; last.Code != models.WarningLimitReached || !strings.Contains(last.Message, "976 warnings more") {
		t.Errorf("last warning %+v", last)
	}
}

// TestConvertWarnings_FontFamiliesPastTheCap reports a font-family list
// cut to its first 64 families once a conversion, wherever the lists
// stand, and reports nothing for lists of 64.
func TestConvertWarnings_FontFamiliesPastTheCap(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	list := func(n int) string {
		names := make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf("f%d", i)
		}
		return strings.Join(names, ", ")
	}
	for n, want := range map[int]int{64: 0, 65: 1} {
		l := list(n)
		src := `<style>p { font-family: ` + l + ` } h1 { font: 12px ` + l + ` }</style><h1>a</h1><p>b</p><p style="font-family: ` + l + `">c</p>`
		rep, err := FromHTML(strings.NewReader(src), fonts).WriteTo(context.Background(), &bytes.Buffer{})
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, w := range rep.Warnings {
			if w.Code == models.WarningLimitReached && strings.Contains(w.Message, "font-family") {
				got++
				if w.Effect != models.EffectApproximated {
					t.Errorf("%d families: effect %v, want approximated", n, w.Effect)
				}
			}
		}
		if got != want {
			t.Errorf("%d families: %d font-family warnings, want %d: %+v", n, got, want, rep.Warnings)
		}
	}
}

// TestConvertWarnings_QuoteAURLShort converts a page whose failing pictures
// are data: URLs of 200 KB, as an img, a CSS background and a link target,
// and checks that no warning carries the document's bytes: each quotes the
// URL's first bytes and its length.
func TestConvertWarnings_QuoteAURLShort(t *testing.T) {
	t.Parallel()
	u := "data:image/png;base64," + strings.Repeat("A", 200_000)
	src := `<img alt=x src="` + u + `"><div style="width:9px;height:9px;background:url(` + u + `)"></div><a href="#` + strings.Repeat("b", 10_000) + `">l</a>`
	rep, err := FromHTML(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t))).WriteTo(context.Background(), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Warnings) < 2 {
		t.Fatalf("warnings %+v, want the img and the background", rep.Warnings)
	}
	for _, w := range rep.Warnings {
		if len(w.Message) > 400 {
			t.Errorf("a warning of %d bytes: %.120s...", len(w.Message), w.Message)
		}
		if strings.Contains(w.Message, "data:") && !strings.Contains(w.Message, fmt.Sprintf("(%d bytes)", len(u))) {
			t.Errorf("a warning without the URL's length: %s", w.Message)
		}
	}
}
