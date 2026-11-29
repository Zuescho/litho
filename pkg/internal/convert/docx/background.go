package docx

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// gradientTile is the height in points of the tile Word prints a page
// background's VML gradient in: the gradient runs from the fill colour to
// the second colour over half the tile and back over the other half, and
// the tile repeats down the page.
//
// # Corpus evidence
//
//   - litho/docx doc-background: Word prints the gradient from #FFF2CC to
//     #DEEAF6 over 96 points and back over the next 96, four times down a
//     Letter page.
const gradientTile = 192

// pageBackground returns the page background a w:background element sets
// (ECMA-376 Part 1, 17.2.1), painted on every page under the content, nil
// for none or a white one. Its colour is w:color, else its theme colour
// with tint and shade; a v:background gradient fill (Part 4, 14.1.2.5
// fill type gradient) paints from its fill colour to color2 in Word's
// tiles of [gradientTile]; a tile fill (type tile) repeats its picture at
// the picture's own size, from its resolution or 96 pixels an inch, from
// the page's top-left corner, over the colour. Another picture fill
// paints the colour alone.
//
// Word prints the background whatever w:displayBackgroundShape says, which
// governs the views only (17.15.1.31).
//
// # Corpus evidence
//
//   - openxmlsdk/docx PageColor-lightgreen, document_-_HexColor_-_RGB_-_Document_Background,
//     Moon_Tregillus: Word prints the w:color over the whole page, the last
//     without w:displayBackgroundShape.
//   - libreoffice/docx ooxmlexport/fdo74357: Word prints even a #FFFFF8
//     background; painted, layout rises from 0.02 to 0.96.
//   - poi/docx document/bib-chernigovka.netdo.ru_download_docs_17459.docx:
//     Word tiles a 128-pixel JPEG of 75 pixels an inch 122.88 points a
//     side from the page's top-left corner, on every page.
//   - litho/docx doc-background-picture: Word tiles a 16-pixel PNG that
//     states no resolution 12 points a side.
func (d *document) pageBackground(bg *ooxml.Element) *css.Style {
	if bg == nil {
		return nil
	}
	spec := d.parseColor(bg, "color")
	if spec.auto {
		return nil
	}
	white := css.Color{R: 1, G: 1, B: 1, A: 1}
	st := css.Initial()
	st.BackgroundColor = spec.c
	if vb := bg.Child(ooxml.NSV, "background"); vb != nil {
		fill := vb.Child(ooxml.NSV, "fill")
		if attrOr(fill, "type") == "tile" {
			d.tileBackground(st, fill)
		}
		if attrOr(fill, "type") == "gradient" || attrOr(fill, "type") == "gradientRadial" {
			c1, ok1 := ooxml.VMLColor(attrOr(vb, "fillcolor"))
			if !ok1 {
				c1 = spec.c
			}
			c2, ok2 := ooxml.VMLColor(attrOr(fill, "color2"))
			if ok2 {
				st.BackgroundGradient = &css.Gradient{Kind: css.LinearGradient, Angle: 180, Stops: []css.GradientStop{
					{Color: c1, Position: css.Dimension{Kind: css.Percent, Value: 0}},
					{Color: c2, Position: css.Dimension{Kind: css.Percent, Value: 0.5}},
					{Color: c1, Position: css.Dimension{Kind: css.Percent, Value: 1}},
				}}
				st.BackgroundSize = css.BackgroundSize{Width: css.Dimension{Kind: css.Percent, Value: 1}, Height: css.Pts(gradientTile)}
				st.BackgroundAttachment = css.AttachFixed
			}
		}
	}
	if st.BackgroundGradient == nil && st.BackgroundImage == "" && st.BackgroundColor == white {
		return nil
	}
	return st
}

// backgroundScheme prefixes the URL of the picture a page background tiles
// ([document.tileBackground]), which [document.loadShade] serves.
const backgroundScheme = "word-bg:"

// tileBackground sets the picture of the VML fill of type tile as the tiled
// background image of the page background st, at the picture's own size
// from the page's top-left corner, leaving st unchanged when the picture
// cannot be read.
func (d *document) tileBackground(st *css.Style, fill *ooxml.Element) {
	id, _ := fill.AttrNS(ooxml.NSR, "id")
	pic := d.loadPicture(d.main, id)
	if pic == nil || pic.Width <= 0 || pic.Height <= 0 {
		return
	}
	w, h := pic.Width, pic.Height
	if xdpi, ydpi := d.pictureDPI(id); xdpi > 0 && ydpi > 0 {
		// The picture's pixels at its own resolution: the layout's
		// picture holds them at 96 an inch.
		w, h = float64(w/css.Pt*72/xdpi), float64(h/css.Pt*72/ydpi)
	}
	u := backgroundScheme + id
	d.shades.mu.Lock()
	if d.shades.byURL == nil {
		d.shades.byURL = map[string]*layout.Picture{}
	}
	d.shades.byURL[u] = pic
	d.shades.mu.Unlock()
	st.BackgroundImage = u
	st.BackgroundRepeat = [2]css.Repeat{css.RepeatRepeat, css.RepeatRepeat}
	st.BackgroundSize = css.BackgroundSize{Width: css.Pts(w), Height: css.Pts(h)}
	st.BackgroundAttachment = css.AttachFixed
}

// pictureDPI returns the resolution the picture of relationship id of the
// main part states, in pixels an inch, 0 and 0 when it states none or
// cannot be read.
func (d *document) pictureDPI(id string) (float64, float64) {
	rel, ok := d.pkg.RelationshipByID(d.ctx, d.main, id)
	if !ok || rel.External {
		return 0, 0
	}
	data, err := d.pkg.Read(rel.Target)
	if err != nil {
		return 0, 0
	}
	var x, y float64
	_, err = imagefile.Read(d.ctx, data, imagefile.Sniff(data), imagefile.Options{MaxPictures: 1}, func(p *imagefile.Picture) error {
		x, y = p.XDPI, p.YDPI
		return nil
	})
	if err != nil {
		// The picture itself loaded ([document.loadPicture]): a file
		// whose resolution cannot be read tiles at 96 pixels an inch.
		return 0, 0
	}
	return x, y
}
