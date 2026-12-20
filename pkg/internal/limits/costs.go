package limits

import "image/color"

// The costs below are what one unit of a structure several packages build
// costs a conversion's [Budget]. A cost only one package charges lives
// there, beside the site that charges it.

// XMLElementCost is what one parsed XML element of an Office part costs:
// the element, 96 bytes on a 64-bit platform, its attributes, its text and
// the slot its parent keeps. The tree lives as long as the converter reads
// it.
//
// # Corpus evidence
//
//   - libreoffice/ods fdo67682-2.ods: the 29,901 elements of content.xml
//     hold 9.8 MiB of live heap, about 340 bytes an element with its text.
//   - litho/pptx hostile-shape-flood: the 1,300,037 elements of a 47.6 MB
//     slide part hold about 104 MiB while it is parsed, about 80 bytes an
//     element without text.
const XMLElementCost = 256

// GlyphCost is what one glyph of a laid-out line costs: its typeset.Glyph,
// 16 bytes on a 64-bit platform, the characters of its cluster when they
// are not one ASCII character, and its vertical offset, 8 bytes, in a run
// where a glyph sits off the baseline. The run that holds it costs
// [RunCost] beside its glyphs ([TextCost]).
//
// # Corpus evidence
//
//   - probe, text: 1 MiB of Latin text lays out into about 1.04 million
//     glyphs whose pages hold 22.6 MB of live heap, 18 bytes a glyph beside
//     its run.
//   - probe, text: 200 KB of vowelled Arabic in DejaVu Sans, whose marks
//     sit off the baseline, lays out into 98,000 glyphs that hold 34 bytes
//     a glyph with their runs and lines.
const GlyphCost = 32

// RunCost is what one laid-out run of glyphs costs beside its glyphs: its
// typeset.Text, 208 bytes on a 64-bit platform. A line of one short word
// is a run of a few glyphs, which holds more in its run than in its
// glyphs.
//
// # Corpus evidence
//
//   - probe, text: 500,000 one-letter lines of a column 3pt wide hold
//     156 MB, 313 bytes a line with its run and its glyph.
//   - probe, xlsx: a chart of 2,000 categories of 2,000 characters, broken
//     into one-word lines, is refused at the default budget holding 1.29
//     times the budget in live heap when only its glyphs are charged, 0.95
//     times with its runs.
const RunCost = 208

// TextCost returns what laid-out runs cost, glyphs being the glyphs they
// hold in all: the text stack charges a run as it lays a line out, and a
// converter that hands its pages over gives back what each page's runs
// cost (typeset.TextHeld). The runs live as long as the page that holds
// them.
func TextCost(runs, glyphs int64) int64 {
	return runs*RunCost + glyphs*GlyphCost
}

// StyleCost is what one distinct computed style costs: the css.Style,
// 4,960 bytes on a 64-bit platform in an allocation of 5,376, and the
// entry of the table that shares it. Elements and boxes styled alike share
// one style, which is charged once, by the stage that adopts it: the
// cascade for an HTML or Markdown element's style, the layout for a style
// a converter or the layout itself builds.
//
// # Corpus evidence
//
//   - probe, css: 20,000 distinct styles shared through one table hold
//     5,412 bytes of live heap a style (TestStyleCostCoversAStyle).
const StyleCost = 5632

// DecodedPixelCost is what one decoded pixel of a picture costs while the
// picture lives in the layouts most colour models decode to: four bytes,
// RGBA, NRGBA and CMYK. [PixelCost] gives every model its own.
const DecodedPixelCost = 4

// DecodedPixelCost16 is what one decoded pixel of a picture of 16 bits a
// channel costs: eight bytes, the RGBA64 and NRGBA64 layouts.
const DecodedPixelCost16 = 8

// DeepModel reports whether the Go decoders decode a picture of colour
// model m to 16 bits a channel, [DecodedPixelCost16] a pixel.
func DeepModel(m color.Model) bool {
	return m == color.RGBA64Model || m == color.NRGBA64Model
}

// PixelCost returns what one decoded pixel of colour model m costs, the
// bytes a pixel of the image type the Go decoders return for it takes: one
// for gray, alpha and paletted pictures, two for their 16-bit forms,
// three for Y'CbCr (its 4:4:4 layout, the most a JPEG or WebP picture
// samples its chroma at), four for Y'CbCr with alpha, CMYK and 8-bit RGBA,
// [DecodedPixelCost16] for 16-bit RGBA, and [DecodedPixelCost] for a model
// it does not know.
func PixelCost(m color.Model) int64 {
	if _, ok := m.(color.Palette); ok {
		return 1
	}
	switch m {
	case color.GrayModel, color.AlphaModel:
		return 1
	case color.Gray16Model, color.Alpha16Model:
		return 2
	case color.YCbCrModel:
		return 3
	case color.RGBA64Model, color.NRGBA64Model:
		return DecodedPixelCost16
	default:
		return DecodedPixelCost
	}
}
