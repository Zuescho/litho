package docx

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// shadeTile is the side in points of the tile Word prints a pattern
// shading in: an 8 by 8 bitmap, a pixel a quarter point.
const shadeTile = 2

// shadePatterns are the 8 by 8 tiles Word prints the pattern shadings of
// ST_Shd in (ECMA-376 Part 1, 17.18.78), a row a byte from the top, its
// first pixel the high bit, a clear bit the pattern colour (w:color) and
// a set one the fill. The clause names the patterns and leaves their
// drawing to the application; the percentages Word prints as a blend of
// the two colours ([document.shadingColor]).
//
// thinHorzCross and thinDiagCross are the pattern colour of the two thin
// stripes they cross, read off the stripes Word prints.
//
// # Corpus evidence
//
//   - litho/docx tables-diagonal-shading: Word prints each of the twelve
//     patterns but the thin crosses as a tiling pattern of one 8 by 8
//     bitmap of the two colours, 2 points a side, whose bits this table
//     holds; horzCross prints as a checkerboard of 4-pixel squares, and
//     diagCross as a lattice of small diamonds.
//   - litho/docx para-borders-shading: Word prints the pattern shadings of
//     paragraphs with the same tiles as those of cells.
var shadePatterns = map[string][8]byte{ // a read-only table of Word's tiles, ECMA-376 Part 1, 17.18.78.
	"horzStripe":            {0x00, 0x00, 0x00, 0x00, 0xFF, 0xFF, 0xFF, 0xFF},
	"vertStripe":            {0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F},
	"diagStripe":            {0xF0, 0xE1, 0xC3, 0x87, 0x0F, 0x1E, 0x3C, 0x78},
	"reverseDiagStripe":     {0x0F, 0x87, 0xC3, 0xE1, 0xF0, 0x78, 0x3C, 0x1E},
	"horzCross":             {0x0F, 0x0F, 0x0F, 0x0F, 0xF0, 0xF0, 0xF0, 0xF0},
	"diagCross":             {0x00, 0x81, 0xC3, 0x81, 0x00, 0x18, 0x3C, 0x18},
	"thinHorzStripe":        {0x00, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF},
	"thinVertStripe":        {0x3F, 0x3F, 0x3F, 0x3F, 0x3F, 0x3F, 0x3F, 0x3F},
	"thinDiagStripe":        {0xFC, 0xF9, 0xF3, 0xE7, 0xCF, 0x9F, 0x3F, 0x7E},
	"thinReverseDiagStripe": {0x3F, 0x9F, 0xCF, 0xE7, 0xF3, 0xF9, 0xFC, 0x7E},
	"thinHorzCross":         {0x00, 0x00, 0x3F, 0x3F, 0x3F, 0x3F, 0x3F, 0x3F},
	"thinDiagCross":         {0x3C, 0x99, 0xC3, 0xE7, 0xC3, 0x99, 0x3C, 0x7E},
}

// diagScheme prefixes the URL a cell's diagonal borders are drawn by.
const diagScheme = "word-diag:"

// shadeScheme prefixes the URL a pattern shading's tile is loaded by.
const shadeScheme = "word-shd:"

// shadePattern returns the URL of the tile a w:shd element paints with a
// pattern (17.3.5, 17.18.78), "" for a shading of one colour: its pattern
// colour, black for auto, and its fill, white for auto or none.
func (d *document) shadePattern(e *ooxml.Element) string {
	val := attrOr(e, "val")
	if _, ok := shadePatterns[val]; !ok {
		return ""
	}
	pat, ok := d.themed(e, "themeColor", "themeTint", "themeShade")
	if !ok {
		if pat, ok = ooxml.HexColor(attrOr(e, "color")); !ok {
			pat = css.Color{A: 1}
		}
	}
	fill, ok := d.themed(e, "themeFill", "themeFillTint", "themeFillShade")
	if !ok {
		if fill, ok = ooxml.HexColor(attrOr(e, "fill")); !ok {
			fill = css.Color{R: 1, G: 1, B: 1, A: 1}
		}
	}
	return shadeScheme + val + "/" + hexOf(pat) + "/" + hexOf(fill)
}

// hexOf writes c as six hexadecimal digits.
func hexOf(c css.Color) string {
	b := func(v float64) int { return int(math.Round(max(0, min(1, v)) * 255)) }
	return fmt.Sprintf("%02X%02X%02X", b(c.R), b(c.G), b(c.B))
}

// shadeTiles caches the tiles of a conversion by URL: every cell of one
// pattern and colours draws the one picture. The layout may load from
// several goroutines.
type shadeTiles struct {
	mu    sync.Mutex
	byURL map[string]*layout.Picture
}

// loadShade is the layout's image loader: the tile of a pattern
// shading by the URL [document.shadePattern] gave it, the diagonals
// of a cell by the URL [diagonalsURL] gave them, and the picture a page
// background tiles by the URL [document.tileBackground] gave it.
func (d *document) loadShade(ctx context.Context, u string) (*layout.Picture, error) {
	if rest, ok := strings.CutPrefix(u, diagScheme); ok {
		return diagonals(rest)
	}
	if strings.HasPrefix(u, backgroundScheme) {
		d.shades.mu.Lock()
		defer d.shades.mu.Unlock()
		if pic := d.shades.byURL[u]; pic != nil {
			return pic, nil
		}
		return nil, fmt.Errorf("the picture %s is not in the document", warn.Shown(u))
	}
	rest, ok := strings.CutPrefix(u, shadeScheme)
	if !ok {
		return nil, fmt.Errorf("the picture %s is not in the document", warn.Shown(u))
	}
	d.shades.mu.Lock()
	defer d.shades.mu.Unlock()
	if pic := d.shades.byURL[u]; pic != nil {
		return pic, nil
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 {
		return nil, fmt.Errorf("the shading %s is malformed", warn.Shown(u))
	}
	bits, ok := shadePatterns[parts[0]]
	pat, okPat := ooxml.HexColor(parts[1])
	fill, okFill := ooxml.HexColor(parts[2])
	if !ok || !okPat || !okFill {
		return nil, fmt.Errorf("the shading %s is malformed", warn.Shown(u))
	}
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	on, off := nrgba(pat), nrgba(fill)
	for y, row := range bits {
		for x := range 8 {
			c := on
			if row&(0x80>>x) != 0 {
				c = off
			}
			img.SetNRGBA(x, y, c)
		}
	}
	src, err := typeset.EncodeImage(ctx, img)
	if err != nil {
		return nil, fmt.Errorf("drawing the shading %s: %w", warn.Shown(u), err)
	}
	pic := &layout.Picture{Source: src, Width: shadeTile, Height: shadeTile}
	if d.shades.byURL == nil {
		d.shades.byURL = map[string]*layout.Picture{}
	}
	d.shades.byURL[u] = pic
	return pic, nil
}

// nrgba returns the opaque 8-bit colour of c.
func nrgba(c css.Color) color.NRGBA {
	b := func(v float64) uint8 { return uint8(math.Round(max(0, min(1, v)) * 255)) } // fits uint8: v is clamped to [0, 1]
	return color.NRGBA{R: b(c.R), G: b(c.G), B: b(c.B), A: 0xFF}
}

// setShadePattern paints the tile of url, a URL [document.shadePattern]
// gave, over the background area of st, repeated from its top-left corner
// at Word's [shadeTile].
func setShadePattern(st *css.Style, url string) {
	st.BackgroundImage = url
	st.BackgroundRepeat = [2]css.Repeat{css.RepeatRepeat, css.RepeatRepeat}
	st.BackgroundSize = css.BackgroundSize{Width: css.Pts(shadeTile), Height: css.Pts(shadeTile)}
}

// diagonalsURL returns the URL of the picture of a cell's diagonal
// borders, its tl2br and tr2bl (17.4.74, 17.4.80), "" when it draws
// neither: each as its colour and width.
func diagonalsURL(down, up *borderSpec) string {
	spec := func(b *borderSpec) string {
		if b == nil || b.Style == css.BorderNone || b.Style == css.BorderHidden || b.Width <= 0 {
			return ""
		}
		return hexOf(b.Color) + "/" + strconv.FormatFloat(b.Width, 'g', -1, 64)
	}
	a, b := spec(down), spec(up)
	if a == "" && b == "" {
		return ""
	}
	return diagScheme + a + ";" + b
}

// maxDiagonalWidth bounds the width of a diagonal border in points.
// Anti-DoS guard, not spec-mandated: the widest border Word draws, a
// triple line of sz 96, is 60 points.
const maxDiagonalWidth = 64

// diagonals returns the picture of the diagonals rest names, after
// [diagScheme]: lines across the area it fills, from its top-left to its
// bottom-right corner for tl2br and from its top-right to its
// bottom-left one for tr2bl, as wide as the border, solid in its colour.
// Word draws a diagonal from corner to corner of the cell inside its
// borders, a compound one as one line of its whole width.
//
// # Corpus evidence
//
//   - litho/docx tables-diagonal-shading: Word strokes a diagonal of sz 4
//     0.5 points wide from the inner corner of the cell's top-left
//     borders to the top of its bottom border's inner right corner, in
//     its colour; a double diagonal of sz 12 4.5 points wide in one
//     colour.
func diagonals(rest string) (*layout.Picture, error) {
	parts := strings.Split(rest, ";")
	if len(parts) != 2 {
		return nil, fmt.Errorf("the diagonals %s are malformed", warn.Shown(rest))
	}
	type line struct {
		c typeset.Color
		w float64
	}
	var lines [2]*line
	for i, p := range parts {
		if p == "" {
			continue
		}
		hex, width, ok := strings.Cut(p, "/")
		c, okC := ooxml.HexColor(hex)
		w, err := strconv.ParseFloat(width, 64)
		if !ok || !okC || err != nil || !(w > 0) {
			return nil, fmt.Errorf("the diagonals %s are malformed", warn.Shown(rest))
		}
		lines[i] = &line{c: typeset.Color{R: c.R, G: c.G, B: c.B, A: 1}, w: min(w, maxDiagonalWidth)}
	}
	return &layout.Picture{
		Width: 1, Height: 1, NoNaturalWidth: true, NoNaturalHeight: true, NoRatio: true,
		Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
			var out []typeset.Fragment
			for i, l := range lines {
				if l == nil {
					continue
				}
				from, to := typeset.Point{X: r.X, Y: r.Y}, typeset.Point{X: r.X + r.Width, Y: r.Y + r.Height}
				if i == 1 {
					from.X, to.X = to.X, from.X
				}
				out = append(out, &typeset.Path{
					Ops: []typeset.PathOp{
						{Kind: typeset.MoveTo, P: [3]typeset.Point{from}},
						{Kind: typeset.LineTo, P: [3]typeset.Point{to}},
					},
					Stroke: &typeset.Stroke{Color: l.c, Width: l.w},
				})
			}
			return out
		},
	}, nil
}

// setDiagonals draws the diagonals of url, a URL [diagonalsURL] gave, over
// the background of st, on top of a pattern shading's tiles.
func setDiagonals(st *css.Style, url string) {
	full := css.BackgroundSize{Width: css.Dimension{Kind: css.Percent, Value: 1}, Height: css.Dimension{Kind: css.Percent, Value: 1}}
	noRepeat := [2]css.Repeat{css.RepeatNoRepeat, css.RepeatNoRepeat}
	if st.BackgroundImage != "" {
		st.BackgroundRest = &css.BackgroundLists{
			Images:  []css.LayerImage{{URL: st.BackgroundImage}},
			Repeats: [][2]css.Repeat{st.BackgroundRepeat},
			Sizes:   []css.BackgroundSize{st.BackgroundSize},
		}
	}
	st.BackgroundImage, st.BackgroundRepeat, st.BackgroundSize = url, noRepeat, full
}
