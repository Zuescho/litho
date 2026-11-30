package odp

import (
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The box of the marker Impress draws for a comment of a page, in points:
// its top-left corner is the annotation's svg:x and svg:y.
//
// # Corpus evidence
//
//   - probe, odp: LibreOffice exports an officeooo:annotation of a page at
//     svg:x 1 cm and svg:y 1 cm with exportNotes as a Text annotation
//     23.924 by 14.06 points whose top-left corner is that point, one by
//     "JD" 23.386 by 14.06, one by "WWWWW" 58.224 by 14.06: the marker
//     holds the author's initials. An office:annotation of a page it
//     exports at the box its svg:width and svg:height state.
const (
	markerWidth  = 23.924
	markerHeight = 14.06
)

// pageComments reads the comments of the page pg (ODF 1.3, Part 3, 14.1
// office:annotation, and LibreOffice's officeooo:annotation) as their
// annotations write them: author (dc:creator), date (dc:date) and
// paragraphs, one a line, placed at the annotation's svg:x and svg:y. A
// comment without text is left out.
func (r *reader) pageComments(pg *odf.Element) []slides.Comment {
	var out []slides.Comment
	for _, el := range pg.Children {
		if !el.Is(odf.NSOffice, "annotation") && !el.Is(odf.NSOfficeOOO, "annotation") {
			continue
		}
		if r.comments >= typeset.MaxComments {
			r.warn("comments-limit", warn.LimitReached, warn.Omitted, fmt.Sprintf("the presentation holds more than %d comments; the annotations of the rest are left out", typeset.MaxComments))
			break
		}
		body, cut := office.CommentText(odf.AnnotationText(el))
		author, cutAuthor := office.CommentText(el.Child(odf.NSDC, "creator").TextContent())
		if cut || cutAuthor {
			r.warn("comment-text-limit", warn.LimitReached, warn.Omitted, fmt.Sprintf("a comment holds more than %d bytes of text; its annotation leaves the rest out", typeset.MaxCommentText))
		}
		if strings.TrimSpace(body) == "" {
			continue
		}
		r.comments++
		c := &typeset.Comment{Author: author, Text: body}
		c.Date, c.Zoned = office.CommentDate(el.Child(odf.NSDC, "date").TextContent())
		x, _ := odf.Length(el.A(odf.NSSVG, "x"))
		y, _ := odf.Length(el.A(odf.NSSVG, "y"))
		box := typeset.Rect{X: x, Y: y, Width: markerWidth, Height: markerHeight}
		if el.Is(odf.NSOffice, "annotation") {
			w, okW := odf.Length(el.A(odf.NSSVG, "width"))
			h, okH := odf.Length(el.A(odf.NSSVG, "height"))
			if okW && okH && w > 0 && h > 0 {
				box.Width, box.Height = w, h
			}
		}
		out = append(out, slides.Comment{At: box, Comment: c})
	}
	return out
}
