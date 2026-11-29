package odt

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// embedFace builds a "Plinth Test" face no index holds, every glyph a
// full em wide, with the embedding permission fsType.
func embedFace(fsType uint16) []byte {
	glyphs := []fontbuild.Glyph{{Name: "space", Unicode: ' ', Advance: 1000, Empty: true}}
	for r := rune('!'); r <= '~'; r++ {
		glyphs = append(glyphs, fontbuild.Glyph{Name: fmt.Sprintf("uni%04X", r), Unicode: r, Advance: 1000})
	}
	return fontbuild.TrueType{PostScriptName: "PlinthTest-Regular", Family: "Plinth Test", Subfamily: "Regular", NotdefAdvance: 1000, FSType: fsType, Glyphs: glyphs}.Build()
}

// embedDoc returns a flat document whose font declaration embeds program
// as Plinth Test's regular face, as LibreOffice writes one, its one line
// set in that family at 10 points.
func embedDoc(program []byte, format string) []byte {
	decl := `<style:font-face style:name="Plinth Test" svg:font-family="'Plinth Test'"><svg:font-face-src>` +
		`<svg:font-face-uri loext:font-style="normal" loext:font-weight="normal"><office:binary-data>` + base64.StdEncoding.EncodeToString(program) + `</office:binary-data>` +
		`<svg:font-face-format svg:string="` + format + `"/></svg:font-face-uri></svg:font-face-src></style:font-face>`
	auto := `<style:style style:name="E" style:family="paragraph"><style:text-properties style:font-name="Plinth Test" fo:font-size="10pt"/></style:style>`
	flat := string(doc{contentAuto: auto, body: `<text:p text:style-name="E">Hi there</text:p>`}.flat())
	return []byte(strings.Replace(flat, "</office:font-face-decls>", decl+"</office:font-face-decls>", 1))
}

// TestEmbeddedFontDrawsTheRun draws a run in a family the document embeds
// in its font declarations with the embedded program (see
// [builder.loadEmbeddedFonts]), each glyph a full em; a program whose
// licence forbids embedding, or in a format litho does not read, is left
// out with a warning and the run takes another face.
func TestEmbeddedFontDrawsTheRun(t *testing.T) {
	for _, tt := range []struct {
		name    string
		program []byte
		format  string
		loaded  bool
	}{
		{"truetype", embedFace(0), "truetype", true},
		{"restricted", embedFace(0x0002), "truetype", false},
		{"svg format", embedFace(0), "svg", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := convertDoc(t, embedDoc(tt.program, tt.format), office.Options{})
			var drawn *typeset.Text
			var walk func([]typeset.Fragment)
			walk = func(frags []typeset.Fragment) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Text:
						if drawn == nil && v.Face != nil {
							drawn = v
						}
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(res.Pages[0].Content)
			if drawn == nil {
				t.Fatal("no text run")
			}
			warned := false
			for _, wn := range res.Warnings {
				if wn.Code == warn.FontNotLoaded {
					warned = true
				}
			}
			loaded := bytes.Equal(drawn.Face.Program, tt.program)
			if loaded != tt.loaded || warned == tt.loaded {
				t.Errorf("embedded program drawn %t, warned %t; want drawn %t", loaded, warned, tt.loaded)
			}
			if tt.loaded && (len(drawn.Glyphs) < 2 || drawn.Glyphs[1].X-drawn.Glyphs[0].X != drawn.Size) {
				t.Errorf("glyphs %+v at %g pt: want a full em apart", drawn.Glyphs, drawn.Size)
			}
		})
	}
}
