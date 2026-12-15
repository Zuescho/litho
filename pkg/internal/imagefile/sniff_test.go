package imagefile

import (
	"strings"
	"testing"
)

// TestSniff_TellsAnSVGPastAnInternalSubset locks that an SVG whose DOCTYPE
// declares entities in an internal subset, as Adobe Illustrator writes
// it, is told as SVG: the subset's declarations, comments and processing
// instructions hold > and ], and a subset may run past the first
// [svgHeadBytes].
//
// # Corpus evidence
//
//   - probe, svg: Chromium in gotenberg/gotenberg:9.10.3 shows each such
//     file as an img, a CSS background and a page.
func TestSniff_TellsAnSVGPastAnInternalSubset(t *testing.T) {
	const dt = `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [`
	for _, tc := range []struct {
		name, in string
		want     Format
	}{
		{"illustrator", "<?xml version=\"1.0\"?>\n<!-- Generator: Adobe Illustrator -->\n" + dt + "\n\t<!ENTITY ns_svg \"http://www.w3.org/2000/svg\">\n\t<!ENTITY ns_xlink \"http://www.w3.org/1999/xlink\">\n]>\n<svg xmlns=\"&ns_svg;\"/>", SVG},
		{"byte order mark, no XML declaration", "\xef\xbb\xbf" + dt + `<!ENTITY a "x">]><svg/>`, SVG},
		{"markup in the subset", dt + `<!-- > ] --><?pi > ] ?><!ATTLIST rect fill CDATA "]>"><!ENTITY t "a > ] b">]>` + "\n<svg>", SVG},
		{"a long subset", dt + strings.Repeat(`<!ENTITY p "M0 0 L10 10 L20 20 L30 30 Z">`, 400) + `]><!-- c --><svg>`, SVG},
		{"no subset", `<?xml version="1.0"?>` + dt[:len(dt)-2] + `><svg>`, SVG},
		{"unterminated subset", dt + `<!ENTITY a "x"><svg>`, Unknown},
		{"another root", dt + `<!ENTITY a "x">]><html>`, Unknown},
		{"a subset past the window", dt + strings.Repeat(" ", svgSubsetBytes) + `]><svg>`, Unknown},
	} {
		if got := Sniff([]byte(tc.in)); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestSniff_TellsAnSVGWhoseRootHasAPrefix locks that an SVG whose root
// is written with a namespace prefix bound to SVG, <svg:svg>, is told as
// SVG, and an element whose name only ends in svg is not.
//
// # Corpus evidence
//
//   - probe, svg: Chromium in gotenberg/gotenberg:9.10.3 shows an
//     <svg:svg> file named .svg and as a data:image/svg+xml URL, with and
//     without an XML declaration; LibreOffice in the same image draws it
//     in an ODT, an ODS and an ODP, whatever its name and manifest type.
func TestSniff_TellsAnSVGWhoseRootHasAPrefix(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		want     Format
	}{
		{"prefixed root", `<svg:svg xmlns:svg="http://www.w3.org/2000/svg"><svg:rect/></svg:svg>`, SVG},
		{"prefixed root after an XML declaration", "<?xml version=\"1.0\"?>\n<s:svg xmlns:s=\"http://www.w3.org/2000/svg\"/>", SVG},
		{"plain root", `<svg>`, SVG},
		{"a name ending in svg", `<mysvg>`, Unknown},
		{"an empty prefix", `<:svg>`, Unknown},
		{"two colons", `<a:b:svg>`, Unknown},
		{"another prefixed root", `<svg:rect>`, Unknown},
		{"a name past the cap", "<" + strings.Repeat("p", maxTagNameBytes) + ":svg>", Unknown},
	} {
		if got := Sniff([]byte(tc.in)); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestSniff_TellsAnSVGPastALongProlog locks that an SVG whose XML
// declaration, comments or processing instructions run past
// [svgHeadBytes], as a licence comment does, is told as SVG, and that
// the root must still start soon after them.
//
// # Corpus evidence
//
//   - probe, svg: Chromium in gotenberg/gotenberg:9.10.3 shows a file
//     whose XML declaration is followed by a comment of 5 KB, and one
//     whose root follows 600 spaces, named .svg; LibreOffice in the same
//     image draws both in an ODT, an ODS and an ODP.
func TestSniff_TellsAnSVGPastALongProlog(t *testing.T) {
	long := strings.Repeat("licence text ", 400)
	for _, tc := range []struct {
		name, in string
		want     Format
	}{
		{"a long comment", "<?xml version=\"1.0\"?>\n<!-- " + long + "-->\n<svg>", SVG},
		{"a long processing instruction", "<?xml-stylesheet href=\"" + long + "\"?><svg>", SVG},
		{"comments in a row", strings.Repeat("<!-- "+long+"-->", 4) + "<svg>", SVG},
		{"600 spaces", strings.Repeat(" ", 600) + "<svg>", SVG},
		{"the root too far past a comment", "<!-- c -->" + strings.Repeat(" ", svgHeadBytes) + "<svg>", Unknown},
		{"an unterminated comment", "<!-- " + long + "<svg>", Unknown},
		{"a comment past the window", "<!-- " + strings.Repeat(" ", svgSubsetBytes) + "--><svg>", Unknown},
	} {
		if got := Sniff([]byte(tc.in)); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// FuzzSniff tells attacker-controlled bytes: no panic, and a file told as
// SVG starts with a byte order mark, white space or markup.
func FuzzSniff(f *testing.F) {
	valid := "<?xml version=\"1.0\"?><!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"svg11.dtd\" [<!-- ] > --><!ENTITY a \"]>\"><?pi ]>?>]>\n<svg/>"
	f.Add([]byte(valid))
	f.Add([]byte(valid[:len(valid)/2]))
	f.Fuzz(func(t *testing.T, data []byte) {
		if Sniff(data) != SVG {
			return
		}
		if rest := strings.TrimLeft(strings.TrimPrefix(string(data), "\xef\xbb\xbf"), " \t\r\n"); !strings.HasPrefix(rest, "<") {
			t.Fatalf("%q told as SVG", data)
		}
	})
}
