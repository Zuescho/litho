package docx

import (
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// noteMark numbers the next footnote, when foot is set, or endnote, and
// returns its mark: its number in the format of the note properties
// (17.11.17 numFmt: decimal for footnotes, lowerRoman for endnotes by
// default), from numStart (17.11.20) on, counted again from it in each
// section under numRestart eachSect (17.11.19). The properties of the
// call's section override the document's (17.11.12, 17.11.5). A footnote
// numbered on each page (numRestart eachPage) also returns how it is
// renumbered once its page is known, nil for any other note.
//
// # Corpus evidence
//
//   - litho/docx endnotes: Word numbers the endnotes of a section of
//     upperRoman I and II, the next of a section of decimal from 4 as 6,
//     its count going on, and those of a section restarting each section
//     in lowerLetter a and b.
func (d *document) noteMark(foot bool) (string, *pageNote) {
	name, format := "endnotePr", "lowerRoman"
	doc := d.settings.endnotePr
	if foot {
		name, format, doc = "footnotePr", "decimal", d.settings.footnotePr
	}
	prop := func(local string) string {
		if v, ok := d.noteSect.Child(w, name).Child(w, local).Attr("val"); ok {
			return v
		}
		v, _ := doc.Child(w, local).Attr("val")
		return v
	}
	if f := prop("numFmt"); f != "" {
		format = f
	}
	start := 1
	if v, ok := ooxml.Int(prop("numStart")); ok {
		start = max(1, min(v, intconv.MaxCountStart))
	}
	count, sect := &d.endnoteNumber, &d.endSect
	if foot {
		count, sect = &d.footnoteNumber, &d.footSect
	}
	if prop("numRestart") == "eachSect" && *sect != d.noteSects {
		*count = 0
	}
	*sect = d.noteSects
	*count++
	var pn *pageNote
	if foot && prop("numRestart") == "eachPage" {
		pn = &pageNote{format: format, start: start}
	}
	return formatNumber(*count+start-1, format), pn
}

// pageNote is a footnote numbered on each page (17.11.19 numRestart
// eachPage): its call's ID, the text nodes that draw its number, its
// number format and start.
type pageNote struct {
	call   string
	texts  []*layout.Node
	format string
	start  int
}

// maxNotePasses caps the layouts that renumber the footnotes numbered on
// each page. Anti-DoS guard, not spec-mandated: a number set once its
// page is known changes a line's width by a digit, which moves a call to
// another page rarely; a second layout settles it.
const maxNotePasses = 2

// renumberNotes numbers the footnotes numbered on each page from where
// their calls landed, anchors the layout's: the notes whose calls share a
// page count from their start on that page, in document order. It reports
// whether a number changed, which calls for another layout.
//
// # Corpus evidence
//
//   - litho/docx footnotes-formats-sections: Word numbers the three notes
//     of a page of a section restarting on each page in chicago *, † and
//     ‡, the count of the notes before them set aside.
func (d *document) renumberNotes(anchors map[string]typeset.Dest) bool {
	changed := false
	page, k := -1, 0
	for _, pn := range d.pageNotes {
		dest, ok := anchors[pn.call]
		if !ok {
			continue
		}
		if dest.Page != page {
			page, k = dest.Page, 0
		}
		k++
		mark := formatNumber(k+pn.start-1, pn.format)
		for _, t := range pn.texts {
			if t.Text != mark {
				t.Text, changed = mark, true
			}
		}
	}
	return changed
}

// maxNoteBuilds caps the references to one note, each of which builds
// and lays out the note's body again. Anti-DoS guard, not spec-mandated:
// Word gives each reference a note of its own (ECMA-376 Part 1, 17.11.14),
// so a note referenced more often than this repeats its body to multiply
// the text the document lays out.
const maxNoteBuilds = 16

// noteCall builds a footnote or endnote reference (17.11.14, 17.11.7): the
// call with the note's number, and the note's body, laid out in the
// footnote area of the call's page for a footnote, at the end of the
// document for an endnote. A customMarkFollows reference draws no number:
// the text after it is the mark, which its Link holds.
func (d *document) noteCall(s *story, c *ooxml.Element, st *css.Style, sink *inlineSink) {
	foot := c.Local == "footnoteReference"
	notes, part := d.endnotes, d.endnotesPart
	if foot {
		notes, part = d.footnotes, d.footnotesPart
	}
	body := notes[attrOr(c, "id")]
	if body == nil || s.note != "" {
		return
	}
	if d.noteBuilds[body] >= maxNoteBuilds {
		d.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("references past the %dth to one note were left out", maxNoteBuilds))
		return
	}
	if d.noteBuilds == nil {
		d.noteBuilds = map[*ooxml.Element]int{}
	}
	d.noteBuilds[body]++
	mark := ""
	var pn *pageNote
	if custom := hasAttr(c, "customMarkFollows") && ooxml.OnOff(attrOr(c, "customMarkFollows"), true); !custom {
		mark, pn = d.noteMark(foot)
	}
	callID, bodyID := d.newID("nc"), d.newID("n")
	ns := &story{part: part, note: mark, noteID: bodyID, noteBack: "#" + callID}
	d.nested++
	restore := d.comments.apart()
	content := d.finish(d.blocks(ns, nil, body, 1), false)
	restore()
	d.nested--
	noteBody := &layout.Node{Kind: layout.Element, Style: d.blockStyle(), Role: "Note", Children: content}
	if !ns.noteRef {
		noteBody.ID = bodyID
	}
	// The call links to its note, and the note's number back to the call,
	// as LibreOffice exports a note.
	// Each link is a Link element, as ISO 14289-1, 7.18.1 asks of every
	// link annotation (ISO 32000-1, 14.8.4.4.2); the note's body hangs
	// from the call's parent, not from the Link.
	call := &layout.Node{Kind: layout.Element, Style: st, ID: callID, Href: "#" + bodyID, Role: "Link"}
	if mark != "" {
		call.Children = []*layout.Node{{Kind: layout.Text, Style: st, Text: mark}}
	}
	if pn != nil {
		pn.call, pn.texts = callID, slices.Concat(ns.noteTexts, call.Children)
		d.pageNotes = append(d.pageNotes, pn)
	}
	if foot {
		call.Footnote = noteBody
	} else {
		d.endnoteBodies = append(d.endnoteBodies, noteBody)
	}
	if mark == "" && !sink.inFrame() {
		// The mark is the text after the reference: it is the Link's
		// text, so that the note follows its mark in reading order.
		sink.markCall = call
		return
	}
	if len(call.Children) == 0 && !foot {
		return
	}
	sink.add(call)
}
