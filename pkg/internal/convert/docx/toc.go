package docx

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxTOCFields caps the TOC fields of a document the update rebuilds; the
// fields past it print their stored results, with a warning. Anti-DoS guard, not
// spec-mandated: a document holds a table of contents and a table of
// figures or two, and each rebuilt table reads every source paragraph.
const maxTOCFields = 32

// maxIndexPasses bounds the layouts a document with an updated table of
// contents takes: 3. Anti-DoS guard, not spec-mandated: the first layout
// places the headings, the second sets the entries' page numbers, whose
// widths may move a line, and a third settles a table that moved its own
// headings to other pages; one that keeps moving them is left as the
// last layout drew it.
const maxIndexPasses = 3

// tocs is what the update of the tables of contents of a DOCX body holds
// (office.Options.UpdateIndexes): what their instructions ask of the
// document, read before the body is built, the fields found while it is
// built, and the paragraphs their entries may come from.
type tocs struct {
	// styles holds the lower-cased style names the \t switches name;
	// seqs the SEQ identifiers \c and \a name; marks the bookmarks \b
	// names.
	styles, seqs, marks map[string]bool
	fields              []*tocField
	// open is the field whose stored result the body is reading, depth
	// the fields open inside it, itself included.
	open  *tocField
	depth int
	// sources are the paragraphs an entry may come from, in document
	// order; order counts the paragraphs read, which a \b bookmark's
	// range is measured in.
	sources []tocSource
	order   int
	// from and to are the first and last paragraph order each bookmark
	// \b names spans, markIDs the ids of those whose end is still to
	// come.
	from, to map[string]int
	markIDs  map[string]string
	// closed holds the paragraphs a TOC field that ends in the body
	// begins in.
	closed map[*ooxml.Element]bool
	// stored maps a bookmark to the page number a PAGEREF field of a
	// stored table showed, the number an entry starts from.
	stored map[string]string
	// filling is set while the entries are built, which are no sources.
	filling bool
	// entries counts the entries built, against [office.MaxIndexEntries].
	entries int
}

// tocField is a TOC field of the body (ECMA-376 Part 1, 17.16.5.68)
// whose stored result the update replaces.
type tocField struct {
	sw tocSwitches
	// ph is the block that holds the table's place among the body's
	// blocks until its entries are built.
	ph *layout.Node
	// s is the body's story and at the section state where the field
	// stands, which its entries are built in.
	s  *story
	at tocPlace
	// built are the entries made, their page number texts and targets.
	built []tocEntry
}

// tocPlace is the state of the section a table stands in.
type tocPlace struct {
	linePitch float64
	// gridSpace and gridCell are the section's character grid
	// ([charGrid]).
	gridSpace, gridCell float64
	page                *section
	columned            bool
	noteSect            *ooxml.Element
	noteSects           int
}

// tocEntry is an entry made: the node of its source and the text node
// that shows its page number, nil when the entry shows none.
type tocEntry struct {
	target, page *layout.Node
}

// tocSource is a paragraph of the body an entry may come from.
type tocSource struct {
	node *layout.Node
	// p is the paragraph's element, whose runs an entry copies.
	p *ooxml.Element
	// styleLevel is the outline level the paragraph's style sets and
	// ownLevel the one its own properties set (17.3.1.20), 1 to 9, 0 for
	// none; style its style's name, lower-cased.
	styleLevel, ownLevel int
	// style and id are its style's name and id as [styleKey] writes
	// them.
	style, id string
	// seqs are the SEQ fields of the paragraph and tcs its TC fields.
	seqs []tocSeq
	tcs  []tocTC
	// order is the paragraph's place among those read.
	order int
}

// tocSeq is a SEQ field of a caption (17.16.5.56): its identifier and the
// caption's text after the field.
type tocSeq struct {
	id, after string
}

// tocTC is a TC field (17.16.5.69): its entry's text, level, type and
// whether it shows a page number.
type tocTC struct {
	text, typ string
	level     int
	noPage    bool
}

// tocSwitches are the switches of a TOC field (17.16.5.68).
type tocSwitches struct {
	// outline is \o's range of outline levels, own \u.
	outline         [2]int
	hasOutline, own bool
	// styles maps the lower-cased style names of \t to their levels.
	styles map[string]int
	// seq is the identifier of \c or \a, captions set by either; label
	// is unset by \a, which leaves the caption's label and number out.
	seq            string
	captions, bare bool
	// tc is set by \f or \l, tcType \f's identifier, tcLevels \l's range.
	tc       bool
	tcType   string
	tcLevels [2]int
	// noPages is \n's range, sep \p's separator.
	noPages [2]int
	sep     string
	// link is \h; tabs \w and breaks \x keep an entry's tabs and line
	// breaks; mark is \b's bookmark.
	link, tabs, breaks bool
	mark               string
}

// parseTOC reads the switches of the TOC instruction instr.
func parseTOC(instr string) tocSwitches {
	args := fieldArgs(instr)
	var sw tocSwitches
	value := func(i int) (string, bool) {
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], `\`) {
			return args[i+1], true
		}
		return "", false
	}
	for i := 1; i < len(args); i++ {
		v, ok := value(i)
		switch strings.ToLower(args[i]) {
		case `\o`:
			sw.hasOutline, sw.outline = true, levelRange(v, ok)
		case `\u`:
			sw.own = true
			continue
		case `\t`:
			sw.styles = styleLevels(v)
		case `\c`:
			sw.captions, sw.seq = true, v
		case `\a`:
			sw.captions, sw.bare, sw.seq = true, true, v
		case `\f`:
			sw.tc, sw.tcType = true, v
		case `\l`:
			sw.tc, sw.tcLevels = true, levelRange(v, ok)
		case `\n`:
			sw.noPages = levelRange(v, ok)
		case `\p`:
			sw.sep = v
		case `\h`:
			sw.link = true
			continue
		case `\w`:
			sw.tabs = true
			continue
		case `\x`:
			sw.breaks = true
			continue
		case `\b`:
			sw.mark = v
		default:
			continue
		}
		if ok {
			i++
		}
	}
	if sw.tc && sw.tcLevels == [2]int{} {
		sw.tcLevels = [2]int{1, 9}
	}
	if !sw.hasOutline && !sw.own && sw.styles == nil && sw.seq == "" && !sw.tc {
		// A field that names no source takes the heading levels, as \o
		// without a range does.
		sw.hasOutline, sw.outline = true, [2]int{1, 9}
	}
	return sw
}

// levelRange reads a range of levels "a-b", or "a" alone; 1 to 9 when ok
// is unset, no range given.
func levelRange(v string, ok bool) [2]int {
	if !ok {
		return [2]int{1, 9}
	}
	a, b, found := strings.Cut(v, "-")
	lo, err := intconv.Atoi(strings.TrimSpace(a))
	if err != nil {
		return [2]int{1, 9}
	}
	hi := lo
	if found {
		if h, err := intconv.Atoi(strings.TrimSpace(b)); err == nil {
			hi = h
		}
	}
	return [2]int{max(1, min(lo, 9)), max(1, min(hi, 9))}
}

// in reports whether level lies in the range r.
func in(r [2]int, level int) bool { return level >= r[0] && level <= r[1] }

// styleKey returns the form a \t switch's style name is matched in: case
// and spaces dropped, so that a name matches a style's name or its id,
// which Word makes of the name the style had in the language it was made
// in without its spaces.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/custom-styles-TOC-comma.docx: \t names
//     "Intensives Zitat", the style of id IntensivesZitat and name
//     "Intense Quote", whose paragraph Word lists at the level given.
func styleKey(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), ""))
}

// styleLevels reads \t's list of style names and levels, separated by
// commas or semicolons as the document's list separator is (17.16.5.68):
// a name whose level is missing or not a number takes level 1.
func styleLevels(v string) map[string]int {
	parts := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' })
	out := map[string]int{}
	for i := 0; i < len(parts); i++ {
		name := styleKey(parts[i])
		level := 1
		if i+1 < len(parts) {
			if lv, err := intconv.Atoi(strings.TrimSpace(parts[i+1])); err == nil {
				level, i = max(1, min(lv, 9)), i+1
			}
		}
		if name != "" {
			out[name] = level
		}
	}
	return out
}

// fieldEvent is one thing a paragraph holds in document order that a
// field reads: a field character, an instruction or a run's text, and
// the index of the paragraph's child that holds it.
type fieldEvent struct {
	kind byte // 'b' begin, 's' separate, 'e' end, 'i' instruction, 't' text
	text string
	top  int
}

// paraEvents returns the field events of the paragraph p, a simple field
// read as a complex one.
func paraEvents(p *ooxml.Element) []fieldEvent {
	var out []fieldEvent
	var walk func(e *ooxml.Element, top, depth int)
	walk = func(e *ooxml.Element, top, depth int) {
		if depth > maxNesting {
			return
		}
		for _, k := range e.Kids() {
			switch {
			case k.Is(w, "fldChar"):
				switch attrOr(k, "fldCharType") {
				case "begin":
					out = append(out, fieldEvent{kind: 'b', top: top})
				case "separate":
					out = append(out, fieldEvent{kind: 's', top: top})
				case "end":
					out = append(out, fieldEvent{kind: 'e', top: top})
				}
			case k.Is(w, "instrText"):
				out = append(out, fieldEvent{kind: 'i', text: k.Text, top: top})
			case k.Is(w, "t"):
				out = append(out, fieldEvent{kind: 't', text: k.Text, top: top})
			case k.Is(w, "tab"):
				out = append(out, fieldEvent{kind: 't', text: "\t", top: top})
			case k.Is(w, "fldSimple"):
				out = append(out, fieldEvent{kind: 'b', top: top}, fieldEvent{kind: 'i', text: attrOr(k, "instr"), top: top}, fieldEvent{kind: 's', top: top})
				walk(k, top, depth+1)
				out = append(out, fieldEvent{kind: 'e', top: top})
			case k.Is(w, "del"), k.Is(w, "moveFrom"), k.Is(w, "pPr"), k.Is(w, "rPr"), k.Is(w, "drawing"), k.Is(w, "pict"), k.Is(w, "object"):
			default:
				walk(k, top, depth+1)
			}
		}
	}
	for i, k := range p.Kids() {
		walk(&ooxml.Element{Children: []*ooxml.Element{k}}, i, 0)
	}
	return out
}

// readField is a field met among a paragraph's events: its instruction,
// the result read so far, and the child its begin character stands in.
type readField struct {
	instr, result strings.Builder
	sep           bool
	top           int
	// para is the paragraph the field begins in.
	para *ooxml.Element
}

// scanTOCs reads the TOC fields of the body before it is built: what
// their \t, \c, \a and \b switches ask of the paragraphs, and the
// paragraphs whose TOC field ends in the body. It leaves d.toc nil when
// the body holds no such field, so nothing more of the update runs. A
// field that never ends keeps its stored result: the update rebuilds no
// table that would swallow the rest of the document.
func (d *document) scanTOCs(body *ooxml.Element) {
	t := &tocs{styles: map[string]bool{}, seqs: map[string]bool{}, marks: map[string]bool{}, closed: map[*ooxml.Element]bool{}}
	var stack []*readField
	steps := 0
	var visit func(e, para *ooxml.Element, depth int)
	visit = func(e, para *ooxml.Element, depth int) {
		if depth > ooxml.MaxDepth || steps > ooxml.MaxElements {
			return
		}
		for _, k := range e.Kids() {
			steps++
			switch {
			case k.Is(w, "p"):
				visit(k, k, depth+1)
			case k.Is(w, "fldChar"):
				switch attrOr(k, "fldCharType") {
				case "begin":
					if len(stack) < maxOpenFields {
						stack = append(stack, &readField{para: para})
					}
				case "separate", "end":
					if len(stack) == 0 {
						continue
					}
					f := stack[len(stack)-1]
					f.sep = true
					if attrOr(k, "fldCharType") == "end" {
						stack = stack[:len(stack)-1]
						if t.note(f.instr.String()) {
							t.closed[f.para] = true
						}
					}
				}
			case k.Is(w, "instrText"):
				if len(stack) > 0 {
					if f := stack[len(stack)-1]; !f.sep && f.instr.Len() < maxInstrBytes {
						f.instr.WriteString(k.Text)
					}
				}
			case k.Is(w, "fldSimple"):
				if t.note(attrOr(k, "instr")) {
					t.closed[para] = true
				}
			default:
				visit(k, para, depth+1)
			}
		}
	}
	visit(body, nil, 0)
	if len(t.closed) > 0 {
		d.toc = t
	}
}

// maxInstrBytes caps the bytes of a field instruction the scan of the
// tables of contents reads. Anti-DoS guard, not spec-mandated: a TOC
// instruction is a line of switches.
const maxInstrBytes = 4096

// note reads the instruction instr into what the tables ask of the
// paragraphs, and reports whether it is a TOC field's.
func (t *tocs) note(instr string) bool {
	args := fieldArgs(instr)
	if len(args) == 0 || !strings.EqualFold(args[0], "TOC") {
		return false
	}
	sw := parseTOC(instr)
	for name := range sw.styles {
		t.styles[name] = true
	}
	if sw.seq != "" {
		t.seqs[strings.ToLower(sw.seq)] = true
	}
	if sw.mark != "" {
		t.marks[sw.mark] = true
	}
	return true
}

// tocHere reports whether the story s is where the update rebuilds a
// table: the body, outside tables, text boxes and notes.
func (d *document) tocHere(s *story) bool {
	return d.toc != nil && !d.toc.filling && d.inBody && s.part == d.main && d.nested == 0 && s.fields == nil && s.note == ""
}

// idByName returns the id of the paragraph style named name, case
// ignored, the lowest id when several are, "" for none.
func (s *styleSheet) idByName(name string) string {
	best := ""
	for id, st := range s.byID {
		if st.typ == "paragraph" && strings.EqualFold(st.name, name) && (best == "" || id < best) {
			best = id
		}
	}
	return best
}

// tocBlock reads the body paragraph p when it belongs to a TOC field's
// stored result, and reports whether it took the paragraph: the
// paragraph a table starts in leaves the text before the field and the
// table's place, the paragraphs of the result are dropped, and the
// paragraph it ends in leaves its text after the field. A field that
// starts in a paragraph carrying a section break keeps its stored result.
func (d *document) tocBlock(s *story, c *cond, p *ooxml.Element, depth int, out *[]blockNode) bool {
	t := d.toc
	ev := paraEvents(p)
	if t.open != nil {
		t.readStored(ev)
		end := -1
		for i, e := range ev {
			switch e.kind {
			case 'b':
				t.depth++
			case 'e':
				t.depth--
				if t.depth == 0 {
					end = i
				}
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			return true
		}
		t.open = nil
		d.addParagraph(s, c, tail(p, ev[end].top), depth, out)
		return true
	}
	if p.Child(w, "pPr").Child(w, "sectPr") != nil {
		return false
	}
	// The outermost fields of the paragraph, to find a TOC among them.
	var stack []*readField
	begin, end, top := -1, -1, -1
	var instr string
	for i, e := range ev {
		switch e.kind {
		case 'b':
			stack = append(stack, &readField{top: e.top})
			if begin >= 0 {
				t.depth++
			}
		case 'i':
			if len(stack) > 0 && !stack[len(stack)-1].sep && stack[len(stack)-1].instr.Len() < maxInstrBytes {
				stack[len(stack)-1].instr.WriteString(e.text)
			}
		case 's':
			if len(stack) > 0 {
				f := stack[len(stack)-1]
				f.sep = true
				if begin < 0 && len(stack) == 1 && strings.EqualFold(firstWord(f.instr.String()), "TOC") {
					begin, top, instr, t.depth = i, f.top, f.instr.String(), 1
				}
			}
		case 'e':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			if begin >= 0 && end < 0 {
				t.depth--
				if t.depth == 0 {
					end = i
				}
			}
		}
	}
	if begin < 0 || !t.closed[p] {
		return false
	}
	if len(t.fields) >= maxTOCFields {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the document holds more than %d tables of contents to update; the rest print as stored", maxTOCFields))
		return false
	}
	f := &tocField{sw: parseTOC(instr), s: s, at: tocPlace{linePitch: d.linePitch, gridSpace: d.gridSpace, gridCell: d.gridCell, page: d.page, columned: d.columned, noteSect: d.noteSect, noteSects: d.noteSects}}
	if head := lead(p, top); prints(head) {
		d.addParagraph(s, c, head, depth, out)
	}
	f.ph = &layout.Node{Kind: layout.Element}
	*out = append(*out, blockNode{node: f.ph})
	t.fields = append(t.fields, f)
	t.readStored(ev[begin:])
	if end >= 0 {
		d.addParagraph(s, c, tail(p, ev[end].top), depth, out)
		return true
	}
	t.open = f
	return true
}

// addParagraph builds the paragraph p into out.
func (d *document) addParagraph(s *story, c *cond, p *ooxml.Element, depth int, out *[]blockNode) {
	for _, b := range d.paragraph(s, c, p, depth) {
		d.addBlock(out, b)
	}
}

// readStored records the page numbers the PAGEREF fields among ev show.
func (t *tocs) readStored(ev []fieldEvent) {
	var stack []*readField
	for _, e := range ev {
		switch e.kind {
		case 'b':
			stack = append(stack, &readField{})
		case 'i':
			if len(stack) > 0 && !stack[len(stack)-1].sep && stack[len(stack)-1].instr.Len() < maxInstrBytes {
				stack[len(stack)-1].instr.WriteString(e.text)
			}
		case 's':
			if len(stack) > 0 {
				stack[len(stack)-1].sep = true
			}
		case 't':
			if len(stack) > 0 && stack[len(stack)-1].sep && stack[len(stack)-1].result.Len() < maxInstrBytes {
				stack[len(stack)-1].result.WriteString(e.text)
			}
		case 'e':
			if len(stack) == 0 {
				continue
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			args := fieldArgs(f.instr.String())
			if len(args) >= 2 && strings.EqualFold(args[0], "PAGEREF") && len(t.stored) < office.MaxIndexEntries {
				if t.stored == nil {
					t.stored = map[string]string{}
				}
				t.stored[args[1]] = strings.TrimSpace(f.result.String())
			}
		}
	}
}

// lead returns a copy of the paragraph p that holds its properties and
// the children before its child top.
func lead(p *ooxml.Element, top int) *ooxml.Element {
	kids := p.Kids()
	return &ooxml.Element{Space: p.Space, Local: p.Local, Attrs: p.Attrs, Children: kids[:min(top, len(kids))]}
}

// tail returns a copy of the paragraph p that holds its properties and
// its children from top on, the run at top from its field character on:
// the paragraph a table's field ends in, whose mark and text after the
// field stay. The end character it keeps closes no field.
func tail(p *ooxml.Element, top int) *ooxml.Element {
	kids := p.Kids()
	out := &ooxml.Element{Space: p.Space, Local: p.Local, Attrs: p.Attrs}
	if pr := p.Child(w, "pPr"); pr != nil {
		out.Children = append(out.Children, pr)
	}
	if top >= len(kids) {
		return out
	}
	r := kids[top]
	if r.Is(w, "r") {
		cut := &ooxml.Element{Space: r.Space, Local: r.Local, Attrs: r.Attrs}
		keep := false
		for _, k := range r.Children {
			switch {
			case k.Is(w, "rPr"):
				cut.Children = append(cut.Children, k)
			case k.Is(w, "fldChar") && attrOr(k, "fldCharType") == "end":
				keep = true
				cut.Children = append(cut.Children, k)
			case keep:
				cut.Children = append(cut.Children, k)
			}
		}
		out.Children = append(out.Children, cut)
	}
	out.Children = append(out.Children, kids[top+1:]...)
	return out
}

// prints reports whether the paragraph p holds anything a page shows
// beyond its mark: text, a tab, a break, a symbol or a drawing.
func prints(p *ooxml.Element) bool {
	found := false
	var walk func(e *ooxml.Element, depth int)
	walk = func(e *ooxml.Element, depth int) {
		if depth > maxNesting || found {
			return
		}
		for _, k := range e.Kids() {
			switch {
			case k.Is(w, "t"):
				found = found || k.Text != ""
			case k.Is(w, "tab"), k.Is(w, "br"), k.Is(w, "sym"), k.Is(w, "drawing"), k.Is(w, "pict"), k.Is(w, "object"):
				found = true
			case k.Is(w, "pPr"), k.Is(w, "rPr"), k.Is(w, "instrText"), k.Is(w, "del"):
			default:
				walk(k, depth+1)
			}
		}
	}
	walk(p, 0)
	return found
}

// recordTOCSource records the body paragraph p, built as n, of resolved
// properties rp and own properties own, as a paragraph an entry may come
// from when it is one: it has an outline level, a style a \t switch
// names, a SEQ field of an identifier \c or \a names, or a TC field. It
// counts the paragraph, and the bookmarks \b names that start or end in
// it.
func (d *document) recordTOCSource(s *story, n *layout.Node, rp resolvedPara, own *paraProps, p *ooxml.Element) {
	t := d.toc
	if t == nil || t.filling || !d.inBody || s.part != d.main || d.nested != d.inCell || s.fields != nil {
		return
	}
	t.order++
	if len(t.marks) > 0 {
		d.readMarks(p)
	}
	src := tocSource{node: n, p: p, order: t.order}
	if st, ok := d.styles.byID[rp.styleID]; ok {
		src.style, src.id = styleKey(st.name), styleKey(st.id)
	}
	sp, _ := d.styles.paraStyle(rp.styleID)
	if sp.outline != nil && *sp.outline < 9 {
		src.styleLevel = *sp.outline + 1
	}
	if own.outline != nil && *own.outline < 9 {
		src.ownLevel = *own.outline + 1
	}
	d.readSeqs(p, &src)
	if src.styleLevel == 0 && src.ownLevel == 0 && !t.styles[src.style] && !t.styles[src.id] && len(src.seqs) == 0 && len(src.tcs) == 0 {
		return
	}
	if len(t.sources) >= office.MaxIndexEntries {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the tables of contents take entries from %d paragraphs; the rest are left out", office.MaxIndexEntries))
		return
	}
	t.sources = append(t.sources, src)
}

// readMarks records where the bookmarks \b names start and end, in
// paragraph order: from the paragraph its start is in to the one its end,
// matched by id (17.13.6.2), is in.
func (d *document) readMarks(p *ooxml.Element) {
	t := d.toc
	if t.from == nil {
		t.from, t.to, t.markIDs = map[string]int{}, map[string]int{}, map[string]string{}
	}
	var walk func(e *ooxml.Element, depth int)
	walk = func(e *ooxml.Element, depth int) {
		if depth > maxNesting {
			return
		}
		for _, k := range e.Kids() {
			switch {
			case k.Is(w, "bookmarkStart"):
				if name := attrOr(k, "name"); t.marks[name] {
					if _, ok := t.from[name]; !ok {
						t.from[name] = t.order
						t.to[name] = t.order
						t.markIDs[attrOr(k, "id")] = name
					}
				}
			case k.Is(w, "bookmarkEnd"):
				if name, ok := t.markIDs[attrOr(k, "id")]; ok {
					t.to[name] = t.order
					delete(t.markIDs, attrOr(k, "id"))
				}
			default:
				walk(k, depth+1)
			}
		}
	}
	walk(p, 0)
}

// readSeqs records the SEQ fields of the identifiers the tables list, with
// the caption's text after each, and the TC fields of the paragraph p.
func (d *document) readSeqs(p *ooxml.Element, src *tocSource) {
	var stack []*readField
	// after gathers the paragraph's text after its last SEQ field.
	var after *strings.Builder
	for _, e := range paraEvents(p) {
		switch e.kind {
		case 'b':
			stack = append(stack, &readField{})
		case 'i':
			if len(stack) > 0 && !stack[len(stack)-1].sep && stack[len(stack)-1].instr.Len() < maxInstrBytes {
				stack[len(stack)-1].instr.WriteString(e.text)
			}
		case 's':
			if len(stack) > 0 {
				stack[len(stack)-1].sep = true
			}
		case 't':
			if after != nil && len(stack) == 0 && after.Len() < 4*maxOutlineTitleRunes {
				after.WriteString(e.text)
				src.seqs[len(src.seqs)-1].after = after.String()
			}
		case 'e':
			if len(stack) == 0 {
				continue
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			args := fieldArgs(f.instr.String())
			if len(args) == 0 {
				continue
			}
			switch strings.ToUpper(args[0]) {
			case "SEQ":
				if len(args) >= 2 && d.toc.seqs[strings.ToLower(args[1])] && len(src.seqs) < maxOpenFields {
					src.seqs = append(src.seqs, tocSeq{id: strings.ToLower(args[1])})
					after = &strings.Builder{}
				}
			case "TC":
				if len(src.tcs) < maxOpenFields {
					src.tcs = append(src.tcs, readTC(args))
				}
			}
		}
	}
}

// readTC reads a TC field's arguments: its text, \f type ("C" when none
// is given), \l level (1 when none) and \n.
func readTC(args []string) tocTC {
	tc := tocTC{typ: "c", level: 1}
	if len(args) > 1 && !strings.HasPrefix(args[1], `\`) {
		tc.text = args[1]
	}
	for i := 1; i < len(args); i++ {
		next := ""
		if i+1 < len(args) {
			next = args[i+1]
		}
		switch strings.ToLower(args[i]) {
		case `\f`:
			tc.typ = strings.ToLower(next)
		case `\l`:
			if lv, err := intconv.Atoi(next); err == nil {
				tc.level = max(1, min(lv, 9))
			}
		case `\n`:
			tc.noPage = true
		}
	}
	return tc
}

// tocItem is an entry an updated table lists: its level, text, the
// source node it points at, and whether it shows a page number.
type tocItem struct {
	level  int
	text   string
	target *layout.Node
	noPage bool
	// label is the list label of the entry's source, "" for none; runs
	// are the runs of its text, nil for text alone.
	label string
	runs  []*ooxml.Element
}

// items returns the entries of the table f from the sources, in
// document order (17.16.5.68): with \c or \a, the captions of its
// sequence; else the paragraphs of the outline levels \o takes from
// their styles and \u from their own properties, those of the styles \t
// names, and with \f or \l the TC fields of its type and levels, all
// within \b's bookmark.
func (d *document) items(f *tocField) []tocItem {
	t, sw := d.toc, f.sw
	var out []tocItem
	from, to := 0, -1
	if sw.mark != "" {
		var ok bool
		if from, ok = t.from[sw.mark]; !ok {
			return nil
		}
		to = t.to[sw.mark]
	}
	for _, src := range t.sources {
		if to >= 0 && (src.order < from || src.order > to) {
			continue
		}
		if sw.seq != "" {
			for _, sq := range src.seqs {
				if sq.id != strings.ToLower(sw.seq) {
					continue
				}
				text := d.entryText(src.node, sw)
				if sw.bare {
					text = strings.TrimSpace(strings.TrimLeft(sq.after, " :.-\u2013\u2014\t"))
				}
				out = append(out, tocItem{level: 1, text: text, target: src.node})
			}
			continue
		}
		level := 0
		switch {
		case sw.styles[src.style] > 0:
			level = sw.styles[src.style]
		case sw.styles[src.id] > 0:
			level = sw.styles[src.id]
		case src.ownLevel > 0 && sw.own && (!sw.hasOutline || in(sw.outline, src.ownLevel)):
			level = src.ownLevel
		case src.ownLevel == 0 && src.styleLevel > 0 && sw.hasOutline && in(sw.outline, src.styleLevel):
			level = src.styleLevel
		}
		if level > 0 {
			// A paragraph that shows no text makes no entry.
			if text := d.entryText(src.node, sw); strings.TrimSpace(text) != "" {
				out = append(out, tocItem{level: level, text: text, label: label(src.node), target: src.node, runs: d.sourceRuns(src, sw)})
			}
		}
		if !sw.tc {
			continue
		}
		for _, tc := range src.tcs {
			if sw.tcType != "" && tc.typ != strings.ToLower(sw.tcType) || !in(sw.tcLevels, tc.level) {
				continue
			}
			if tc.text != "" {
				out = append(out, tocItem{level: tc.level, text: tc.text, target: src.node, noPage: tc.noPage})
			}
		}
	}
	return out
}

// entryText returns the text an entry shows of the paragraph n, its list
// label aside, as the switches keep
// its tabs and line breaks, spaces otherwise.
func (d *document) entryText(n *layout.Node, sw tocSwitches) string {
	var b strings.Builder
	text := rawText(&layout.Node{Kind: layout.Element, Children: n.Children})
	if !sw.tabs {
		text = strings.ReplaceAll(text, "\t", " ")
	}
	if !sw.breaks {
		text = strings.ReplaceAll(text, "\n", " ")
	}
	b.WriteString(strings.TrimSpace(text))
	s := b.String()
	if len(s) > 4*maxOutlineTitleRunes {
		s = nodeTitle(n, false)
	}
	return s
}

// label returns the list label the paragraph n draws and the separator
// after it, a tab, a space or nothing (17.9.29 suff), "" for none.
func label(n *layout.Node) string {
	if n.Marker == nil {
		return ""
	}
	raw := rawText(n.Marker)
	if n.Style.ListStylePosition == css.Outside {
		// A label over a hanging indent is followed by its tab.
		return strings.TrimRight(raw, " \t") + "\t"
	}
	return raw
}

// sourceRuns returns the runs an entry of the paragraph src shows of its
// text, its list label aside: a copy of each run with the run's own
// properties, as Word keeps the direct character formatting of a heading
// in its entry, field results included and field codes, deleted text,
// notes and drawings left out; tabs and line breaks print as spaces
// unless the switches keep them. Leading and trailing spaces are
// dropped. An entry holds at most four times [maxOutlineTitleRunes]
// bytes of text and as many runs, a text cut at a character boundary,
// since every table rebuilt copies it.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/FDO77715.docx: the stored entries Word
//     wrote for headings whose runs are smallCaps carry smallCaps, and
//     Word prints them in small capitals; the paragraph style's bold,
//     size and underline do not pass to the entry.
func (d *document) sourceRuns(src tocSource, sw tocSwitches) []*ooxml.Element {
	var out []*ooxml.Element
	size, limit := 0, 4*maxOutlineTitleRunes
	full := func() bool { return size > limit || len(out) >= limit }
	// instr counts the fields whose codes are being read.
	var fields []bool
	inCode := func() bool {
		for _, code := range fields {
			if code {
				return true
			}
		}
		return false
	}
	add := func(rpr *ooxml.Element, kid *ooxml.Element) {
		r := wEl("r", nil)
		if rpr != nil {
			r.Children = append(r.Children, rpr)
		}
		r.Children = append(r.Children, kid)
		out = append(out, r)
	}
	var walk func(e *ooxml.Element, depth int)
	walk = func(e *ooxml.Element, depth int) {
		if depth > maxNesting {
			return
		}
		for _, k := range e.Kids() {
			if full() {
				return
			}
			switch {
			case k.Is(w, "r"):
				rpr := k.Child(w, "rPr")
				for _, c := range k.Kids() {
					if full() {
						return
					}
					switch {
					case c.Is(w, "fldChar"):
						switch attrOr(c, "fldCharType") {
						case "begin":
							if len(fields) < maxOpenFields {
								fields = append(fields, true)
							}
						case "separate":
							if len(fields) > 0 {
								fields[len(fields)-1] = false
							}
						case "end":
							if len(fields) > 0 {
								fields = fields[:len(fields)-1]
							}
						}
					case inCode():
					case c.Is(w, "t"):
						t := wEl("t", []xml.Attr{{Name: xml.Name{Space: xmlNS, Local: "space"}, Value: "preserve"}})
						t.Text = cutBytes(c.Text, limit-size)
						size += len(c.Text)
						add(rpr, t)
					case c.Is(w, "tab") && sw.tabs, c.Is(w, "br") && sw.breaks:
						add(rpr, wEl(c.Local, nil))
					case c.Is(w, "tab"), c.Is(w, "br"), c.Is(w, "cr"):
						t := wEl("t", []xml.Attr{{Name: xml.Name{Space: xmlNS, Local: "space"}, Value: "preserve"}})
						t.Text = " "
						add(rpr, t)
					case c.Is(w, "sym"), c.Is(w, "noBreakHyphen"), c.Is(w, "softHyphen"):
						add(rpr, c)
					}
				}
			case k.Is(w, "hyperlink"), k.Is(w, "smartTag"), k.Is(w, "ins"), k.Is(w, "moveTo"), k.Is(w, "customXml"), k.Is(w, "fldSimple"), k.Is(w, "dir"), k.Is(w, "bdo"):
				walk(k, depth+1)
			case k.Is(w, "sdt"):
				walk(k.Child(w, "sdtContent"), depth+1)
			}
		}
	}
	walk(src.p, 0)
	trimRuns(out)
	return out
}

// cutBytes returns s cut to at most n bytes at a character boundary.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	n = max(n, 0)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// trimRuns drops the spaces that start the first text and end the last
// text of runs.
func trimRuns(runs []*ooxml.Element) {
	for _, r := range runs {
		if t := r.Child(w, "t"); t != nil {
			t.Text = strings.TrimLeft(t.Text, " ")
			if t.Text != "" {
				break
			}
		}
	}
	for i := len(runs) - 1; i >= 0; i-- {
		if t := runs[i].Child(w, "t"); t != nil {
			t.Text = strings.TrimRight(t.Text, " ")
			if t.Text != "" {
				break
			}
		}
	}
}

// rawText returns the text n's subtree draws, its tabs and line breaks
// kept, notes and anchored drawings left out, at most four times
// [maxOutlineTitleRunes] bytes.
func rawText(n *layout.Node) string {
	var b strings.Builder
	stack := []*layout.Node{n}
	for len(stack) > 0 && b.Len() < 4*maxOutlineTitleRunes {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch cur.Kind {
		case layout.Text:
			b.WriteString(cur.Text)
		case layout.LineBreak:
			b.WriteByte('\n')
		case layout.Replaced:
			// A picture in a heading gives its entry no text.
		case layout.Element:
			if cur.Footnote != nil || cur != n && cur.Style != nil && (cur.Style.Float != css.FloatNone || cur.Style.Position == css.Absolute) {
				continue
			}
			for i := len(cur.Children) - 1; i >= 0; i-- {
				stack = append(stack, cur.Children[i])
			}
		}
	}
	return strings.NewReplacer("\u200b", "", "\u00a0", " ").Replace(b.String())
}

// fillTOCs builds the entries of every table into the body sections secs
// in place of its block, each in the section state it stands in. Each
// entry is a paragraph of the style "toc n" of its level, or "table of
// figures" for captions, holding its text, a right tab with a dot leader
// at the column's end, or \p's separator, and its page number, linked to
// its source under \h. Its number is the one the stored table showed for
// the source's bookmark until the layout gives one.
func (d *document) fillTOCs(secs []*section) {
	t := d.toc
	if t == nil || len(t.fields) == 0 {
		return
	}
	t.filling = true
	saved := tocPlace{linePitch: d.linePitch, gridSpace: d.gridSpace, gridCell: d.gridCell, page: d.page, columned: d.columned, noteSect: d.noteSect, noteSects: d.noteSects}
	inBody, refs := d.inBody, d.refs
	// The entries are no running heads.
	d.inBody, d.refs = true, nil
	for _, f := range t.fields {
		d.linePitch, d.page, d.columned, d.noteSect, d.noteSects = f.at.linePitch, f.at.page, f.at.columned, f.at.noteSect, f.at.noteSects
		d.gridSpace, d.gridCell = f.at.gridSpace, f.at.gridCell
		// The entries take nothing of where the body's story ended: no
		// break deferred to the next paragraph, no field left open.
		st := *f.s
		f.s.breakNext, f.s.breakColumn, f.s.stray, f.s.open = false, false, nil, nil
		var blocks []blockNode
		for _, it := range d.items(f) {
			// An entry is the unit between two checks of the context: it
			// may copy a long heading.
			if err := d.ctx.Err(); err != nil {
				d.stop(err)
				break
			}
			if t.entries >= office.MaxIndexEntries {
				d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the tables of contents hold more than %d entries; the rest are left out", office.MaxIndexEntries))
				break
			}
			t.entries++
			if it.target.ID == "" {
				it.target.ID = d.newID("toc")
			}
			p, showsPage := d.entryParagraph(f, it)
			// The entries' markup is held as the document's is.
			if err := limits.BudgetFrom(d.ctx).ChargeUnits(countElements(p), limits.XMLElementCost, "XML trees"); err != nil {
				d.stop(err)
				break
			}
			n := len(blocks)
			for _, b := range d.paragraph(f.s, nil, p, 1) {
				d.addBlock(&blocks, b)
			}
			e := tocEntry{target: it.target}
			if showsPage && len(blocks) > n {
				e.page = lastText(blocks[len(blocks)-1].node)
			}
			f.built = append(f.built, e)
		}
		*f.s = st
		splice(secs, f.ph, blocks)
	}
	d.linePitch, d.page, d.columned, d.noteSect, d.noteSects = saved.linePitch, saved.page, saved.columned, saved.noteSect, saved.noteSects
	d.gridSpace, d.gridCell = saved.gridSpace, saved.gridCell
	d.inBody, d.refs = inBody, refs
	t.filling = false
}

// countElements returns the elements of e's tree, a text's bytes counted
// as elements of [limits.XMLElementCost] bytes each.
func countElements(e *ooxml.Element) int64 {
	n := int64(0)
	stack := []*ooxml.Element{e}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n += 1 + int64(len(cur.Text))/limits.XMLElementCost
		stack = append(stack, cur.Children...)
	}
	return n
}

// splice replaces the block ph among the blocks of secs by blocks.
func splice(secs []*section, ph *layout.Node, blocks []blockNode) {
	for _, s := range secs {
		for i, b := range s.blocks {
			if b.node == ph {
				s.blocks = append(s.blocks[:i], append(blocks, s.blocks[i+1:]...)...)
				return
			}
		}
	}
}

// lastText returns the last text node of n's subtree, nil for none.
func lastText(n *layout.Node) *layout.Node {
	var last *layout.Node
	stack := []*layout.Node{n}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.Kind == layout.Text {
			last = cur
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			stack = append(stack, cur.Children[i])
		}
	}
	return last
}

// wAttr returns the attribute w:local of value v.
func wAttr(local, v string) xml.Attr {
	return xml.Attr{Name: xml.Name{Space: w, Local: local}, Value: v}
}

// wEl returns the element w:local of attrs and children.
func wEl(local string, attrs []xml.Attr, kids ...*ooxml.Element) *ooxml.Element {
	return &ooxml.Element{Space: w, Local: local, Attrs: attrs, Children: kids}
}

// entryRuns returns the runs that write s: its tabs as w:tab, its line
// breaks as w:br.
func entryRuns(s string) []*ooxml.Element {
	var out []*ooxml.Element
	for len(s) > 0 {
		i := strings.IndexAny(s, "\t\n")
		if i < 0 {
			i = len(s)
		}
		if i > 0 {
			t := wEl("t", []xml.Attr{{Name: xml.Name{Space: xmlNS, Local: "space"}, Value: "preserve"}})
			t.Text = s[:i]
			out = append(out, wEl("r", nil, t))
		}
		if i < len(s) {
			if s[i] == '\t' {
				out = append(out, wEl("r", nil, wEl("tab", nil)))
			} else {
				out = append(out, wEl("r", nil, wEl("br", nil)))
			}
			i++
		}
		s = s[i:]
	}
	return out
}

// entryParagraph returns the w:p of the entry it of the table f, and
// whether it shows a page number. An entry whose style sets no right tab
// stop gets one of its own for its page number.
//
// # Corpus evidence
//
//   - litho/docx fields-toc, libreoffice/docx ooxmlexport/fdo77129.docx:
//     the entries Word wrote on Letter paper of 1-inch margins, a text
//     width of 9360 twips, carry a right tab with a dot leader at 9350;
//     ooxmlexport/TOC_field_f.docx on A4, 9026 twips wide, at 9016.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/footer_header/
//     Business_Plan_for_a_Startup_Business_July.docx: Word wrote the
//     entries of headings numbered "I." and a tab as "I.", a tab and the
//     text, under a "toc 1" style of left stops at 600 and 720 twips and
//     a right stop, and no tab stop of their own.
//   - openxmlsdk/docx v2FxTestFiles/wordprocessing/bookmark/bookmark.docx:
//     Word wrote the entries of headings numbered "26.1" and a space as
//     "26.1", a space and the text.
//   - probe, docx: gotenberg/gotenberg:9.10.3 with updateIndexes prints
//     the entries of headings numbered "1" and "2.1", under "toc n"
//     styles of a right stop alone, as "1 Executive summary" and "2.1
//     Revenue": the number and a space.
func (d *document) entryParagraph(f *tocField, it tocItem) (*ooxml.Element, bool) {
	sw := f.sw
	style := "toc " + strconv.Itoa(it.level)
	if sw.captions {
		style = "table of figures"
	}
	ppr := wEl("pPr", nil)
	id := d.styles.idByName(style)
	sp, _ := d.styles.paraStyle(id)
	var right, left bool
	for _, t := range sp.tabs {
		if !t.clear {
			right = right || t.stop.Align == css.TabRight
			left = left || t.stop.Align != css.TabRight
		}
	}
	if id != "" {
		ppr.Children = append(ppr.Children, wEl("pStyle", []xml.Attr{wAttr("val", id)}))
	} else if !sw.captions {
		// Word's built-in "toc n" style: 11 points more indent a level
		// and 5 points after.
		ppr.Children = append(ppr.Children,
			wEl("spacing", []xml.Attr{wAttr("after", "100")}),
			wEl("ind", []xml.Attr{wAttr("left", strconv.Itoa(220*(it.level-1)))}))
	}
	showsPage := !it.noPage && (sw.noPages == [2]int{} || !in(sw.noPages, it.level))
	if showsPage && sw.sep == "" && !right && f.at.page != nil {
		// Word sets the page number at a right tab of the entry's own,
		// with a dot leader, 10 twips short of the column's end.
		pos := intconv.Clamp(int64(f.at.page.columnWidth()*20) - 10)
		ppr.Children = append(ppr.Children, wEl("tabs", nil, wEl("tab", []xml.Attr{wAttr("val", "right"), wAttr("leader", "dot"), wAttr("pos", strconv.Itoa(pos))})))
	}
	kids := it.runs
	if kids == nil {
		kids = entryRuns(it.text)
	}
	if lbl := it.label; lbl != "" {
		// Word keeps the label's separator. A tab where the entry's style
		// has no stop for the text would reach the page number's: a space
		// parts them, as LibreOffice prints the entry.
		if cut, ok := strings.CutSuffix(lbl, "\t"); ok && !left {
			lbl = cut + " "
		}
		kids = append(entryRuns(lbl), kids...)
	}
	if showsPage {
		sep := "\t"
		if sw.sep != "" {
			sep = sw.sep
		}
		kids = append(kids, entryRuns(sep)...)
		page := d.toc.stored[it.target.ID]
		if page == "" {
			page = "0"
		}
		kids = append(kids, entryRuns(page)...)
	}
	p := wEl("p", nil, ppr)
	if sw.link {
		p.Children = append(p.Children, wEl("hyperlink", []xml.Attr{wAttr("anchor", it.target.ID)}, kids...))
	} else {
		p.Children = append(p.Children, kids...)
	}
	return p, showsPage
}

// updateTOCPages writes each entry's page number from the layout res:
// the number the page its source landed on shows, in the page number
// format of its section (17.16.5.45 PAGEREF), and reports whether any
// changed.
func (d *document) updateTOCPages(pg *pages, res *layout.Result) bool {
	if d.toc == nil {
		return false
	}
	changed := false
	for _, f := range d.toc.fields {
		for _, e := range f.built {
			if e.page == nil {
				continue
			}
			v := ""
			if dest, ok := res.Anchors[e.target.ID]; ok && dest.Page >= 1 && dest.Page <= len(res.Pages) {
				s, number := pg.numbering(dest.Page, len(res.Pages))
				v = fieldNumber(number, pageFormat(s.pageFormat), nil)
			}
			if e.page.Text != v {
				e.page.Text, changed = v, true
			}
		}
	}
	return changed
}
