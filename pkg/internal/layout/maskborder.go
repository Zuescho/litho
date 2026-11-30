package layout

import (
	"fmt"
	"image"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maskBordered reports a box its mask border applies to: one of an
// element, not a non-atomic inline box, whose fragments litho draws no
// mask border over.
func (b *box) maskBordered() bool {
	return b.st.MaskBorder.HasImage() && b.kind != kindInline
}

// maskBorderOf returns b's mask border as a mask layer in flow
// coordinates, false for none (CSS Masking 1, 7): the mask border image
// cut in nine pieces over the border box grown by its outsets, as a border
// image is (CSS Backgrounds 3, 6), the middle piece kept only under fill;
// what the pieces do not cover is masked out. It masks by the pieces'
// alpha, or by their luminance under mask-border-mode luminance, and adds
// to the mask layers under it, as source-over composites alphas. An image
// that cannot be read is not applied, with a warning.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 masks a box by -webkit-mask-box-image as a
//     nine-slice of the image's alpha over its border box: stretched,
//     rounded and repeated edges, the outset area past the border box,
//     the width the slice's size when the value gives none, a gradient
//     image sliced too; its longhands leave the middle out without fill.
//     Beside a mask-image gradient from black to transparent, the box's
//     middle, of alpha 64, prints opaque where the gradient is black and
//     at a quarter where it is transparent: the two alphas add. It does
//     not parse the unprefixed mask-border, which litho draws by the
//     clause.
func (p *painter) maskBorderOf(b *box) (maskLayer, bool) {
	if !b.maskBordered() {
		return maskLayer{}, false
	}
	mb := &b.st.MaskBorder
	src, pieces, area, ok := p.ninePlan(mb, p.borderRect(b), b.bd, [4]bool{true, true, true, true})
	if !ok {
		p.e.warnOnce(warn.ContentUnsupported, warn.Omitted, "a mask border image that cannot be read is not applied", b.y)
		return maskLayer{}, false
	}
	out := maskLayer{clip: area, op: css.CompositeAdd, luminance: mb.Mode == css.MaskBorderLuminance}
	var pixels image.Image
	defer func() { typeset.ReleaseImage(p.e.ctx, pixels) }()
	decode := func() image.Image {
		if pixels == nil {
			img, err := src.pic.Source.Decode(p.e.ctx)
			if err != nil {
				return nil
			}
			pixels = img
		}
		return pixels
	}
	tiles := 0
cut:
	for _, pc := range pieces {
		pc.crop = p.cropSource(src.pic, pc.src, decode)
		for _, t := range pc.tiles() {
			if tiles == maxBackgroundTiles {
				p.e.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("a mask border image repeated more than %d times was cut short", maxBackgroundTiles), b.y)
				break cut
			}
			f, clip, ok := p.e.nineFrag(src, pc, t)
			if !ok {
				continue
			}
			if clip != t || pc.crop == nil {
				f = &typeset.Group{Opacity: 1, Clip: &typeset.Path{Ops: rectOps(clip), Fill: &typeset.Fill{}}, Content: []typeset.Fragment{f}}
			}
			out.frags = append(out.frags, f)
			tiles++
		}
	}
	return out, true
}
