package docx

import (
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/text"
)

// averageWidths holds the average character width, in ems, of Microsoft
// faces litho draws with a substitute, as their files store it: Word
// balances spaces against a face's OS/2 xAvgCharWidth over its em
// ([document.balancedSpaces]), and a substitute stores its own, even
// where its advances match (Liberation Serif stores 1124 of 2048 for
// Times New Roman's 821). The older faces store the average of the OS/2
// tables of versions 0 to 2, the lowercase letters and the space
// weighted by their frequency in English; Calibri and the faces of its
// time the average of all their glyphs.
//
// # Corpus evidence
//
//   - probe, docx: under balanceSingleByteDoubleByteWidth and useFELayout,
//     each space of a run of two or more prints 0.40 em wide in Times New
//     Roman (821 of 2048), 0.44 em in Arial (904), 0.52 em in Calibri and
//     0.60 em in Courier New (1229), at 8, 10, 16 and 24 points: each the
//     face's xAvgCharWidth.
var averageWidths = map[string]float64{
	"times new roman":      821.0 / 2048,
	"arial":                904.0 / 2048,
	"arial narrow":         741.0 / 2048,
	"arial black":          1131.0 / 2048,
	"calibri":              1067.0 / 2048,
	"courier new":          1229.0 / 2048,
	"comic sans ms":        959.0 / 2048,
	"georgia":              901.0 / 2048,
	"impact":               838.0 / 2048,
	"microsoft sans serif": 901.0 / 2048,
	"tahoma":               910.0 / 2048,
	"trebuchet ms":         929.0 / 2048,
	"verdana":              1041.0 / 2048,
}

// halfWidth is the average character width, in ems, of an East Asian face
// whose Latin letters and spaces are half its ideographs' width (SimSun, MS
// Mincho, Batang): half the em.
const halfWidth = 0.5

// eastAsianFaces names the East Asian faces of [halfWidth] that Word
// documents name in Latin letters; a face named in East Asian characters
// is taken as one too.
var eastAsianFaces = map[string]bool{
	"simsun": true, "nsimsun": true, "simhei": true, "kaiti": true, "fangsong": true,
	"ms mincho": true, "ms gothic": true, "mingliu": true, "batang": true, "gulim": true,
	"dotum": true, "gungsuh": true,
}

// averageWidth returns the average character width, in ems, of the face
// named face: a Microsoft face's of [averageWidths], half the em for an
// East Asian face, else the OS/2 xAvgCharWidth of the face litho draws
// the name with when that face is the one named, and false for a face of
// no known average, one litho substitutes.
func (d *document) averageWidth(face string) (float64, bool) {
	name := strings.ToLower(strings.TrimSpace(face))
	if w, ok := averageWidths[name]; ok {
		return w, true
	}
	if eastAsianFaces[name] {
		return halfWidth, true
	}
	for _, r := range name {
		if r >= 0x2E80 {
			return halfWidth, true
		}
	}
	if d.fonts == nil || name == "" {
		return 0, false
	}
	const size = 100
	fc := d.fonts.Match(text.Style{Families: []string{strings.TrimSpace(face)}, Size: size})
	if fc == nil || !strings.EqualFold(fc.Family(), strings.TrimSpace(face)) {
		return 0, false
	}
	if w := fc.Metrics(size).AvgCharWidth / size; w > 0 {
		return w, true
	}
	return 0, false
}

// balancedSpaces returns the extra word spacing of each space of a run of
// two or more in a run of properties props set in st, and false when
// such spaces keep their width. Under balanceSingleByteDoubleByteWidth
// with useFELayout (17.15.3.1, 17.15.3.3), Word sets each of them as wide
// as the average character of the run's East Asian face, its Latin face
// when it names none; a lone space keeps its width.
//
// # Corpus evidence
//
//   - probe, docx: a lone space keeps its width and every space of a run
//     of two or more widens, ten leading spaces too; with useFELayout and
//     without the setting no space widens, nor with the setting alone and
//     no East Asian language.
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/mixed_features/webappdis.docx,
//     Times New Roman 10 with the East Asian theme face SimSun, prints
//     lines of 3, 7 and 11 leading spaces 5 points a space.
func (d *document) balancedSpaces(props runProps, st *css.Style) (float64, bool) {
	if !d.settings.balanceSpaces {
		return 0, false
	}
	face := props.fonts.eastAsia
	if strings.TrimSpace(face) == "" {
		face = props.fonts.ascii
	}
	avg, ok := d.averageWidth(face)
	if !ok {
		return 0, false
	}
	sp := d.textWidth(" ", st)
	if sp <= 0 {
		return 0, false
	}
	return float64(avg*st.FontSize) - sp, true
}

// splitSpaceRuns returns the pieces of t: its runs of two spaces or more
// apart from the text around them, in order.
func splitSpaceRuns(t string) []string {
	if !strings.Contains(t, "  ") {
		return []string{t}
	}
	var out []string
	start := 0
	for i := 0; i < len(t); {
		if t[i] != ' ' {
			_, n := utf8.DecodeRuneInString(t[i:])
			i += n
			continue
		}
		j := i
		for j < len(t) && t[j] == ' ' {
			j++
		}
		if j-i >= 2 {
			if i > start {
				out = append(out, t[start:i])
			}
			out = append(out, t[i:j])
			start = j
		}
		i = j
	}
	if start < len(t) {
		out = append(out, t[start:])
	}
	return out
}

// balancedText returns the text nodes of t in style st, each run of two
// spaces or more in the style spaced, word spacing grown by extra.
func (d *document) balancedText(t string, st, spaced *css.Style) []*layout.Node {
	pieces := splitSpaceRuns(t)
	out := make([]*layout.Node, 0, len(pieces))
	for _, p := range pieces {
		s := st
		if len(p) >= 2 && strings.Trim(p, " ") == "" {
			s = spaced
		}
		out = append(out, &layout.Node{Kind: layout.Text, Style: s, Text: p})
	}
	return out
}
