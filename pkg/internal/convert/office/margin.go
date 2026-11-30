package office

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// The page Writer prints with its comments in the margin
// (exportNotesInMargin), in points of the printed page: the page's
// content scaled by marginScale from its left edge and centred on the
// page's height, the comments in a column right of it, marginColumnGap
// from the scaled page, each a box marginBoxWidth wide and
// marginBoxHeight tall filled with its author's colour, marginBoxGap
// below the one above when they would meet. In a box the comment's text
// sits from its top-left corner, its first baseline marginFirstBaseline
// down, its lines wrapped at marginTextWidth and clipped marginMetaRoom
// above the box's bottom, with "..." where text is cut; the author and the
// date, in Liberation Sans at marginMetaSize, marginMetaInset from the
// box's left edge, on baselines marginAuthorBaseline and
// marginDateBaseline above its bottom. A dashed line in the author's dark
// colour runs from a mark under the end of the commented text along the
// line to marginElbow left of the column, then to the box's top-left
// corner, and the commented text is shaded in that colour at a quarter
// of its opacity.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice 26.8 of the pinned image with
//     exportNotesInMargin prints an A4 page and a Letter landscape page
//     at the same size, their text at 9 points for 12, its left margin
//     of 56.69 points at 42.6 and its first line moved down by an eighth
//     of the page's height; the column at 447.8 on A4 (595.3 wide) and at
//     595.15 on Letter landscape (792 wide); boxes 101.25 wide and 41.65
//     tall, 4.5 apart where pushed, a note's text in the document's face
//     at 9 points, first baseline 8.1 below the box's top, lines 10
//     apart, a line that starts above 15.21 from its bottom clipped
//     there, with "..." 84.35 right of its left edge when text is cut; author and date in Liberation Sans 6 points at 1.7
//     from its left edge, baselines 9.8 and 3.05 above its bottom, the
//     date as 03/01/2026 10:30; the connector 0.075 wide dashed 2.8125
//     on 1.6875 from 3 points below the anchor's baseline to 14.5 left of
//     the column; a triangle 5.6 wide and tall under the end of the
//     commented range; the range shaded in the dark colour at opacity
//     0.25. Twelve boxes that do not fit a Letter landscape page shrink
//     to 33.75. A reply prints as a box of its own under its comment,
//     with no line.
//   - probe, ods and odp: exportNotesInMargin prints a sheet and a slide
//     as without it.
const (
	marginScale          = 0.75
	marginColumnGap      = 1.3
	marginBoxWidth       = 101.25
	marginBoxHeight      = 41.65
	marginMinBoxHeight   = 20
	marginBoxGap         = 4.5
	marginTextWidth      = 92.2
	marginFirstBaseline  = 8.1
	marginMetaRoom       = 15.21
	marginMetaSize       = 6
	marginMetaInset      = 1.7
	marginAuthorBaseline = 9.8
	marginDateBaseline   = 3.05
	marginElbow          = 14.5
	marginEllipsisX      = 84.35
	marginLineWidth      = 0.075
	marginShade          = 0.25
	marginMarkSide       = 5.6
)

// marginMaxText bounds the bytes of a comment's text a box lays out.
// Anti-DoS guard, not spec-mandated: a box shows a few lines of about 25
// characters, and a page of 2,048 comments of 16 KiB each would lay out
// 32 MiB of text that no box shows.
const marginMaxText = 1024

// marginDash is the dash pattern of the line from a comment to its box.
var marginDash = []float64{2.8125, 1.6875}

// The light colours Writer fills a comment's box with and the dark ones
// it draws its line and shading in, by the author's place among the
// document's authors in the order they first comment, the first author
// taking the second of the nine: Writer's author colours
// (svtools, COL_AUTHOR1 to COL_AUTHOR9), the first held by the
// application's own user.
//
// # Corpus evidence
//
//   - probe, odt: eleven authors commenting in turn print their boxes in
//     the colours of this table, the tenth and eleventh again in the
//     first two.
var (
	marginLight = [9]typeset.Color{
		rgb(0xFF, 0xFF, 0x96), rgb(0x9C, 0xDC, 0xFF), rgb(0xED, 0xFF, 0xB2), rgb(0xFF, 0xC1, 0xFF), rgb(0xFF, 0x96, 0xA1),
		rgb(0x96, 0xFF, 0xFF), rgb(0xFF, 0xFF, 0x96), rgb(0xCB, 0xEB, 0xFF), rgb(0xFF, 0xFF, 0x96),
	}
	marginDark = [9]typeset.Color{
		rgb(0xC6, 0x92, 0x00), rgb(0x06, 0x46, 0xA2), rgb(0x57, 0x9D, 0x1C), rgb(0x69, 0x2B, 0x9D), rgb(0xC5, 0x00, 0x0B),
		rgb(0x00, 0x80, 0x80), rgb(0x8C, 0x84, 0x00), rgb(0x35, 0x55, 0x6B), rgb(0xD1, 0x76, 0x00),
	}
)

// rgb returns the opaque colour of the bytes r, g and b.
func rgb(r, g, b uint8) typeset.Color {
	return typeset.Color{R: float64(r) / 255, G: float64(g) / 255, B: float64(b) / 255, A: 1}
}

// MarginNotes prints the comments of a text document's pages beside them,
// as Writer prints a document with its comments in the margin: [Page]
// rewrites each page laid out with its comment marks. A MarginNotes
// serves one conversion and does not outlive it.
type MarginNotes struct {
	ctx   context.Context
	fonts *text.Fonts
	// face and size are the face and size a comment's text is set in
	// before the scale.
	face string
	size float64
	// authors numbers the authors in the order they first comment; shown
	// marks the comments whose box a page printed.
	authors map[string]int
	shown   map[*typeset.Comment]bool
	// warnings are what the boxes left out.
	warnings []typeset.Warning
	warned   map[string]bool
}

// NewMarginNotes returns the printer of the comments of one conversion,
// their text set in face at size before the page's scale.
func NewMarginNotes(ctx context.Context, fonts *text.Fonts, face string, size float64) *MarginNotes {
	return &MarginNotes{ctx: ctx, fonts: fonts, face: face, size: size, authors: map[string]int{}, shown: map[*typeset.Comment]bool{}, warned: map[string]bool{}}
}

// Warnings returns what the boxes left out, once each.
func (m *MarginNotes) Warnings() []typeset.Warning { return m.warnings }

// warn records a warning once per message.
func (m *MarginNotes) warn(code warn.Code, effect warn.Effect, msg string) {
	if m.warned[msg] {
		return
	}
	m.warned[msg] = true
	m.warnings = append(m.warnings, typeset.Warning{Code: code, Effect: effect, Message: msg})
}

// PageHeights returns the heights of pages, which [MarginPoint] maps the
// destinations into them by, when comments prints the comments in the
// margin, nil otherwise.
func PageHeights(pages []*typeset.Page, comments models.Comments) []float64 {
	if comments != models.CommentsMargin {
		return nil
	}
	out := make([]float64, len(pages))
	for i, pg := range pages {
		if pg != nil {
			out[i] = pg.Height
		}
	}
	return out
}

// MarginPoint maps a point of a page as laid out to the page as printed
// with its comments in the margin, for the destinations into it.
func MarginPoint(x, y, pageHeight float64) (float64, float64) {
	return float64(x * marginScale), float64(y*marginScale) + float64(pageHeight*(1-marginScale)/2)
}

// note is one box of the column: a comment or a reply, the anchor its
// line starts from (none for a reply), and its place.
type note struct {
	c      *typeset.Comment
	author string
	parent *typeset.StructElem
	// lines are the scaled boxes of the text the comment covers, empty
	// for a reply or a comment on a point; anchor is where its line
	// starts, hasAnchor false for a reply.
	lines     []typeset.Rect
	anchor    typeset.Point
	hasAnchor bool
	want, top float64
}

// Page rewrites pg, laid out with its comment marks, as Writer prints it
// with its comments in the margin: its content, links, fields and
// boxes scaled by marginScale from its left edge and centred on its
// height, each comment a box of real text in the column right of it,
// tagged as a Note under the structure element of the text it covers,
// which becomes a Span; the marks are dropped, as no annotation is
// written. A comment shows on the page of its mark's first line. It
// fails with ctx's error or a text layout's.
func (m *MarginNotes) Page(pg *typeset.Page) error {
	h := pg.Height
	dy := float64(h * (1 - marginScale) / 2)
	scale := typeset.Matrix{A: marginScale, D: marginScale, F: dy}
	at := func(r typeset.Rect) typeset.Rect {
		return typeset.Rect{X: float64(r.X * marginScale), Y: float64(r.Y*marginScale) + dy, Width: float64(r.Width * marginScale), Height: float64(r.Height * marginScale)}
	}
	wrap := func(frags []typeset.Fragment) []typeset.Fragment {
		if len(frags) == 0 {
			return frags
		}
		return []typeset.Fragment{&typeset.Group{Transform: scale, Opacity: 1, Content: frags}}
	}
	pg.Content = wrap(pg.Content)
	for i := range pg.Links {
		pg.Links[i].Rect = at(pg.Links[i].Rect)
	}
	for i := range pg.Fields {
		f := &pg.Fields[i]
		f.Rect = at(f.Rect)
		f.Appearance, f.OffAppearance = wrap(f.Appearance), wrap(f.OffAppearance)
	}
	pg.TrimBox, pg.BleedBox = nil, nil
	marks := pg.Comments
	pg.Comments = nil
	var notes []*note
	for _, mk := range marks {
		if mk.Comment == nil {
			continue
		}
		if mk.Parent != nil {
			mk.Parent.Role = "Span"
		}
		n := &note{c: mk.Comment, author: mk.Comment.Author, parent: mk.Parent, hasAnchor: true}
		last := mk.At
		for _, r := range mk.Lines {
			n.lines = append(n.lines, at(r))
			last = r
		}
		if m.shown[mk.Comment] {
			// A comment whose text runs on from an earlier page is shaded
			// here; its box printed there.
			pg.Content = append(pg.Content, shading(n.lines, m.dark(n.author))...)
			continue
		}
		m.shown[mk.Comment] = true
		a := at(last)
		if len(mk.Lines) == 0 {
			n.anchor = typeset.Point{X: a.X, Y: a.Y + a.Height}
		} else {
			n.anchor = typeset.Point{X: a.X + a.Width, Y: a.Y + a.Height}
		}
		n.want = a.Y
		notes = append(notes, n)
		for _, r := range mk.Comment.Replies {
			notes = append(notes, &note{c: r, author: r.Author, parent: mk.Parent, want: a.Y})
		}
	}
	if len(notes) == 0 {
		return nil
	}
	colX := float64(pg.Width*marginScale) + marginColumnGap
	boxH := placeNotes(notes, h)
	if boxH < marginBoxHeight {
		m.warn(warn.ContentUnsupported, warn.Approximated, "comments that do not fit their page's column print in smaller boxes")
	}
	for _, n := range notes {
		if err := m.ctx.Err(); err != nil {
			return err
		}
		frags, err := m.box(n, colX, boxH)
		if err != nil {
			return err
		}
		pg.Content = append(pg.Content, frags...)
	}
	return nil
}

// placeNotes places the boxes of notes in a column of height h, each as
// near the top of the text it comments as the others leave it, and
// returns the height of the boxes: marginBoxHeight, less when they do not
// fit, down to marginMinBoxHeight, past which the last run off the page.
// A box that meets the one above moves that one up when it has room,
// else moves down itself; a reply moves down under its comment.
func placeNotes(notes []*note, h float64) float64 {
	slices.SortStableFunc(notes, func(a, b *note) int {
		switch {
		case a.want < b.want:
			return -1
		case a.want > b.want:
			return 1
		}
		return 0
	})
	n := float64(len(notes))
	boxH := marginBoxHeight
	if need := float64(n*marginBoxHeight) + float64((n-1)*marginBoxGap); need > h {
		boxH = max(marginMinBoxHeight, (h-float64((n-1)*marginBoxGap))/n)
	}
	for i, nt := range notes {
		nt.top = max(nt.want, 0)
		if i == 0 {
			continue
		}
		prev := notes[i-1]
		over := prev.top + boxH + marginBoxGap - nt.top
		if over <= 0 {
			continue
		}
		room := prev.top
		if i >= 2 {
			room = prev.top - (notes[i-2].top + boxH + marginBoxGap)
		}
		if room >= over && nt.hasAnchor {
			prev.top -= over
			continue
		}
		nt.top += over
	}
	if last := notes[len(notes)-1]; last.top+boxH > h {
		up := min(last.top+boxH-h, notes[0].top)
		for _, nt := range notes {
			nt.top -= up
		}
	}
	return boxH
}

// box returns the box of n at the column's x, boxH tall: its fill, its
// text, author and date, its line from the text it comments and that
// text's shading, the text tagged as a Note under n's element.
func (m *MarginNotes) box(n *note, x, boxH float64) ([]typeset.Fragment, error) {
	light, dark := marginLight[(m.author(n.author)+1)%9], m.dark(n.author)
	var elem *typeset.StructElem
	if n.parent != nil {
		elem = &typeset.StructElem{Role: "Note"}
		n.parent.Kids = append(n.parent.Kids, elem)
	}
	var out []typeset.Fragment
	if n.hasAnchor {
		out = append(out, shading(n.lines, dark)...)
		a := n.anchor
		half := float64(marginMarkSide / 2)
		out = append(out,
			&typeset.Path{Ops: []typeset.PathOp{moveTo(a.X, a.Y-1), lineTo(a.X-half, a.Y-1+marginMarkSide), lineTo(a.X+half, a.Y-1+marginMarkSide), {Kind: typeset.ClosePath}}, Fill: &typeset.Fill{Color: dark}},
			&typeset.Path{Ops: []typeset.PathOp{moveTo(a.X, a.Y+2), lineTo(x-marginElbow, a.Y+2), lineTo(x, n.top)}, Stroke: &typeset.Stroke{Color: dark, Width: marginLineWidth, Dash: marginDash}},
		)
	}
	boxRect := typeset.Rect{X: x, Y: n.top, Width: marginBoxWidth, Height: boxH}
	out = append(out, &typeset.Path{Ops: rectOps(boxRect), Fill: &typeset.Fill{Color: light}})
	var txt []typeset.Fragment
	textRoom := typeset.Rect{X: x, Y: n.top, Width: marginTextWidth, Height: max(boxH-marginMetaRoom, 0)}
	cut := false
	y := n.top + marginFirstBaseline
	body := n.c.Text
	if len(body) > marginMaxText {
		cut = true
		body = strings.ToValidUTF8(body[:marginMaxText], "")
	}
	for _, para := range strings.Split(body, "\n") {
		lines, err := m.lines(para, m.face, float64(m.size*marginScale), marginTextWidth)
		if err != nil {
			return nil, err
		}
		if len(lines) == 0 {
			lines = []text.Line{{Ascent: float64(m.size * marginScale * 0.9), Descent: float64(m.size * marginScale * 0.2)}}
		}
		for _, l := range lines {
			// A line that starts in the room is drawn and clipped there;
			// the box marks text it does not show whole.
			bottom := textRoom.Y + textRoom.Height
			if y+l.Descent > bottom {
				cut = true
			}
			if y-l.Ascent >= bottom {
				break
			}
			txt = append(txt, place(l, x+0.05, y)...)
			y += l.Ascent + l.Descent
		}
		if cut {
			break
		}
	}
	if len(txt) > 0 {
		out = append(out, &typeset.Group{Opacity: 1, Clip: &typeset.Path{Ops: rectOps(textRoom)}, Content: txt})
	}
	if cut {
		if dots, err := m.lines("...", m.face, float64(m.size*marginScale), marginBoxWidth); err == nil && len(dots) > 0 {
			out = append(out, place(dots[0], x+marginEllipsisX, textRoom.Y+textRoom.Height+2.79)...)
		}
	}
	meta := func(s string, base float64) error {
		if s == "" {
			return nil
		}
		ls, err := m.lines(s, "Liberation Sans", marginMetaSize, marginTextWidth)
		if err != nil || len(ls) == 0 {
			return err
		}
		clip := typeset.Rect{X: x + marginMetaInset, Y: n.top + boxH - base - 5.4, Width: 82.65, Height: 6.7}
		out = append(out, &typeset.Group{Opacity: 1, Clip: &typeset.Path{Ops: rectOps(clip)}, Content: place(ls[0], x+marginMetaInset, n.top+boxH-base)})
		return nil
	}
	if err := meta(n.c.Author, marginAuthorBaseline); err != nil {
		return nil, err
	}
	if !n.c.Date.IsZero() {
		if err := meta(n.c.Date.Format("01/02/2006 15:04"), marginDateBaseline); err != nil {
			return nil, err
		}
	}
	if elem != nil {
		adopt(out, elem)
	}
	return out, nil
}

// author returns the place of the author name among the authors of the
// conversion, in the order they first comment.
func (m *MarginNotes) author(name string) int {
	k, ok := m.authors[name]
	if !ok {
		k = len(m.authors)
		m.authors[name] = k
	}
	return k
}

// dark returns the dark colour of the author name.
func (m *MarginNotes) dark(name string) typeset.Color {
	return marginDark[(m.author(name)+1)%9]
}

// shading returns the commented text's boxes lines shaded in color at
// marginShade.
func shading(lines []typeset.Rect, color typeset.Color) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(lines))
	for _, r := range lines {
		out = append(out, &typeset.Group{Opacity: marginShade, Content: []typeset.Fragment{&typeset.Path{Ops: rectOps(r), Fill: &typeset.Fill{Color: color}}}})
	}
	return out
}

// lines lays s out in face at size in lines of width.
func (m *MarginNotes) lines(s, face string, size, width float64) ([]text.Line, error) {
	if s == "" || m.fonts == nil {
		return nil, nil
	}
	ls, _, err := m.fonts.Layout(m.ctx, []text.Run{{Text: s, Style: text.Style{Families: []string{face}, Size: size, Weight: 400, Color: typeset.Black}}}, width, text.Options{})
	if err != nil {
		return nil, fmt.Errorf("laying a comment in the margin out: %w", err)
	}
	return ls, nil
}

// adopt makes e the structure element of the text of frags; the boxes,
// lines and shading stay artifacts.
func adopt(frags []typeset.Fragment, e *typeset.StructElem) {
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			v.Parent = e
		case *typeset.Group:
			adopt(v.Content, e)
		}
	}
}

// place returns the glyph runs of l, its baseline starting at (x, y).
func place(l text.Line, x, y float64) []typeset.Fragment {
	out := make([]typeset.Fragment, 0, len(l.Runs))
	for _, run := range l.Runs {
		t := *run
		t.Origin = typeset.Point{X: x + run.Origin.X, Y: y}
		out = append(out, &t)
	}
	return out
}

// rectOps returns the outline of r.
func rectOps(r typeset.Rect) []typeset.PathOp {
	return []typeset.PathOp{moveTo(r.X, r.Y), lineTo(r.X+r.Width, r.Y), lineTo(r.X+r.Width, r.Y+r.Height), lineTo(r.X, r.Y+r.Height), {Kind: typeset.ClosePath}}
}

func moveTo(x, y float64) typeset.PathOp {
	return typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: y}}}
}

func lineTo(x, y float64) typeset.PathOp {
	return typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x, Y: y}}}
}
