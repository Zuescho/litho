package docx

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// noteMark numbers the next footnote, when foot is set, or endnote, and
// returns its mark: its number in the format of the note properties
// (17.11.17 numFmt: decimal for footnotes, lowerRoman for endnotes by
// default), from numStart (17.11.20) on, counted again from it in each
// section under numRestart eachSect (17.11.19). The properties of the
// call's section override the document's (17.11.12, 17.11.5).
//
// # Corpus evidence
//
//   - litho/docx endnotes: Word numbers the endnotes of a section of
//     upperRoman I and II, the next of a section of decimal from 4 as 6,
//     its count going on, and those of a section restarting each section
//     in lowerLetter a and b.
func (d *document) noteMark(foot bool) string {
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
	return formatNumber(*count+start-1, format)
}

// noteCall builds a footnote or endnote reference (17.11.14, 17.11.7): the
// call with the note's number, and the note's body, laid out in the
// footnote area of the call's page for a footnote, at the end of the
// document for an endnote. A customMarkFollows reference draws no number:
// the text after it is the mark.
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
	mark := ""
	if custom := hasAttr(c, "customMarkFollows") && ooxml.OnOff(attrOr(c, "customMarkFollows"), true); !custom {
		mark = d.noteMark(foot)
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
	if foot {
		call.Footnote = noteBody
	} else {
		d.endnoteBodies = append(d.endnoteBodies, noteBody)
	}
	if len(call.Children) == 0 && !foot {
		return
	}
	sink.add(call)
}
