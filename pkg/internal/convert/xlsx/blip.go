package xlsx

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// blipColor resolves the colour a container of a blip's effect holds
// (ECMA-376 Part 1, 20.1.2.3 colour choices) with the workbook's theme.
func (r *reader) blipColor(e *ooxml.Element) (css.Color, bool) {
	return ooxml.SchemeColor(e, r.theme)
}

// recolor returns the raster picture pic with the colour effects of its
// blip applied as Excel prints them ([ooxml.BlipTones]), the workbook's
// theme resolving their colours.
func (r *reader) recolor(pic *layout.Picture, blip *ooxml.Element) *layout.Picture {
	return ooxml.BlipTones(r.ctx, &r.recolored, pic, blip, r.blipColor, true)
}
