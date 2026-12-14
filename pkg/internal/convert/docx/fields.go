package docx

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/omml"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// maxOpenFields caps the complex fields open at once. Anti-DoS guard, not
// spec-mandated: Word nests fields a few levels (an IF around a REF).
const maxOpenFields = 32

// field is a complex field being read (ECMA-376 Part 1, 17.16.18): its
// instruction, whether its result is being read, and what the converter
// does with the result.
type field struct {
	instr strings.Builder
	// result is set once the separate character is read.
	result bool
	// computed hides the cached result: the converter wrote the value.
	computed bool
	// link is set when the result became a hyperlink.
	link bool
	// locked is the begin character's w:fldLock: the result stays as
	// stored (17.16.18).
	locked bool
	// lang is the language the run of the begin character states, ""
	// for none: the language a computed date formats in.
	lang string
	// ff is the begin character's w:ffData, a legacy form field's
	// (17.16.17), and control the field it becomes while its result is
	// read ([document.legacyResult]).
	ff      *ooxml.Element
	control *formfield.Control
}

// inTOC reports a run inside the result of an open TOC field (17.16.5.68).
func (s *story) inTOC() bool {
	for _, f := range s.open {
		if f.result && strings.EqualFold(firstWord(f.instr.String()), "TOC") {
			return true
		}
	}
	return false
}

// firstWord returns the first space-separated word of s.
func firstWord(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// top returns the innermost open field, nil for none.
func (s *story) top() *field {
	if len(s.open) == 0 {
		return nil
	}
	return s.open[len(s.open)-1]
}

// hiding reports whether run content is hidden: a field instruction is
// being read, or the cached result of a field the converter computed.
func (s *story) hiding() bool {
	for _, f := range s.open {
		if !f.result || f.computed {
			return true
		}
	}
	return false
}

// fieldChar handles a w:fldChar (17.16.18): begin opens a field, separate
// starts its result, end closes it. The page fields of a header or
// footer are computed; a HYPERLINK makes its result a link; every other
// field shows its cached result, what Word last rendered. lang is the
// language the character's run states.
func (d *document) fieldChar(s *story, c *ooxml.Element, st *css.Style, lang string, sink *inlineSink) {
	switch attrOr(c, "fldCharType") {
	case "begin":
		if len(s.open) >= maxOpenFields {
			return
		}
		s.open = append(s.open, &field{locked: fieldLocked(c), lang: lang, ff: c.Child(w, "ffData")})
	case "separate":
		if f := s.top(); f != nil && !f.result {
			d.startResult(s, f, st, sink)
		}
	case "end":
		f := s.top()
		if f == nil {
			return
		}
		if !f.result {
			d.startResult(s, f, st, sink)
		}
		if f.link {
			sink.closeLink()
		}
		if f.control != nil {
			d.endLegacy(f, sink)
		}
		s.open = s.open[:len(s.open)-1]
	}
}

// startResult starts the result of field f, writing the value of a field
// the converter computes.
func (d *document) startResult(s *story, f *field, st *css.Style, sink *inlineSink) {
	f.result = true
	instr := f.instr.String()
	if hiddenField(instr) {
		f.computed = true
		return
	}
	if d.legacyResult(f, st, sink) {
		return
	}
	if q := omml.ReadField(instr, st.FontFamilies, omml.RunStyle{Size: st.FontSize, Color: colorOf(st.Color)}); q != nil {
		// An EQ field (17.16.5.20) draws its equation in place of a
		// result, as Word does, which stores none.
		f.computed = true
		d.equation(q, st, st, sink)
		return
	}
	if v, ok := d.computeField(s, instr, f.lang, f.locked); ok {
		f.computed = true
		sink.add(&layout.Node{Kind: layout.Element, Style: st, Children: []*layout.Node{{Kind: layout.Text, Style: st, Text: v}}})
		return
	}
	if href := fieldLink(instr, sink); href != "" {
		f.link = true
		sink.openLink(href)
	}
}

// simpleField builds a w:fldSimple (17.16.19): its computed value, else
// its cached result, a link for a HYPERLINK.
func (d *document) simpleField(s *story, rp resolvedPara, ps *css.Style, lineMult float64, e *ooxml.Element, sink *inlineSink, depth int) {
	instr := attrOr(e, "instr")
	if hiddenField(instr) {
		return
	}
	props := rp.run
	if r := e.Find(w, "rPr"); r != nil {
		props = props.merge(d.parseRunProps(r))
	}
	var lang string
	if props.lang != nil {
		lang = *props.lang
	}
	if v, ok := d.computeField(s, instr, lang, fieldLocked(e)); ok {
		own := inlineOf(ps)
		d.applyRun(&own, props, lineMult)
		st := d.share(&own)
		sink.add(&layout.Node{Kind: layout.Element, Style: st, Children: []*layout.Node{{Kind: layout.Text, Style: st, Text: v}}})
		return
	}
	if href := fieldLink(instr, sink); href != "" {
		sink.openLink(href)
		d.inlines(s, rp, ps, lineMult, e, sink, depth+1)
		sink.closeLink()
		return
	}
	d.inlines(s, rp, ps, lineMult, e, sink, depth+1)
}

// computeField returns the value of the date fields ([document.dateField])
// and of the page fields in a header or footer, false for any other field
// or outside one (17.16.5.43 PAGE, 17.16.5.38 NUMPAGES and 17.16.5.53
// SECTIONPAGES, with their \* format switches, and 17.16.5.59 STYLEREF).
// PAGE and NUMPAGES take the page number format of the section,
// SECTIONPAGES Arabic numerals, unless a switch says otherwise. A locked
// field keeps its cached result.
//
// # Corpus evidence
//
//   - probe, docx: Word prints "p i of 2" and "p ii of 2" for PAGE and
//     SECTIONPAGES in the footer of a lowerRoman section of two pages,
//     "p 3 of 3" to "p 5 of 3" in the decimal section after it.
func (d *document) computeField(s *story, instr, lang string, locked bool) (string, bool) {
	if locked {
		return "", false
	}
	if v, ok := d.dateField(instr, lang); ok {
		return v, true
	}
	if s.fields == nil {
		return "", false
	}
	words := strings.Fields(instr)
	if len(words) == 0 {
		return "", false
	}
	v := s.fields
	n, format := v.page, v.format
	switch strings.ToUpper(words[0]) {
	case "STYLEREF":
		ref, ok := parseStyleRef(instr)
		if !ok || d.refs == nil || v.sheet == 0 {
			return "", false
		}
		t, ok := d.refs.onPage(ref, v.sheet)
		return fieldCase(t, words), ok
	case "PAGE":
	case "NUMPAGES":
		n = v.pages
	case "SECTIONPAGES":
		// Word writes a section's page count in Arabic numerals whatever
		// the section's page number format.
		n, format = v.sectionPages, "decimal"
	default:
		return "", false
	}
	return fieldCase(fieldNumber(n, format, words), words), true
}

// fieldNumbers maps the numeric format switches of a field (ECMA-376
// Part 1, 17.16.4.3), lower-cased, onto the number formats that write
// them; the text forms CardText and OrdText write lower-cased. Roman and
// alphabetic take the case of the switch's first letter.
var fieldNumbers = map[string]string{ // a read-only spec table, ECMA-376 Part 1, 17.16.4.3.
	"arabic": "decimal", "ordinal": "ordinal", "cardtext": "cardinalText", "ordtext": "ordinalText",
	"arabicdash": "numberInDash", "hex": "hex", "circlenum": "decimalEnclosedCircle",
	"hebrew1": "hebrew1", "hebrew2": "hebrew2", "arabicabjad": "arabicAbjad", "arabicalpha": "arabicAlpha",
	"hindiletter1": "hindiVowels", "hindiletter2": "hindiConsonants", "thailetter": "thaiLetters",
	"thaiarabic": "thaiNumbers", "hindiarabic": "hindiNumbers", "iroha": "iroha", "aiueo": "aiueo",
	"ganada": "ganada", "chosung": "chosung",
}

// fieldNumber writes n as a field's last numeric format switch asks
// (17.16.4.3 \*), else in format, the section's page number format,
// else in decimal. ArabicDash writes "- n -".
//
// # Corpus evidence
//
//   - litho/docx fields-page: Word prints PAGE \* ArabicDash "- 1 -", \*
//     CardText "one", \* Ordinal "1st" and NUMPAGES \* roman \* Upper
//     "III".
func fieldNumber(n int, format string, words []string) string {
	for i := 1; i+1 < len(words); i++ {
		if words[i] != `\*` {
			continue
		}
		sw := words[i+1]
		upper := sw != "" && sw[0] >= 'A' && sw[0] <= 'Z'
		switch low := strings.ToLower(sw); {
		case low == "roman" && upper:
			format = "upperRoman"
		case low == "roman":
			format = "lowerRoman"
		case low == "alphabetic" && upper:
			format = "upperLetter"
		case low == "alphabetic":
			format = "lowerLetter"
		default:
			if f, ok := fieldNumbers[low]; ok {
				format = f
			}
		}
	}
	if format == "" {
		format = "decimal"
	}
	s := formatNumber(n, format)
	switch format {
	case "numberInDash":
		s = "- " + strconv.Itoa(n) + " -"
	case "cardinalText", "ordinalText":
		s = strings.ToLower(s)
	}
	return s
}

// fieldCase applies the case switches of a field to its result s (ECMA-376
// Part 1, 17.16.4.3 \* Caps, FirstCap, Lower, Upper), the last one
// winning.
func fieldCase(s string, words []string) string {
	for i := len(words) - 2; i >= 1; i-- {
		if words[i] != `\*` {
			continue
		}
		switch strings.ToLower(words[i+1]) {
		case "upper":
			return strings.ToUpper(s)
		case "lower":
			return strings.ToLower(s)
		case "firstcap":
			r, size := utf8.DecodeRuneInString(s)
			return string(unicode.ToUpper(r)) + s[size:]
		case "caps":
			return capWords(s)
		}
	}
	return s
}

// capWords returns s with the first letter of each word upper-cased.
func capWords(s string) string {
	var b strings.Builder
	start := true
	for _, r := range s {
		if start && unicode.IsLetter(r) {
			r = unicode.ToUpper(r)
		}
		start = unicode.IsSpace(r) || r == '-'
		b.WriteRune(r)
	}
	return b.String()
}

// hiddenField reports a field whose result prints nothing, whatever
// result Word cached: SET, which assigns a bookmark (17.16.5, SET) and
// which LibreOffice imports as a hidden variable setter, and ASK, which
// assigns the answer to a prompt to a bookmark (17.16.5.4), its answer
// shown where a REF field names that bookmark.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlimport/n751017.docx: Word prints "ABbarC" for
//     A, an ASK field whose cached result is "bar", B, a REF to its
//     bookmark and C.
func hiddenField(instr string) bool {
	args := fieldArgs(instr)
	return len(args) > 0 && (strings.EqualFold(args[0], "SET") || strings.EqualFold(args[0], "ASK"))
}

// fieldLink returns the target a field's result links to, "" for none: a
// HYPERLINK's ([hyperlinkTarget]), and the bookmark a REF, PAGEREF or
// NOTEREF field with the \h switch names (17.16.5.51, 17.16.5.45 and
// 17.16.5.43: \h inserts a hyperlink to the bookmarked text), unless the
// field lies in a link already, a table of contents entry's.
//
// # Corpus evidence
//
//   - litho/docx fields-ref-bookmarks: Word links the results of REF \h,
//     PAGEREF \h and NOTEREF \h to their bookmarks' pages, and not those
//     of a REF or a bare bookmark field without \h.
//   - litho/docx fields-seq-captions: so linked, their link recall
//     reaches 1.
//   - poi/docx document/65099: the same.
func fieldLink(instr string, sink *inlineSink) string {
	if href := hyperlinkTarget(instr); href != "" {
		return href
	}
	args := fieldArgs(instr)
	if len(args) < 2 || sink.inFrame() || !slices.Contains(args[2:], `\h`) {
		return ""
	}
	switch strings.ToUpper(args[0]) {
	case "REF", "PAGEREF", "NOTEREF":
		return "#" + args[1]
	}
	return ""
}

// hyperlinkTarget returns the target of a HYPERLINK field instruction
// (17.16.5.25): its URL, "#" and its bookmark for a \l switch, "" for
// another field.
func hyperlinkTarget(instr string) string {
	args := fieldArgs(instr)
	if len(args) == 0 || !strings.EqualFold(args[0], "HYPERLINK") {
		return ""
	}
	var url, loc string
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case `\l`:
			if i+1 < len(args) {
				loc = args[i+1]
				i++
			}
		case `\o`, `\t`:
			i++
		default:
			if !strings.HasPrefix(args[i], `\`) && url == "" {
				url = args[i]
			}
		}
	}
	switch {
	case url != "" && loc != "":
		return url + "#" + loc
	case url != "":
		return url
	case loc != "":
		return "#" + loc
	}
	return ""
}

// fieldArgs splits a field instruction into its arguments, a quoted one
// unquoted (17.16.1).
func fieldArgs(instr string) []string {
	var out []string
	for i := 0; i < len(instr); {
		switch instr[i] {
		case ' ', '\t':
			i++
		case '"':
			j := strings.IndexByte(instr[i+1:], '"')
			if j < 0 {
				out = append(out, instr[i+1:])
				return out
			}
			out = append(out, instr[i+1:i+1+j])
			i += j + 2
		default:
			j := strings.IndexAny(instr[i:], " \t")
			if j < 0 {
				out = append(out, instr[i:])
				return out
			}
			out = append(out, instr[i:i+j])
			i += j
		}
	}
	return out
}

// pageFormat maps a pgNumType fmt (17.6.12) to a number format.
func pageFormat(f string) string {
	if f == "" {
		return "decimal"
	}
	return f
}
