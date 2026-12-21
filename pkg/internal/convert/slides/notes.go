package slides

import (
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// a4Width and a4Height are ISO 216 A4 in points: the paper of a notes or
// handout page whose file names no size, when the options name no default
// paper either.
const (
	a4Width  = 595.276
	a4Height = 841.890
)

// defaultPaper returns the paper of a notes or handout page whose file
// names no size: the default paper of the options, else A4.
func (b *builder) defaultPaper() (float64, float64) {
	return b.opts.DefaultPage(a4Width, a4Height)
}

// The boxes of Impress's default notes page, as fractions of the page
// (sd/xml/objectlist.xml, PageKind::Notes): the slide drawn in the upper
// box, fitted and centred, the notes text in the lower one.
const (
	notesSlideY, notesSlideH                       = 0.076, 0.375
	notesTextX, notesTextY, notesTextW, notesTextH = 0.1, 0.475, 0.8, 0.45
)

// The insets of the default notes text box, in points: Impress's default
// text frame distances, 0.25 centimetre left and right, 0.125 top and
// bottom.
const (
	notesInsetX = 0.25 * 72 / 2.54
	notesInsetY = 0.125 * 72 / 2.54
)

// The insets of a notes master's text box, in points: DrawingML's default
// text insets, 0.1 inch left and right, 0.05 inch top and bottom
// (ECMA-376 Part 1, 21.1.2.1.1 bodyPr lIns and tIns).
const (
	masterInsetX = 7.2
	masterInsetY = 3.6
)

// notesFrameGray is the grey of the hairline frame Impress draws around a
// notes page's slide picture, C0C0C0; notesFrameWidth its width.
const (
	notesFrameGray  = 0xc0 / 255.0
	notesFrameWidth = 0.1
)

// notesPage draws the notes page of the slide s, numbered n: the slide
// scaled into its box inside a hairline frame, its notes below. A slide
// with notes takes the notes master's boxes and shapes when the document
// gives them, and so does a slide without notes of a presentation whose
// notes master Impress lays every notes page out on
// (Document.NotesMasterAlways); otherwise the page takes Impress's
// default notes layout.
// The page is the notes size the file gives (the default paper without
// one), as Impress prints a PresentationML notes page; on the notes paper of the
// options, the notes page is drawn at its top-left corner at that size,
// as Impress prints an OpenDocument one; on the paper of the options, it
// is scaled down to fit, never up, and centred, as a slide is. The first
// slide of a document whose file gave it no notes takes the page's size
// instead. The slide's links are left out, unless the notes pages print
// alone: they then sit on the slide's picture.
//
// # Corpus evidence
//
//   - litho/odp: notes-only's second slide, without notes, prints its
//     notes page on the notes master's thumbnail box framed whole, as the
//     two slides with notes do, alone or after the slides (probe, odp:
//     the same deck with exportNotesPages alone).
//   - probe, odp: gotenberg/gotenberg:9.10.3 with exportNotesPages writes
//     no link on a notes page; with exportOnlyNotesPages beside it, a
//     slide's link to another slide sits on the slide's picture and leads
//     to that slide's notes page.
//   - litho/pptx: deck-training and notes-pages (notes size 540 by 720)
//     print every notes page, with notes or without, 540 by 720 in the
//     pinned LibreOffice.
//   - probe, odp: a deck whose notes master is A4, A5, 540 by 720 or A4
//     landscape prints its notes pages on the paper LibreOffice falls
//     back to, whatever the master names: Letter through the route of
//     gotenberg/gotenberg:9.0.0, whose locale is en-US, A4 through the
//     route of 9.4.1 and through soffice in both.
//   - gotenberg/pptx: deck-notes (notes size 540 by 720, a master slide picture box
//     of 360 by 270 at 90, 54): the slides with notes print the slide in
//     that box framed whole and the slide number placeholder; slides 3 to 6,
//     without notes, print the default layout over 540 by 720 at the top
//     of the Letter page, the slide 480 wide at 30, 54.72; slide 1 the
//     default layout over the whole Letter page, 527.98 wide at 42.01,
//     60.19. Every frame is a C0C0C0 line 0.1 point wide.
func (b *builder) notesPage(s *Slide, n int) (*typeset.Page, *typeset.StructElem) {
	size := func() (float64, float64) {
		if w, h := b.doc.NotesWidth, b.doc.NotesHeight; w > 0 && h > 0 && w <= office.MaxPageSide && h <= office.MaxPageSide {
			return w, h
		}
		return b.defaultPaper()
	}
	pw, ph := size()
	corner := false
	switch {
	case b.opts.PageWidth > 0 && b.opts.PageHeight > 0:
		pw, ph = b.opts.PageWidth, b.opts.PageHeight
	case b.opts.NotesPaperWidth > 0 && b.opts.NotesPaperHeight > 0:
		pw, ph, corner = b.opts.NotesPaperWidth, b.opts.NotesPaperHeight, true
	}
	if b.opts.Landscape && pw < ph || b.opts.Portrait && pw > ph {
		// A turned notes paper fits the notes page rather than cut it.
		pw, ph, corner = ph, pw, false
	}
	// The notes page's own size, drawn on the page.
	nw, nh := pw, ph
	hasNotes := s.HasNotes || s.Notes != nil
	master := (hasNotes || b.doc.NotesMasterAlways) && usable(b.doc.NotesSlideBox)
	if hasNotes || master || !b.firstSlide(s) {
		nw, nh = size()
	}
	sw, sh := b.slideSize()
	area := typeset.Rect{Y: nh * notesSlideY, Width: nw, Height: nh * notesSlideH}
	if master {
		area = b.doc.NotesSlideBox
	}
	k := min(area.Width/sw, area.Height/sh)
	img := typeset.Rect{X: area.X + float64((area.Width-float64(sw*k))/2), Y: area.Y + float64((area.Height-float64(sh*k))/2), Width: sw * k, Height: sh * k}
	frame := img
	if master {
		frame = area
	}
	content, links, sect := b.slideContent(s, n, sw, sh)
	if b.opts.Notes != models.NotesOnly {
		// The slide printed on its own page: its picture here is one
		// Figure, or a reader would hear every slide twice.
		fig := &typeset.StructElem{Role: "Figure", Alt: thumbnailAlt(s, n)}
		adopt(content, fig)
		sect = &typeset.StructElem{Role: "Sect", Kids: []*typeset.StructElem{fig}}
	}
	pg := &typeset.Page{Width: pw, Height: ph}
	place := typeset.Matrix{A: k, D: k, E: img.X, F: img.Y}
	if b.opts.Notes == models.NotesOnly {
		// With no slide page to carry them, the slide's links stay on the
		// slide's picture, as Impress exports notes pages alone.
		for _, l := range links {
			l.Rect = transformRect(place, l.Rect)
			pg.Links = append(pg.Links, l)
		}
	}
	pg.Content = append(pg.Content, &typeset.Group{
		Transform: place, Opacity: 1,
		Clip:    &typeset.Path{Ops: rectOps(typeset.Rect{Width: sw, Height: sh}), Fill: &typeset.Fill{}},
		Content: content,
	})
	gray := typeset.Color{R: notesFrameGray, G: notesFrameGray, B: notesFrameGray, A: 1}
	pg.Content = append(pg.Content, &typeset.Path{Ops: rectOps(frame), Stroke: &typeset.Stroke{Color: gray, Width: notesFrameWidth}})
	if master {
		// The notes master's other shapes, the slide number among them,
		// resolve their fields for this slide. They repeat on every notes
		// page, as a running header or footer does: artifacts (ISO
		// 32000-1, 14.8.2.2.2).
		b.shapes, b.links = 0, nil
		for _, sp := range b.doc.NotesShapes {
			if sp == nil {
				continue
			}
			furniture := *sp
			furniture.Decorative = true
			pg.Content = append(pg.Content, b.shape(&furniture, typeset.Identity, 0, sect)...)
		}
		if !hasNotes {
			// A slide without notes shows the master's empty notes box.
			for _, sp := range b.doc.NotesFrame {
				pg.Content = append(pg.Content, b.shape(sp, typeset.Identity, 0, sect)...)
			}
		}
		pg.Links = append(pg.Links, b.links...)
	}
	if len(s.Notes) > 0 {
		box := typeset.Rect{X: nw * notesTextX, Y: nh * notesTextY, Width: nw * notesTextW, Height: nh * notesTextH}
		var in [4]float64
		in[css.Left], in[css.Right], in[css.Top], in[css.Bottom] = notesInsetX, notesInsetX, notesInsetY, notesInsetY
		if master && usable(b.doc.NotesTextBox) {
			box = b.doc.NotesTextBox
			in[css.Left], in[css.Right], in[css.Top], in[css.Bottom] = masterInsetX, masterInsetX, masterInsetY, masterInsetY
		}
		// The notes frame's own fill and line paint under its text.
		pg.Content = append(pg.Content, b.fill(&s.NotesFill, box, rectOps(box), shape.FillNorm)...)
		pg.Content = append(pg.Content, b.stroke(&s.NotesLine, rectOps(box))...)
		txt := b.shapeText(&TextBody{Paragraphs: s.Notes, Insets: in, Wrap: true}, nil, box)
		pg.Content = append(pg.Content, txt.frags...)
		pg.Links = append(pg.Links, txt.links...)
		sect.Kids = append(sect.Kids, txt.structure...)
	}
	if m := fitMatrix(nw, nh, pw, ph); !corner && m != typeset.Identity {
		pg.Content = []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: pg.Content}}
		for i, l := range pg.Links {
			l.Rect = transformRect(m, l.Rect)
			pg.Links[i] = l
		}
	}
	return pg, sect
}

// thumbnailAlt returns the description of the picture of the slide s,
// numbered n, on its notes page: "Slide n", then the slide's title when it
// has one. A name that is a slide's place, "Slide" and a number, is no
// title.
func thumbnailAlt(s *Slide, n int) string {
	alt := "Slide " + strconv.Itoa(n)
	t := strings.Join(strings.Fields(s.Name), " ")
	if rest, ok := strings.CutPrefix(t, "Slide "); ok && strings.Trim(rest, "0123456789") == "" {
		t = ""
	}
	if t != "" {
		alt += ": " + t
	}
	return alt
}

// usable reports whether r is a box with an area within the page limits.
func usable(r typeset.Rect) bool {
	return finite(r) && r.Width > 0 && r.Height > 0
}

// firstSlide reports whether s is the document's first slide.
func (b *builder) firstSlide(s *Slide) bool {
	for _, t := range b.doc.Slides {
		if t != nil {
			return t == s
		}
	}
	return false
}
