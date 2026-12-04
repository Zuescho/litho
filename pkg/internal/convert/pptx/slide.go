package pptx

import (
	"context"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// slide reads the slide part, the n-th of the show, with its layout and
// master (ECMA-376 Part 1, 19.3.1.38 sld).
func (r *reader) slide(n int, part string) (*slides.Slide, error) {
	r.cur = n
	root, err := r.pkg.ParseXML(r.ctx, part, understood)
	if err != nil {
		return nil, err
	}
	if !root.Is(nsP, "sld") {
		return nil, fmt.Errorf("%w: %s is not a slide", errNotPresentationPart, warn.Shown(part))
	}
	lpart := r.related(part, relSlideLayout)
	if lpart == "" {
		return nil, fmt.Errorf("%w: slide %s relates no layout", errNotPresentationPart, warn.Shown(part))
	}
	lay, err := r.layout(lpart)
	if err != nil {
		return nil, err
	}
	sl := newLayer(part, root, lay)
	// A slide with masterClrMapping takes its layout's mapping, the
	// layout's override when it has one, as Impress applies it.
	sl.sc = scope{theme: lay.sc.theme, cmap: overrideColorMap(root, lay.sc.cmap)}
	s := &slides.Slide{Hidden: !boolAttr(root, "show", true)}
	s.Background = r.background(sl)
	m := lay.masterOf()
	if sl.showMasterSp {
		if lay.showMasterSp {
			if err := r.shapeList(&s.Shapes, &shapeCtx{layer: m, sc: sl.sc, ns: nsP, part: m.part, master: true, bg: &s.Background}, m.tree, 0); err != nil {
				return nil, err
			}
		}
		if err := r.shapeList(&s.Shapes, &shapeCtx{layer: lay, sc: sl.sc, ns: nsP, part: lay.part, master: true, bg: &s.Background}, lay.tree, 0); err != nil {
			return nil, err
		}
	}
	sc := &shapeCtx{layer: sl, sc: sl.sc, ns: nsP, part: part, slide: true, bg: &s.Background}
	if err := r.shapeList(&s.Shapes, sc, sl.tree, 0); err != nil {
		return nil, err
	}
	s.Shapes = append(s.Shapes, r.inkStrokes(part)...)
	s.Title = sc.title
	s.Name = s.Title
	if s.Name == "" {
		s.Name = fmt.Sprintf("Slide %d", n)
	}
	r.slideWarnings(part, root)
	if r.annotate {
		s.Comments = r.slideComments(part, root)
	}
	notes, has, err := r.notes(part)
	if err != nil {
		return nil, err
	}
	s.Notes, s.HasNotes = notes, has
	return s, nil
}

// slideWarnings reports what the slide holds that a printout leaves out:
// its transition, its animations and its comments.
func (r *reader) slideWarnings(part string, root *ooxml.Element) {
	if root.Child(nsP, "transition") != nil {
		r.warn(warn.ContentUnsupported, warn.Approximated, "slide transitions do not print")
	}
	if root.Child(nsP, "timing") != nil {
		r.warn(warn.ContentUnsupported, warn.Approximated, "slide animations do not print: shapes show in their final place")
	}
	// A relationships part that does not parse relates nothing: the slide
	// has no comments to warn of.
	rels, _ := r.pkg.Relationships(r.ctx, part)
	for _, rel := range rels {
		if !r.annotate && (rel.Type == relComments || strings.HasSuffix(rel.Type, "/relationships/comments")) {
			r.warn(warn.ContentUnsupported, warn.Omitted, "slide comments do not print")
		}
	}
}

// slideWindow returns the slide's background picture bg, stretched over
// the slide, as seen through a shape of box: stretched over any area, it
// paints the part of the background the box covers, as Impress fills a
// shape with the slide's background (19.3.1.43 sp useBgFill).
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/tdf123684's text box filled with the slide's picture
//     background prints invisible over it.
func (r *reader) slideWindow(bg *layout.Picture, box typeset.Rect) *layout.Picture {
	w, h := r.slideW, r.slideH
	if bg == nil || box.Width <= 0 || box.Height <= 0 || w <= 0 || h <= 0 {
		return bg
	}
	return &layout.Picture{Width: box.Width, Height: box.Height, NoRatio: true, Vector: func(ctx context.Context, area typeset.Rect) []typeset.Fragment {
		sx, sy := area.Width/box.Width, area.Height/box.Height
		full := typeset.Rect{X: area.X - float64(box.X*sx), Y: area.Y - float64(box.Y*sy), Width: w * sx, Height: h * sy}
		var content []typeset.Fragment
		if bg.Vector != nil {
			content = bg.Vector(ctx, full)
		} else {
			content = []typeset.Fragment{&typeset.Image{Rect: full, Source: bg.Source}}
		}
		return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: shape.RectOps(area)}, Content: content}}
	}}
}

// background returns the background of a slide: the first of the slide's,
// its layout's and its master's p:bg (19.3.1.1 bg: a bgPr fill, or a
// bgRef into the theme's background fill styles, 20.1.4.1.7
// bgFillStyleLst, for idx 1001 and up). A slide whose chain states none
// is filled with the colour bg1 names in the slide's colour mapping
// (19.3.1.6 clrMap, a layout's or the slide's 19.3.1.7 clrMapOvr), as
// PowerPoint paints it; none when that colour is opaque white, which the
// page shows already.
//
// # Corpus evidence
//
//   - libreoffice/pptx: sd/layout-clrmap-override.pptx, whose master
//     states no background and whose layout maps bg1 to dk1, prints its
//     slide black, its tx1 text white.
func (r *reader) background(sl *layer) slides.Fill {
	for l := sl; l != nil; l = l.parent {
		bg := l.root.Child(nsP, "cSld").Child(nsP, "bg")
		if bg == nil {
			continue
		}
		fc := &fillCtx{sc: sl.sc, part: l.part}
		if pr := bg.Child(nsP, "bgPr"); pr != nil {
			if f, ok := r.fillOf(fc, pr); ok {
				return f
			}
			return slides.Fill{}
		}
		if ref := bg.Child(nsP, "bgRef"); ref != nil {
			return r.styleFill(fc, ref)
		}
	}
	if c, ok := sl.sc.resolver(nil)("bg1"); ok && c.A > 0 && c != (css.Color{R: 1, G: 1, B: 1, A: 1}) {
		return slides.Fill{Kind: slides.FillSolid, Color: c}
	}
	return slides.Fill{}
}

// notes reads the notes of the slide part: the text of its notes slide's
// body placeholder (19.3.1.26 notes), nil for none, and whether the slide
// has a notes slide at all, empty or not.
func (r *reader) notes(slidePart string) ([]slides.Paragraph, bool, error) {
	part := r.related(slidePart, relNotesSlide)
	if part == "" {
		return nil, false, nil
	}
	root, err := r.pkg.ParseXML(r.ctx, part, understood)
	if err != nil {
		if isMalformed(err) {
			r.warn(warn.PartMalformed, warn.Omitted, fmt.Sprintf("the notes %s do not parse and are left out: %v", warn.Shown(part), err))
			return nil, false, nil
		}
		return nil, false, err
	}
	if !root.Is(nsP, "notes") {
		return nil, false, nil
	}
	var nm *layer
	if mpart := r.related(part, relNotesMaster); mpart != "" {
		if nm, err = r.master(mpart); err != nil {
			if !isMalformed(err) {
				return nil, false, err
			}
			nm = nil
		}
	}
	nl := newLayer(part, root, nm)
	base := defaultColorMap
	sc := scope{cmap: base}
	if nm != nil {
		sc = scope{theme: nm.sc.theme, cmap: overrideColorMap(root, nm.sc.cmap)}
	} else {
		sc.theme = r.themeOf("")
	}
	nl.sc = sc
	if nm != nil && !r.notesRead {
		r.notesRead = true
		if err := r.notesLayout(nl, nm, part); err != nil {
			return nil, true, err
		}
	}
	for _, k := range nl.phs {
		if p, _ := phOf(k); p.typ != "body" {
			continue
		}
		c := &shapeCtx{layer: nl, sc: sc, ns: nsP, part: part}
		body := r.textBody(c, inherited(nl, k), p0(k), nil)
		if body == nil {
			return nil, true, nil
		}
		return body.Paragraphs, true, nil
	}
	return nil, true, nil
}

// notesLayout reads the notes page layout from the first notes slide nl
// of part and its notes master nm (19.3.1.27 notesMaster): the boxes of
// the master's slide image and body placeholders, its shapes that are no
// placeholder, and the date, footer, header and slide number
// placeholders the notes slide holds, at the master's places with the
// master's text; Impress draws them so on the notes pages of the slides
// that have notes, unscaled on the page it prints them on.
//
// # Corpus evidence
//
//   - gotenberg/pptx: deck.pptx's notes master places the slide image at 90, 54 by
//     360, 270 points and the slide number at 305.9, 683.9 on a 540 by 720
//     notes size; Impress's notes pages print both there on Letter, and
//     move the slide image when the master moves it. A slide without
//     notes prints its page in Impress's default layout.
func (r *reader) notesLayout(nl, nm *layer, part string) error {
	for _, k := range nm.phs {
		p, _ := phOf(k)
		pl, ok := placeOf([]*ooxml.Element{k})
		if !ok {
			continue
		}
		switch p.typ {
		case "sldImg":
			r.notesSlideBox = pl.box
		case "body":
			r.notesTextBox = pl.box
		}
	}
	if err := r.shapeList(&r.notesShapes, &shapeCtx{layer: nm, sc: nl.sc, ns: nsP, part: nm.part}, nm.tree, 0); err != nil {
		return err
	}
	c := &shapeCtx{layer: nl, sc: nl.sc, ns: nsP, part: part, slide: true}
	for _, k := range nl.phs {
		if p, _ := phOf(k); footerKind(p) {
			if s := r.autoShape(c, k); s != nil {
				r.notesShapes = append(r.notesShapes, s)
			}
		}
	}
	return nil
}

// p0 returns the placeholder of el, the zero placeholder for none.
func p0(el *ooxml.Element) placeholder {
	p, _ := phOf(el)
	return p
}
