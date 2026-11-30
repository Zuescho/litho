package pptx

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The parts and namespaces of a slide's comments: the comments of
// ECMA-376 Part 1, 19.4 with their authors (19.4.3), PowerPoint 2013's
// threading of them (p15:threadingInfo), and the modern comments of
// PowerPoint 365 with their authors (MS-PPTX CT_CommentList,
// CT_AuthorList).
const (
	relCommentAuthors = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/commentAuthors"
	relModernComments = "http://schemas.microsoft.com/office/2018/10/relationships/comments"
	relModernAuthors  = "http://schemas.microsoft.com/office/2018/10/relationships/authors"
	nsP15             = "http://schemas.microsoft.com/office/powerpoint/2012/main"
	nsP188            = "http://schemas.microsoft.com/office/powerpoint/2018/8/main"
	nsAC              = "http://schemas.microsoft.com/office/drawing/2013/main/command"
)

// The box of a comment's marker on its slide, in points: its top-left
// corner is where the file places the comment, and a reader shows the
// annotation's icon there.
//
// # Corpus evidence
//
//   - probe, pptx: LibreOffice exports each comment of a slide with
//     exportNotes as a Text annotation 23.386 by 14.06 points, the box
//     Impress draws the marker of a comment by "JD" in; a longer author's
//     initials widen it. It places the box's corner at the comment's
//     p:pos read in eighths of a point and rounded to a grid of 44.986
//     points (p:pos 1440 at 179.94, 1000 at 134.96, 240 at 44.99, 160 at
//     0), a rounding PowerPoint does not make.
const (
	markerWidth  = 23.386
	markerHeight = 14.06
)

// eighthPoints is the unit of the p:pos of a comment: PowerPoint reads
// its x and y as ST_EighthPointMeasure where ECMA-376 types them
// ST_Coordinate ([MS-OI29500] 2.1.1137).
const eighthPoints = 8

// slideComments reads the comments of the slide in part, root its
// element, as its annotations write them: the comments part's p:cm (19.4.4
// cm) with its author (19.4.2 cmAuthor), date and text, a comment whose
// p15:parentCm names another a reply to it; and the modern comments'
// p188:cm with their p188:replyLst and status. Each is placed at its
// p:pos, a modern one's from the top-left corner of the shape it is
// anchored to. A comment without text and replies is left out.
func (r *reader) slideComments(part string, root *ooxml.Element) []slides.Comment {
	var out []slides.Comment
	rels, _ := r.pkg.Relationships(r.ctx, part)
	for _, rel := range rels {
		if rel.External || !r.pkg.Has(rel.Target) {
			continue
		}
		switch rel.Type {
		case relComments:
			out = append(out, r.legacyComments(rel.Target)...)
		case relModernComments:
			out = append(out, r.modernComments(rel.Target, root)...)
		}
	}
	return out
}

// legacyComments reads the p:cmLst of the part name.
func (r *reader) legacyComments(name string) []slides.Comment {
	root, err := r.pkg.ParseXML(r.ctx, name, understood)
	if err != nil {
		r.warn(warn.PartMalformed, warn.Omitted, "a slide's comments do not parse; they are left out")
		return nil
	}
	authors := r.commentAuthors()
	type key struct{ author, idx string }
	byKey := map[key]int{}
	var out []slides.Comment
	var replies []struct {
		to key
		c  *typeset.Comment
	}
	for _, e := range root.Kids() {
		if !e.Is(nsP, "cm") {
			continue
		}
		c := r.comment(textOf(e.Child(nsP, "text")), authors[attr(e, "authorId")], attr(e, "dt"))
		if c == nil {
			continue
		}
		if pc := e.Find(nsP15, "parentCm"); pc != nil {
			replies = append(replies, struct {
				to key
				c  *typeset.Comment
			}{key{attr(pc, "authorId"), attr(pc, "idx")}, c})
			continue
		}
		pos := e.Child(nsP, "pos")
		x, _ := strconv.ParseFloat(attr(pos, "x"), 64)
		y, _ := strconv.ParseFloat(attr(pos, "y"), 64)
		byKey[key{attr(e, "authorId"), attr(e, "idx")}] = len(out)
		out = append(out, slides.Comment{At: markerBox(x/eighthPoints, y/eighthPoints), Comment: c})
	}
	for _, rp := range replies {
		i, ok := byKey[rp.to]
		if !ok {
			// A reply to no comment of the slide stands alone where its
			// thread would be.
			out = append(out, slides.Comment{At: markerBox(0, 0), Comment: rp.c})
			continue
		}
		p := out[i].Comment
		if len(p.Replies) >= typeset.MaxCommentReplies {
			r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a comment thread holds more than %d replies; the rest are left out", typeset.MaxCommentReplies))
			continue
		}
		p.Replies = append(p.Replies, rp.c)
	}
	return out
}

// commentAuthors returns the presentation's comment authors (19.4.3
// cmAuthorLst), their names by id, read once.
func (r *reader) commentAuthors() map[string]string {
	if r.authors != nil {
		return r.authors
	}
	r.authors = map[string]string{}
	for _, rel := range []string{relCommentAuthors, relModernAuthors} {
		name := r.pkg.RelatedPart(r.ctx, r.main, rel)
		if name == "" {
			continue
		}
		root, err := r.pkg.ParseXML(r.ctx, name, understood)
		if err != nil {
			r.warn(warn.PartMalformed, warn.Omitted, "the comment authors do not parse; the comments name no author")
			continue
		}
		for _, e := range root.Kids() {
			if (e.Is(nsP, "cmAuthor") || e.Is(nsP188, "author")) && len(r.authors) < typeset.MaxComments {
				r.authors[attr(e, "id")] = attr(e, "name")
			}
		}
	}
	return r.authors
}

// modernComments reads the p188:cmLst of the part name, slide the root of
// the slide its comments are on.
func (r *reader) modernComments(name string, slide *ooxml.Element) []slides.Comment {
	root, err := r.pkg.ParseXML(r.ctx, name, understood)
	if err != nil {
		r.warn(warn.PartMalformed, warn.Omitted, "a slide's comments do not parse; they are left out")
		return nil
	}
	authors := r.commentAuthors()
	var out []slides.Comment
	for _, e := range root.Kids() {
		if !e.Is(nsP188, "cm") {
			continue
		}
		c := r.comment(paragraphsText(e.Child(nsP188, "txBody")), authors[attr(e, "authorId")], attr(e, "created"))
		if c == nil {
			continue
		}
		status := attr(e, "status")
		c.Resolved = status == "resolved" || status == "closed"
		for _, rp := range e.Child(nsP188, "replyLst").Kids() {
			if !rp.Is(nsP188, "reply") {
				continue
			}
			if len(c.Replies) >= typeset.MaxCommentReplies {
				r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a comment thread holds more than %d replies; the rest are left out", typeset.MaxCommentReplies))
				break
			}
			if rc := r.comment(paragraphsText(rp.Child(nsP188, "txBody")), authors[attr(rp, "authorId")], attr(rp, "created")); rc != nil {
				c.Replies = append(c.Replies, rc)
			}
		}
		ox, oy := anchorOrigin(e, slide)
		pos := e.Child(nsP188, "pos")
		x, _ := strconv.ParseFloat(attr(pos, "x"), 64)
		y, _ := strconv.ParseFloat(attr(pos, "y"), 64)
		out = append(out, slides.Comment{At: markerBox(ox+x/emuPerPoint, oy+y/emuPerPoint), Comment: c})
	}
	return out
}

// anchorOrigin returns the top-left corner, in slide points, of the
// shape a modern comment e is anchored to (ac:deMkLst, its last
// ac:spMk's id naming a p:cNvPr of the slide), the slide's corner for a
// comment on the slide or on a shape the slide does not hold. A shape in
// a group is placed by its own offset.
func anchorOrigin(e, slide *ooxml.Element) (float64, float64) {
	var id string
	for _, k := range e.Child(nsAC, "deMkLst").Kids() {
		if k.Is(nsAC, "spMk") || k.Is(nsAC, "picMk") || k.Is(nsAC, "graphicFrameMk") || k.Is(nsAC, "cxnSpMk") || k.Is(nsAC, "grpSpMk") {
			id = attr(k, "id")
		}
	}
	if id == "" {
		return 0, 0
	}
	tree := slide.Find(nsP, "spTree")
	steps := 0
	var hit *ooxml.Element
	var walk func(*ooxml.Element, int)
	walk = func(el *ooxml.Element, depth int) {
		if hit != nil || depth > maxGroupDepth || steps > maxCommentAnchorScan {
			return
		}
		for _, k := range el.Kids() {
			steps++
			if shapeID(k) == id {
				hit = k
				return
			}
			if k.Is(nsP, "grpSp") {
				walk(k, depth+1)
			}
		}
	}
	walk(tree, 0)
	if hit == nil {
		return 0, 0
	}
	off := hit.Find(ooxml.NSA, "off")
	x, _ := strconv.ParseFloat(attr(off, "x"), 64)
	y, _ := strconv.ParseFloat(attr(off, "y"), 64)
	return x / emuPerPoint, y / emuPerPoint
}

// shapeID returns the id of the p:cNvPr of the shape el, in its
// non-visual properties (19.3.1.12 cNvPr), "" for none.
func shapeID(el *ooxml.Element) string {
	for _, k := range el.Kids() {
		if k.Space == nsP && strings.HasPrefix(k.Local, "nv") {
			return attr(k.Child(nsP, "cNvPr"), "id")
		}
	}
	return ""
}

// maxCommentAnchorScan bounds the shapes the search for a comment's
// anchor visits. Anti-DoS guard, not spec-mandated: a slide holds tens of
// shapes, and the cap stays below the slide's own shape cap.
const maxCommentAnchorScan = 100_000

// markerBox returns the box of a comment's marker whose corner is (x, y).
func markerBox(x, y float64) typeset.Rect {
	return typeset.Rect{X: x, Y: y, Width: markerWidth, Height: markerHeight}
}

// paragraphsText returns the text of a text body's paragraphs, one a line
// (21.1.2.2.6 p): each run's and field's text, a break as a line feed.
func paragraphsText(body *ooxml.Element) string {
	var paras []string
	for _, p := range body.Kids() {
		if !p.Is(ooxml.NSA, "p") {
			continue
		}
		var sb strings.Builder
		for _, k := range p.Kids() {
			switch {
			case k.Is(ooxml.NSA, "r"), k.Is(ooxml.NSA, "fld"):
				sb.WriteString(textOf(k.Child(ooxml.NSA, "t")))
			case k.Is(ooxml.NSA, "br"):
				sb.WriteByte('\n')
			}
		}
		paras = append(paras, sb.String())
	}
	return strings.Join(paras, "\n")
}

// comment returns the comment of text body by author, dated by the
// xsd:dateTime date, counted against [typeset.MaxComments]; nil for one
// without text or past the cap, with a warning.
func (r *reader) comment(body, author, date string) *typeset.Comment {
	if r.comments >= typeset.MaxComments {
		r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the presentation holds more than %d comments; the annotations of the rest are left out", typeset.MaxComments))
		return nil
	}
	body, cut := office.CommentText(body)
	author, cutAuthor := office.CommentText(author)
	if cut || cutAuthor {
		r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a comment holds more than %d bytes of text; its annotation leaves the rest out", typeset.MaxCommentText))
	}
	if strings.TrimSpace(body) == "" {
		return nil
	}
	r.comments++
	c := &typeset.Comment{Author: author, Text: body}
	c.Date, c.Zoned = office.CommentDate(date)
	return c
}

// textOf returns e's text, "" for a nil e.
func textOf(e *ooxml.Element) string {
	if e == nil {
		return ""
	}
	return e.Text
}
