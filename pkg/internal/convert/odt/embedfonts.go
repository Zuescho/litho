package odt

import (
	"fmt"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// embeddedFormats are the svg:font-face-format strings of the programs
// litho loads: the sfnt formats (CSS Fonts 4, 4.3.1 format()), and none
// stated. LibreOffice writes "truetype" for every program it embeds.
var embeddedFormats = map[string]bool{"": true, "truetype": true, "opentype": true}

// loadEmbeddedFonts returns fonts with the faces the document embeds in
// its font declarations ahead of them (ODF 1.3, Part 3, 16.23
// svg:font-face-src), which Writer writes when a document asks it to
// embed its fonts: a run in a family the document embeds draws with the
// embedded face of its style, as LibreOffice prints it, whether or not
// the family is installed. The faces load as the DOCX converter's do
// ([office.EmbeddedFonts]): the same caps, and a program whose licence
// forbids embedding refused. A face that does not load is left out with
// a warning, and its runs take the family's installed face or its
// fallback.
//
// # Corpus evidence
//
//   - litho/odt embedded-fonts: LibreOffice of gotenberg/gotenberg:9.10.3,
//     with no such family installed, prints a line in "Plinth Embedded",
//     a renamed Ahem the document embeds, with the embedded program.
func (b *builder) loadEmbeddedFonts(fonts *text.Fonts) *text.Fonts {
	var set office.EmbeddedFonts
	for _, name := range slices.Sorted(maps.Keys(b.styles.Fonts)) {
		ff := b.styles.Fonts[name]
		for _, e := range ff.Embedded {
			if !embeddedFormats[e.Format] {
				b.warn("font-format-"+ff.Family, warn.FontNotLoaded, warn.Approximated, fmt.Sprintf("the font %q the document embeds is in the format %q litho does not read; its text prints in another face", warn.Shown(ff.Family), e.Format))
				continue
			}
			data, err := b.pkg.FontBytes(b.ctx, e.URI)
			if err == nil {
				err = set.Load(b.ctx, data, ff.Family, e.Bold, e.Italic)
			}
			if err == nil {
				continue
			}
			if b.stop(err) {
				return fonts
			}
			b.warn("font-"+ff.Family, warn.FontNotLoaded, warn.Approximated, fmt.Sprintf("the font %q the document embeds does not load (%v); its text prints in another face", warn.Shown(ff.Family), err))
		}
	}
	return set.Apply(fonts)
}
