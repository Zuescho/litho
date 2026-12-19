package docx

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// maxStyleChain caps the basedOn chain followed from a style. Anti-DoS
// guard, not spec-mandated: Word's style hierarchies are a handful deep,
// and a cycle stops at the first style seen twice anyway.
const maxStyleChain = 64

// style is one w:style definition (ECMA-376 Part 1, 17.7.4.17).
type style struct {
	id, typ, name, basedOn, link string
	isDefault                    bool
	ppr                          *paraProps
	rpr                          *runProps
	tbl                          *tableProps
	tc                           *cellProps
	tr                           *rowProps
	// cond holds the conditional formatting of a table style by type
	// (17.7.6: wholeTable, firstRow, band1Horz...).
	cond map[string]*condFormat
}

// condFormat is one w:tblStylePr (ECMA-376 Part 1, 17.7.6.6).
type condFormat struct {
	ppr *paraProps
	rpr *runProps
	tbl *tableProps
	tc  *cellProps
	tr  *rowProps
}

// unstatedKern is the least font size in points that kerns in a document
// that states no default run properties: ECMA-376 Part 1, 17.7.5.5 leaves
// them to the application, and Word and LibreOffice both kern every size
// there, where a stated w:rPrDefault without w:kern kerns none (17.3.2.19).
// Half a point is the least size w:sz can say.
const unstatedKern = 0.5

// unstatedAfter and unstatedLine are the paragraph spacing of a document
// that states no default paragraph properties (no w:pPrDefault, 17.7.5.3,
// which leaves them to the application), as Word prints it: 8 points
// after each paragraph and lines 1.15 times their height, 276 240ths.
//
// # Corpus evidence
//
//   - probe, docx: three paragraphs without a styles part, and with a
//     styles part without docDefaults, print in Calibri 12 25.0 points
//     apart from one line to the next paragraph and their wrapped lines
//     about 16.9 points apart, 1.15 times Calibri's 14.65.
//   - probe, docx: a document whose docDefaults hold an rPrDefault alone,
//     on a grid of 15.6-point lines, spaces its single-line paragraphs
//     1.15 pitches apart plus 8 points.
//   - poi/docx document/Bug66263-paragraph.docx and libreoffice/docx
//     ooxmlexport/customxml-two-data-stores.docx, with no styles part:
//     single-line paragraphs 25.0 points apart.
const (
	unstatedAfter float64 = 8
	unstatedLine  float64 = 276
)

// styleSheet is the resolved styles part (ECMA-376 Part 1, 17.7).
type styleSheet struct {
	byID map[string]*style
	// defRun and defPara are the document defaults (17.7.5).
	defRun  runProps
	defPara paraProps
	// defaultPara, defaultChar and defaultTable are the default styles of
	// each type (17.7.4.17, the default attribute).
	defaultPara, defaultChar, defaultTable string
	// absent reports a document without a styles part, and runDefaults
	// one whose document defaults state run properties (rPrDefault);
	// eastAsianDefaults one whose run defaults name an East Asian face
	// (rFonts eastAsia, not through the theme).
	absent, runDefaults, eastAsianDefaults bool
	// headings holds the paragraph style named "heading n" at n, for the
	// headings of imported HTML, found once a set of styles; nil until
	// asked, and again once styles are added.
	headings []string
}

// paragraphStyleNamed returns the id of the paragraph style named name,
// case ignored, the least id of several, "" for none.
func (s *styleSheet) paragraphStyleNamed(name string) string {
	found := ""
	for id, st := range s.byID {
		if st.typ == "paragraph" && strings.EqualFold(st.name, name) && (found == "" || id < found) {
			found = id
		}
	}
	return found
}

// headingStyle returns the id of the paragraph style named "heading n",
// n 1 to 6, the least id of several, "" for none. One pass over the
// styles finds all six: a chunk's every heading asking would cost the
// headings times the styles.
func (s *styleSheet) headingStyle(n int) string {
	if s.headings == nil {
		s.headings = make([]string, 7)
		for id, st := range s.byID {
			if st.typ != "paragraph" || len(st.name) != len("heading 1") || !strings.EqualFold(st.name[:len("heading ")], "heading ") {
				continue
			}
			k := int(st.name[len(st.name)-1] - '0')
			if k >= 1 && k <= 6 && (s.headings[k] == "" || id < s.headings[k]) {
				s.headings[k] = id
			}
		}
	}
	if n < 1 || n > 6 {
		return ""
	}
	return s.headings[n]
}

// parseStyles reads the styles part's root, w:styles; nil yields the
// built-in defaults alone.
//
// A document that states no default run properties, no styles part, no
// docDefaults or no w:rPrDefault in it, prints in Calibri 12 as Word
// prints it: ECMA-376 Part 1, 17.7.5.5 leaves those defaults to the
// application.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlimport/tdf108350.docx, tdf108714.docx,
//     tdf108806.docx, tdf108849.docx, layout/tdf117188.docx,
//     ooxmlimport/linked-picture.docx and
//     ooxmlexport/customxml-two-data-stores.docx, which have no styles
//     part, print their unstyled runs in Calibri 12; so do
//     ooxmlimport/tdf104167.docx and ooxmlexport/fdo59273.docx, whose
//     styles part has no docDefaults.
//   - poi/docx: document/Bug60341.docx, Bug66263-paragraph.docx,
//     Bug66263-table.docx and openxml4j/TestCreatePackageOUTPUT.docx, with
//     no styles part, the same.
//   - libreoffice/docx ooxmlexport/NumberedList.docx: an rPrDefault naming
//     a font and no size prints at 10 points, the size of 17.3.2.38.
//   - probe, docx: a 24 pt line of Calibri, with and without w:kern, in
//     six documents: no styles part, a styles part without docDefaults, an
//     empty docDefaults, docDefaults with pPrDefault alone, an empty
//     rPrDefault, and an rPrDefault that names fonts and a size. Word and
//     LibreOffice kern the line without w:kern in the first four and leave
//     it unkerned in the last two. At 6 pt, without a styles part, both
//     kern it too.
func (d *document) parseStyles(root *ooxml.Element) *styleSheet {
	s := &styleSheet{byID: map[string]*style{}}
	if root == nil || root.Child(w, "docDefaults").Child(w, "rPrDefault") == nil {
		s.defRun.fonts = fontSpec{ascii: "Calibri", hAnsi: "Calibri"}
		s.defRun.size = new(12.0)
		s.defRun.sizeCs = new(12.0)
		s.defRun.kern = new(unstatedKern)
	}
	if root == nil || root.Child(w, "docDefaults").Child(w, "pPrDefault") == nil {
		s.defPara.after = new(unstatedAfter)
		s.defPara.line = new(unstatedLine)
		s.defPara.lineRule = new("auto")
	}
	if root == nil {
		s.absent = true
		d.setCharUnit(s.defRun.size)
		return s
	}
	dd := root.Child(w, "docDefaults")
	if dd != nil {
		if rd := dd.Child(w, "rPrDefault"); rd != nil {
			s.runDefaults = true
			if r := rd.Child(w, "rPr"); r != nil {
				s.defRun = *d.parseRunProps(r)
				_, s.eastAsianDefaults = r.Child(w, "rFonts").Attr("eastAsia")
			}
		}
	}
	d.setCharUnit(s.defRun.size)
	if dd != nil {
		if p := dd.Child(w, "pPrDefault").Child(w, "pPr"); p != nil {
			s.defPara = *d.parseParaProps(p)
		}
	}
	for _, e := range root.Kids() {
		if !e.Is(w, "style") {
			continue
		}
		st := &style{
			id:        attrOr(e, "styleId"),
			typ:       attrOr(e, "type"),
			name:      attrOr(e.Child(w, "name"), "val"),
			basedOn:   attrOr(e.Child(w, "basedOn"), "val"),
			link:      attrOr(e.Child(w, "link"), "val"),
			isDefault: hasAttr(e, "default") && ooxml.OnOff(attrOr(e, "default"), true),
		}
		if st.typ == "" {
			st.typ = "paragraph"
		}
		if p := e.Child(w, "pPr"); p != nil {
			st.ppr = d.parseParaProps(p)
		}
		if lvl, ok := builtinHeading(st); ok && (st.ppr == nil || st.ppr.outline == nil) {
			if st.ppr == nil {
				st.ppr = &paraProps{}
			}
			st.ppr.outline = new(lvl)
		}
		if r := e.Child(w, "rPr"); r != nil {
			st.rpr = d.parseRunProps(r)
		}
		if t := e.Child(w, "tblPr"); t != nil {
			st.tbl = d.parseTableProps(t)
		}
		if t := e.Child(w, "tcPr"); t != nil {
			st.tc = d.parseCellProps(t)
		}
		if t := e.Child(w, "trPr"); t != nil {
			st.tr = parseRowProps(t)
		}
		for _, c := range e.Kids() {
			if !c.Is(w, "tblStylePr") {
				continue
			}
			if st.cond == nil {
				st.cond = map[string]*condFormat{}
			}
			cf := &condFormat{}
			if p := c.Child(w, "pPr"); p != nil {
				cf.ppr = d.parseParaProps(p)
			}
			if r := c.Child(w, "rPr"); r != nil {
				cf.rpr = d.parseRunProps(r)
			}
			if t := c.Child(w, "tblPr"); t != nil {
				cf.tbl = d.parseTableProps(t)
			}
			if t := c.Child(w, "tcPr"); t != nil {
				cf.tc = d.parseCellProps(t)
			}
			if t := c.Child(w, "trPr"); t != nil {
				cf.tr = parseRowProps(t)
			}
			st.cond[attrOr(c, "type")] = cf
		}
		if st.id == "" {
			// Word keys a style without a styleId by its name: a pStyle
			// naming it applies it.
			//
			// # Corpus evidence
			//
			//   - poi/docx 60329: its spacer rows of trHeight 180 twips
			//     hold an empty paragraph of EmptyCellLayoutStyle, a style
			//     of 1 point text with a name and neither styleId nor type;
			//     Word prints the rows 9.8 points apart from the rows
			//     before them where a row of Normal text would take 12.4.
			st.id = st.name
		}
		if st.id == "" {
			continue
		}
		if _, dup := s.byID[st.id]; dup {
			// The first definition of an ID wins, as Word reads it.
			continue
		}
		s.byID[st.id] = st
		if st.isDefault {
			switch st.typ {
			case "paragraph":
				// The last default paragraph style wins (17.7.4.17: "If
				// this attribute is specified by multiple styles, then the
				// last instance shall be used"), as LibreOffice reads it.
				s.defaultPara = st.id
			case "character":
				if s.defaultChar == "" {
					s.defaultChar = st.id
				}
			case "table":
				if s.defaultTable == "" {
					s.defaultTable = st.id
				}
			}
		}
	}
	return s
}

// hasAttr reports whether e carries the attribute local.
func hasAttr(e *ooxml.Element, local string) bool {
	_, ok := e.Attr(local)
	return ok
}

// chain returns the styles from the root of id's basedOn chain down to
// id, of type typ, a cycle or a missing style ending it.
func (s *styleSheet) chain(id, typ string) []*style {
	var out []*style
	seen := map[string]bool{}
	for id != "" && len(out) < maxStyleChain && !seen[id] {
		seen[id] = true
		st := s.byID[id]
		if st == nil || st.typ != typ {
			break
		}
		out = append(out, st)
		id = st.basedOn
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// paraStyle returns the paragraph and run properties of paragraph style
// id merged along its chain; an unknown id takes the default paragraph
// style (17.7.4.17).
func (s *styleSheet) paraStyle(id string) (paraProps, runProps) {
	if _, ok := s.byID[id]; !ok || s.byID[id].typ != "paragraph" {
		id = s.defaultPara
	}
	var p paraProps
	var r runProps
	for _, st := range s.chain(id, "paragraph") {
		p = p.merge(st.ppr)
		r = r.merge(st.rpr)
	}
	return p, r
}

// isHyperlink reports the character style Word links take, the one
// whose ID or name is Hyperlink.
func (s *styleSheet) isHyperlink(id string) bool {
	st, ok := s.byID[id]
	return ok && st.typ == "character" && (strings.EqualFold(st.id, "Hyperlink") || strings.EqualFold(st.name, "Hyperlink"))
}

// charStyle returns the run properties of character style id merged along
// its chain, none for an unknown id.
func (s *styleSheet) charStyle(id string) runProps {
	var r runProps
	for _, st := range s.chain(id, "character") {
		r = r.merge(st.rpr)
	}
	return r
}

// styleByName returns the ID of the style of type typ whose name is name,
// compared without case, "" for none: the first in ID order.
func (s *styleSheet) styleByName(name, typ string) string {
	best := ""
	for id, st := range s.byID {
		if st.typ == typ && strings.EqualFold(st.name, name) && (best == "" || id < best) {
			best = id
		}
	}
	return best
}

// tableStyle returns the chain of table style id, the default table style
// for an unknown id.
func (s *styleSheet) tableStyle(id string) []*style {
	if st, ok := s.byID[id]; !ok || st.typ != "table" {
		id = s.defaultTable
	}
	return s.chain(id, "table")
}

// builtinHeading returns the outline level of a built-in heading style,
// the paragraph style named "heading 1" to "heading 9" (ECMA-376 Part 1,
// 17.7.4.9 name: the built-in styles are named by their English names),
// 0 to 8: Word gives such a style its outline level when the style does
// not set one (17.3.1.20 outlineLvl).
//
// # Corpus evidence
//
//   - poi/docx document/61787: Word bookmarks the paragraphs of heading
//     styles whose definitions carry no w:outlineLvl, at the level their
//     names say.
//   - libreoffice/docx ooxmlimport/tdf104167: the same.
func builtinHeading(st *style) (int, bool) {
	if st.typ != "paragraph" {
		return 0, false
	}
	n, ok := strings.CutPrefix(strings.ToLower(st.name), "heading ")
	if !ok || len(n) != 1 || n[0] < '1' || n[0] > '9' {
		return 0, false
	}
	return int(n[0] - '1'), true
}
