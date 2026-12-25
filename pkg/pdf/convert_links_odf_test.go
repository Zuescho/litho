package pdf

import (
	"bytes"
	"context"
	"slices"
	"testing"
)

// TestConvert_ODFRelativeLinks checks that the relative links of an
// OpenDocument package lead to the files beside it, that a flat document
// states the same ones without leaving a package first, and that no other
// link changes.
func TestConvert_ODFRelativeLinks(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	const (
		spaces = ` xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:script="urn:oasis:names:tc:opendocument:xmlns:script:1.0"`
		event  = `><office:event-listeners><presentation:event-listener script:event-name="dom:click" presentation:action="show" xlink:href="`
	)
	// up leaves the package, nothing in a flat document.
	texts := func(up string) string {
		var out string
		for _, href := range []string{up + "other.docx", up + "../up.docx", "beside.docx", "https://example.com/../x", "mailto:a@example.com"} {
			out += `<text:a xlink:type="simple" xlink:href="` + href + `">link</text:a> `
		}
		return out
	}
	links := []string{"other.docx", "../up.docx", "beside.docx", "https://example.com/../x", "mailto:a@example.com"}
	box := func(x string) string {
		return ` svg:x="` + x + `" svg:y="8cm" svg:width="4cm" svg:height="1cm"`
	}
	for _, tc := range []struct {
		format     testFormat
		kind       string
		auto, main string
		body       func(up string) string
		want       []string
	}{
		{
			formatODT, "text", pageLayout("pm1", "21cm", "29.7cm", ""), `<style:master-page style:name="Standard" style:page-layout-name="pm1"/>`,
			func(up string) string {
				return `<office:text` + spaces + `><text:p>` + texts(up) + `</text:p><text:p><draw:a xlink:type="simple" xlink:href="` + up +
					`shape.docx"><draw:frame text:anchor-type="as-char" svg:width="4cm" svg:height="1cm"><draw:text-box><text:p>box</text:p></draw:text-box></draw:frame></draw:a></text:p></office:text>`
			},
			append([]string{"shape.docx"}, links...),
		},
		{
			formatODS, "spreadsheet", pageLayout("pm1", "21cm", "29.7cm", "") + `<style:style style:name="ta1" style:family="table" style:master-page-name="M1"/>`,
			`<style:master-page style:name="M1" style:page-layout-name="pm1"/>`,
			func(up string) string {
				row := func(cell string) string {
					return `<table:table-row><table:table-cell office:value-type="string"` + cell + `</table:table-cell></table:table-row>`
				}
				return `<office:spreadsheet` + spaces + `><table:table table:name="S" table:style-name="ta1">` +
					row(`><text:p><text:a xlink:href="`+up+`other.docx">link</text:a></text:p>`) +
					row(` table:formula="of:=HYPERLINK(&quot;../formula.docx&quot;;&quot;link&quot;)"><text:p>link</text:p>`) + `</table:table></office:spreadsheet>`
			},
			[]string{"other.docx", "../formula.docx"},
		},
		{
			formatODP, "presentation", pageLayout("PM1", "28cm", "21cm", ""), `<style:master-page style:name="Default" style:page-layout-name="PM1"/>`,
			func(up string) string {
				return `<office:presentation` + spaces + `><draw:page draw:name="S1" draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="26cm" svg:height="3cm"><draw:text-box><text:p>` + texts(up) +
					`</text:p></draw:text-box></draw:frame><draw:a xlink:href="` + up + `shape.docx"><draw:rect` + box("1cm") + `/></draw:a>` +
					`<draw:rect` + box("8cm") + event + up + `click.docx"/></office:event-listeners></draw:rect></draw:page></office:presentation>`
			},
			append([]string{"shape.docx", "click.docx"}, links...),
		},
	} {
		styles := `<office:automatic-styles>` + tc.auto + `</office:automatic-styles>`
		for name, src := range map[string][]byte{
			"flat": []byte(flatODF(tc.kind, tc.auto, tc.main, tc.body(""))),
			"package": zipParts(t, map[string]string{
				"mimetype":    "application/vnd.oasis.opendocument." + tc.kind,
				"content.xml": `<office:document-content ` + odfNS + ` office:version="1.3">` + styles + `<office:body>` + tc.body("../") + `</office:body></office:document-content>`,
				"styles.xml":  `<office:document-styles ` + odfNS + ` office:version="1.3">` + styles + `<office:master-styles>` + tc.main + `</office:master-styles></office:document-styles>`,
			}),
		} {
			var out bytes.Buffer
			if _, err := fromFormat(tc.format, bytes.NewReader(src), fonts).WriteTo(context.Background(), &out); err != nil {
				t.Fatalf("%s %s: %v", name, tc.kind, err)
			}
			r, err := Open(context.Background(), bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatal(err)
			}
			annots, err := r.ExtractAnnotations(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			_ = r.Close()
			var got []string
			for _, a := range annots {
				got = append(got, a.URI)
			}
			// The text of a linked box is a link of its own.
			slices.Sort(got)
			got = slices.Compact(got)
			want := slices.Sorted(slices.Values(tc.want))
			if !slices.Equal(got, want) {
				t.Errorf("%s %s: links %q, want %q", name, tc.kind, got, want)
			}
		}
	}
}
