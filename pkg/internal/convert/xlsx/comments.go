package xlsx

import (
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The parts of Excel's threaded comments (MS-XLSX, 2.1.25 and 2.1.26):
// a sheet's threaded comments and the workbook's list of the people who
// wrote them, in their namespace.
const (
	relThreadedComment = "http://schemas.microsoft.com/office/2017/10/relationships/threadedComment"
	relPerson          = "http://schemas.microsoft.com/office/2017/10/relationships/person"
	nsThreaded         = "http://schemas.microsoft.com/office/spreadsheetml/2018/threadedcomments"
)

// authorOf returns the author at the 0-based index id of the comments
// part's authors (ECMA-376 Part 1, 18.7.2), "" for none. Excel names the
// author of a threaded comment's note "tc=" and the thread's id, which is
// no one's name.
func authorOf(authors []string, id string) string {
	i, err := intconv.Atoi(id)
	if err != nil || i < 0 || i >= len(authors) {
		return ""
	}
	if strings.HasPrefix(authors[i], "tc=") {
		return ""
	}
	return authors[i]
}

// noteComment returns the comment a note's annotation writes, its text
// as the note stores it and its author's name, nil for a note without
// text or past [typeset.MaxComments]. A note has no date, no reply and no
// resolved state (ECMA-376 Part 1, 18.7.3).
func (r *reader) noteComment(body, author string) *typeset.Comment {
	return r.comment(body, author, "")
}

// comment returns the comment of text body by author, dated by the
// xsd:dateTime date, counted against [typeset.MaxComments]; nil for one
// without text or past the cap, with a warning.
func (r *reader) comment(body, author, date string) *typeset.Comment {
	if r.comments >= typeset.MaxComments {
		r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("the workbook holds more than %d comments; the annotations of the rest are left out", typeset.MaxComments))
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

// threads reads the sheet's threaded comments (MS-XLSX, 2.6.204
// CT_ThreadedComment) as the comments their annotations write, by cell:
// each thread's first comment, its author the displayName of its
// personId in the workbook's person list, its date its dT, its text, its
// replies (the comments whose parentId names it, in the order the part
// lists them) and, when done is set, its resolved state. nil when the
// sheet holds none.
func (w *sheetReader) threads() map[[2]int]*typeset.Comment {
	r := w.r
	part := r.pkg.RelatedPart(r.ctx, w.part, relThreadedComment)
	if part == "" {
		return nil
	}
	root, err := r.pkg.ParseXML(r.ctx, part, understood)
	if err != nil {
		r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the threaded comments of sheet %q do not parse; their notes stand for them", warn.Shown(w.sh.Name)))
		return nil
	}
	people := r.people()
	out := map[[2]int]*typeset.Comment{}
	byID := map[string]*typeset.Comment{}
	for _, e := range root.Kids() {
		if !e.Is(nsThreaded, "threadedComment") {
			continue
		}
		row, col, ok := cellRef(attr(e, "ref"))
		if !ok {
			continue
		}
		parent := byID[attr(e, "parentId")]
		if parent != nil && len(parent.Replies) >= typeset.MaxCommentReplies {
			r.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a comment thread holds more than %d replies; the rest are left out", typeset.MaxCommentReplies))
			continue
		}
		c := r.comment(textOf(e.Child(nsThreaded, "text")), people[attr(e, "personId")], attr(e, "dT"))
		if c == nil {
			continue
		}
		switch {
		case parent != nil:
			parent.Replies = append(parent.Replies, c)
		case out[[2]int{row, col}] == nil:
			c.Resolved = attr(e, "done") == "1" || attr(e, "done") == "true"
			out[[2]int{row, col}] = c
			if id := attr(e, "id"); id != "" {
				byID[id] = c
			}
		}
	}
	return out
}

// people returns the workbook's person list (MS-XLSX, 2.6.203
// CT_Person): each person's id mapped to its displayName, read once.
func (r *reader) people() map[string]string {
	if r.persons != nil {
		return r.persons
	}
	r.persons = map[string]string{}
	part := r.pkg.RelatedPart(r.ctx, r.workbookPart, relPerson)
	if part == "" {
		return r.persons
	}
	root, err := r.pkg.ParseXML(r.ctx, part, understood)
	if err != nil {
		r.warn(warn.PartMalformed, warn.Omitted, "the person list does not parse; the threaded comments name no author")
		return r.persons
	}
	for _, e := range root.Kids() {
		if e.Is(nsThreaded, "person") && len(r.persons) < typeset.MaxComments {
			r.persons[attr(e, "id")] = attr(e, "displayName")
		}
	}
	return r.persons
}
