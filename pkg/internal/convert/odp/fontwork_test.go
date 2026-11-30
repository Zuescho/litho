package odp

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
)

func TestFontwork_WarpsTheTextAndDrawsNoGeometry(t *testing.T) {
	shape := func(mode string) *slides.Shape {
		return firstShape(t, flat{
			auto: `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:fill="solid" draw:fill-color="#ff0000"/></style:style>`,
			body: `<draw:page draw:name="p" draw:master-page-name="Default"><draw:custom-shape draw:style-name="gr1" svg:x="1cm" svg:y="1cm" svg:width="6cm" svg:height="3cm"><text:p>Fontwork</text:p>` +
				`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:text-path="true" draw:text-path-mode="` + mode + `" draw:type="fontwork-wave" ` +
				`draw:enhanced-path="M 0 0 L 21600 0 N M 0 21600 L 21600 21600 N"/></draw:custom-shape></draw:page>`,
		})
	}
	s := shape("shape")
	if s.Text == nil || s.Text.Warp == nil || s.Text.Warp.Custom == nil || !s.Text.WarpFit {
		t.Fatalf("text %+v, want a fitted warp", s.Text)
	}
	if s.Fill.Kind != slides.FillNone || len(s.Geometry.Custom.Paths) != 0 {
		t.Errorf("the Fontwork geometry is drawn: fill %v, %d paths", s.Fill.Kind, len(s.Geometry.Custom.Paths))
	}
	if c := s.Text.Paragraphs[0].Runs[0].Style.Color; c.R != 1 || c.G != 0 {
		t.Errorf("text colour %+v, want the shape's red fill", c)
	}
	if s := shape("normal"); s.Text.Warp != nil {
		t.Error("a Fontwork shape of mode normal warped its text")
	}
}

// TestFontwork_KeepsTheShapesAreaAndLine checks that a Fontwork shape's
// gradient fill and line are kept for its warped glyphs.
func TestFontwork_KeepsTheShapesAreaAndLine(t *testing.T) {
	s := firstShape(t, flat{
		styles: `<draw:gradient draw:name="G" draw:style="linear" draw:start-color="#000000" draw:end-color="#8d281e" draw:angle="0deg" draw:border="0%"/>`,
		auto:   `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:fill="gradient" draw:fill-gradient-name="G" draw:stroke="solid" svg:stroke-color="#ffbf00" svg:stroke-width="0.1cm"/></style:style>`,
		body: `<draw:page draw:name="p" draw:master-page-name="Default"><draw:custom-shape draw:style-name="gr1" svg:x="1cm" svg:y="1cm" svg:width="6cm" svg:height="3cm"><text:p>Fontwork</text:p>` +
			`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:text-path="true" draw:text-path-mode="shape" draw:type="fontwork-wave" ` +
			`draw:enhanced-path="M 0 0 L 21600 0 N M 0 21600 L 21600 21600 N"/></draw:custom-shape></draw:page>`,
	})
	if s.Text.WarpFill == nil || s.Text.WarpFill.Kind != slides.FillGradient {
		t.Errorf("warp fill %+v, want the shape's gradient", s.Text.WarpFill)
	}
	if s.Text.WarpLine == nil || s.Text.WarpLine.Color.R != 1 {
		t.Errorf("warp line %+v, want the shape's amber line", s.Text.WarpLine)
	}
	if s.Fill.Kind != slides.FillNone || s.Line.Color.A != 0 {
		t.Error("the Fontwork shape keeps its own fill or line")
	}
}

// TestFontwork_SubstitutesByTheDeclaredGenericFamily states that Impress
// draws a Fontwork text in a face no font serves by the generic family its
// declaration names, where an ordinary text takes Impress's sans serif
// face whatever the declaration says.
//
// # Corpus evidence
//
//   - probe, odp: through gotenberg/gotenberg:9.10.3, "Ab" and "Abcdefg"
//     in Arial Black declared roman print in a serif face when the custom
//     shape is a Fontwork (draw:text-path true) and in Noto Sans when it
//     is not (fw-rect-two, fw-rect-two-plain).
func TestFontwork_SubstitutesByTheDeclaredGenericFamily(t *testing.T) {
	families := func(textPath string) []string {
		s := firstShape(t, flat{
			fonts: `<style:font-face style:name="AB" svg:font-family="'Arial Black'" style:font-family-generic="roman"/>`,
			auto:  `<style:style style:name="T1" style:family="text"><style:text-properties style:font-name="AB"/></style:style>`,
			body: `<draw:page draw:name="p" draw:master-page-name="Default"><draw:custom-shape svg:x="1cm" svg:y="1cm" svg:width="6cm" svg:height="3cm"><text:p><text:span text:style-name="T1">Ab</text:span></text:p>` +
				`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:text-path="` + textPath + `" draw:text-path-mode="shape" draw:type="non-primitive" ` +
				`draw:enhanced-path="M 0 0 L 21600 0 N M 0 21600 L 21600 21600 N"/></draw:custom-shape></draw:page>`,
		})
		return s.Text.Paragraphs[0].Runs[0].Style.Families
	}
	if got := families("true"); !slices.Contains(got, "Noto Serif") {
		t.Errorf("Fontwork families %q, want Noto Serif among them", got)
	}
	if got := families("false"); slices.Contains(got, "Noto Serif") {
		t.Errorf("plain text families %q, want no serif substitute", got)
	}
}

// TestFontwork_GlyphsCastTheShapesEffects states that the glyphs of a
// Fontwork text are the shape its shadow and glow are cast from.
//
// # Corpus evidence
//
//   - libreoffice/odp sd/tdf100348_FontworkGradientGlow.odp: Impress
//     prints the 0.176 cm orange-red glow of the shape around each warped
//     glyph of "Test Test Test".
func TestFontwork_GlyphsCastTheShapesEffects(t *testing.T) {
	s := firstShape(t, flat{
		auto: `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties draw:fill="solid" draw:fill-color="#000000" loext:glow-radius="0.2cm" loext:glow-color="#ff4500"/></style:style>`,
		body: `<draw:page draw:name="p" draw:master-page-name="Default"><draw:custom-shape draw:style-name="gr1" svg:x="1cm" svg:y="1cm" svg:width="6cm" svg:height="3cm"><text:p>Test</text:p>` +
			`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:text-path="true" draw:text-path-mode="shape" draw:type="fontwork-wave" ` +
			`draw:enhanced-path="M 0 0 L 21600 0 N M 0 21600 L 21600 21600 N"/></draw:custom-shape></draw:page>`,
	})
	if s.Glow == nil || !s.Text.ShapeGlyphs {
		t.Errorf("glow %+v, shape glyphs %v: want the glow cast from the glyphs", s.Glow, s.Text.ShapeGlyphs)
	}
}

// TestFontwork_CentresEachLine states that a Fontwork text's lines are
// centred whatever their paragraph's alignment.
//
// # Corpus evidence
//
//   - probe, odp: through gotenberg/gotenberg:9.10.3, the two paragraphs of
//     sd/tdf100348_Fontwork2TextWarp.odp set to "HHHH" and "HHHHHHHH"
//     print the shorter centred over the longer under fo:text-align start
//     and end alike.
func TestFontwork_CentresEachLine(t *testing.T) {
	s := firstShape(t, flat{
		auto: `<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties fo:text-align="end"/></style:style>`,
		body: `<draw:page draw:name="p" draw:master-page-name="Default"><draw:custom-shape svg:x="1cm" svg:y="1cm" svg:width="6cm" svg:height="3cm"><text:p text:style-name="P1">HHHH</text:p><text:p>HHHHHHHH</text:p>` +
			`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:text-path="true" draw:text-path-mode="shape" draw:type="fontwork-wave" ` +
			`draw:enhanced-path="M 0 0 L 21600 0 N M 0 21600 L 21600 21600 N"/></draw:custom-shape></draw:page>`,
	})
	for i, p := range s.Text.Paragraphs {
		if p.Align != css.AlignCenter {
			t.Errorf("paragraph %d aligned %v, want centred", i, p.Align)
		}
	}
}

// TestFontwork_TypeAloneWarpsToItsPreset states that a Fontwork shape
// that gives its type and no path warps its text to the DrawingML preset
// of that type, and draws no geometry nor a warning.
//
// # Corpus evidence
//
//   - probe, odp: sd/tdf100348_Fontwork2TextWarp.odp without its
//     draw:enhanced-path, equations and modifiers prints its two lines on
//     Impress's default wave, as textWave1 bends them at its default
//     adjustments.
func TestFontwork_TypeAloneWarpsToItsPreset(t *testing.T) {
	doc, warnings := read(t, flat{
		body: `<draw:page draw:name="p" draw:master-page-name="Default"><draw:custom-shape svg:x="1cm" svg:y="1cm" svg:width="6cm" svg:height="3cm"><text:p>Wave</text:p>` +
			`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:text-path="true" draw:text-path-mode="shape" draw:type="fontwork-wave"/></draw:custom-shape></draw:page>`,
	}.bytes())
	s := doc.Slides[0].Shapes[0]
	if s.Text == nil || s.Text.Warp == nil || s.Text.Warp.Preset != "textWave1" {
		t.Fatalf("text %+v, want the textWave1 warp", s.Text)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings %v, want none", warnings)
	}
	s = firstShape(t, flat{
		body: `<draw:page draw:name="p" draw:master-page-name="Default"><draw:custom-shape svg:x="1cm" svg:y="1cm" svg:width="6cm" svg:height="3cm"><text:p>Arch</text:p>` +
			`<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:text-path="true" draw:text-path-mode="shape" draw:type="fontwork-arch-up-curve"/></draw:custom-shape></draw:page>`,
	})
	if s.Text == nil || s.Text.Warp == nil || s.Text.Warp.Preset != "textArchUp" {
		t.Errorf("text %+v, want the textArchUp warp", s.Text)
	}
}
