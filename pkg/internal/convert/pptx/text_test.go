package pptx

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// rgb returns the opaque colour of 0xRRGGBB.
func rgb(v uint32) css.Color { return hex(v) }

// sameColor reports whether two colours agree to a level of 255.
func sameColor(a, b css.Color) bool {
	d := func(x, y float64) bool { return math.Abs(x-y) < 1.01/255 }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

func TestText_RunStyleResolution(t *testing.T) {
	t.Parallel()
	body := func(s string) string { return phShape("Content Placeholder 2", "", 1, 0, 0, 0, 0, s) }
	for _, tc := range []struct {
		name  string
		tree  string
		check func(t *testing.T, r slides.Run)
	}{
		{"master body style", body(para("x")), func(t *testing.T, r slides.Run) {
			if r.Style.Size != 32 || !slices.Equal(r.Style.Families, []string{"Test Sans"}) || !sameColor(r.Style.Color, rgb(0)) {
				t.Errorf("style %+v", r.Style)
			}
		}},
		{"shape list style over the master", body(`<a:bodyPr/><a:lstStyle><a:lvl1pPr><a:defRPr sz="2000" b="1"/></a:lvl1pPr></a:lstStyle><a:p><a:r><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			if r.Style.Size != 20 || !r.Style.Bold {
				t.Errorf("style %+v", r.Style)
			}
		}},
		{"run over everything", body(`<a:bodyPr/><a:p><a:r><a:rPr sz="1000" i="1" u="sng" strike="sngStrike" baseline="30000" cap="small" spc="150" lang="fr-FR"><a:solidFill><a:schemeClr val="accent2"/></a:solidFill><a:latin typeface="Courier"/><a:ea typeface="+mn-lt"/></a:rPr><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			s := r.Style
			if s.Size != 10 || !s.Italic || !s.Underline || !s.Strike || s.Script != slides.Superscript || s.Rise != 0.3 || s.Caps != slides.CapsSmall || s.Spacing != 1.5 || s.Lang != "fr-FR" {
				t.Errorf("style %+v", s)
			}
			if !slices.Equal(s.Families, []string{"Courier", "Test Sans"}) || !sameColor(s.Color, rgb(0xC0504D)) {
				t.Errorf("faces %q colour %+v", s.Families, s.Color)
			}
		}},
		{"size under the kern value is not kerned", body(`<a:bodyPr/><a:p><a:r><a:rPr sz="1100" kern="1200"/><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			if !r.Style.NoKerning {
				t.Errorf("an 11 pt run under kern 1200 kerns")
			}
		}},
		{"size at the kern value is kerned", body(`<a:bodyPr/><a:p><a:r><a:rPr sz="1200" kern="1200"/><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			if r.Style.NoKerning {
				t.Errorf("a 12 pt run at kern 1200 is not kerned")
			}
		}},
		{"kern value from the list style", body(`<a:bodyPr/><a:lstStyle><a:lvl1pPr><a:defRPr sz="1000" kern="1200"/></a:lvl1pPr></a:lstStyle><a:p><a:r><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			if !r.Style.NoKerning {
				t.Errorf("a 10 pt run under its list style's kern 1200 kerns")
			}
		}},
		{"kern 0 kerns no size", body(`<a:bodyPr/><a:p><a:r><a:rPr sz="2000" kern="0"/><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			if !r.Style.NoKerning {
				t.Errorf("a 20 pt run at kern 0 kerns")
			}
		}},
		{"text of no fill", body(`<a:bodyPr/><a:p><a:r><a:rPr><a:noFill/></a:rPr><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			if r.Style.Color.A != 0 || r.Style.Color == (css.Color{}) {
				t.Errorf("colour %+v, want a transparent one other than the zero colour", r.Style.Color)
			}
		}},
		{"level two of the body style", body(`<a:bodyPr/><a:p><a:pPr lvl="1"/><a:r><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			if r.Style.Size != 28 {
				t.Errorf("size %v", r.Style.Size)
			}
		}},
		{"text box takes the other style", textBox("TB", 0, 0, 12700, 12700, para("x")), func(t *testing.T, r slides.Run) {
			if r.Style.Size != 18 {
				t.Errorf("size %v", r.Style.Size)
			}
		}},
		{"shape style font reference", `<p:sp><p:nvSpPr><p:cNvPr id="3" name="S"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1" cy="1"/></a:xfrm><a:prstGeom prst="ellipse"/></p:spPr>` +
			`<p:style><a:lnRef idx="2"><a:schemeClr val="accent1"/></a:lnRef><a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef><a:effectRef idx="0"><a:schemeClr val="accent1"/></a:effectRef><a:fontRef idx="minor"><a:schemeClr val="lt1"/></a:fontRef></p:style>` +
			`<p:txBody>` + para("x") + `</p:txBody></p:sp>`, func(t *testing.T, r slides.Run) {
			if !sameColor(r.Style.Color, rgb(0xFFFFFF)) {
				t.Errorf("colour %+v", r.Style.Color)
			}
		}},
		{"hyperlink colour and underline", textBox("TB", 0, 0, 1, 1, `<a:bodyPr/><a:p><a:r><a:rPr><a:hlinkClick r:id="rIdH"/></a:rPr><a:t>x</a:t></a:r></a:p>`), func(t *testing.T, r slides.Run) {
			if r.Href != "https://example.com/" || !r.Style.Underline || !sameColor(r.Style.Color, rgb(0x0000FF)) {
				t.Errorf("run %+v", r)
			}
		}},
		{"fields", textBox("TB", 0, 0, 1, 1, `<a:bodyPr/><a:p><a:fld id="{1}" type="slidenum"><a:t>4</a:t></a:fld></a:p>`), func(t *testing.T, r slides.Run) {
			if r.Field != slides.FieldSlideNumber || r.Text != "4" {
				t.Errorf("run %+v", r)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, _ := readDeck(t, testDeck{slides: []testSlide{{
				tree: tc.tree,
				rels: `<Relationship Id="rIdH" Type="` + tRelLink + `" Target="https://example.com/" TargetMode="External"/>`,
			}}})
			shapes := doc.Slides[0].Shapes
			if len(shapes) != 1 || shapes[0].Text == nil || len(shapes[0].Text.Paragraphs) == 0 || len(shapes[0].Text.Paragraphs[0].Runs) == 0 {
				t.Fatalf("shapes %+v", shapes)
			}
			tc.check(t, shapes[0].Text.Paragraphs[0].Runs[0])
		})
	}
}

func TestText_ColorMapOverride(t *testing.T) {
	t.Parallel()
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{
		tree:  textBox("TB", 0, 0, 1, 1, para("x")),
		after: `<p:clrMapOvr><a:overrideClrMapping bg1="dk1" tx1="lt1" bg2="dk2" tx2="lt2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/></p:clrMapOvr>`,
	}}})
	if c := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs[0].Style.Color; !sameColor(c, rgb(0xFFFFFF)) {
		t.Errorf("tx1 maps to lt1: %+v", c)
	}
}

func TestText_ParagraphsAndBullets(t *testing.T) {
	t.Parallel()
	body := func(p string) string {
		return phShape("Content Placeholder 2", "", 1, 0, 0, 0, 0, `<a:bodyPr/><a:lstStyle/>`+p)
	}
	for _, tc := range []struct {
		name  string
		p     string
		check func(t *testing.T, p slides.Paragraph)
	}{
		{"master bullet and indents", `<a:p><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			b := p.Bullet
			if b == nil || b.Kind != slides.BulletChar || b.Char != "•" || !slices.Equal(b.Families, []string{"Arial"}) {
				t.Fatalf("bullet %+v", b)
			}
			if p.MarginLeft != 27 || p.Indent != -27 || p.SpaceBeforePct != 0.2 || p.Align != css.AlignLeft {
				t.Errorf("paragraph %+v", p)
			}
		}},
		{"buNone removes it", `<a:p><a:pPr><a:buNone/></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.Bullet != nil {
				t.Errorf("bullet %+v", p.Bullet)
			}
		}},
		{"numbering with colour and size", `<a:p><a:pPr><a:buClr><a:srgbClr val="FF0000"/></a:buClr><a:buSzPct val="75000"/><a:buAutoNum type="romanUcPeriod" startAt="3"/></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			b := p.Bullet
			if b == nil || b.Kind != slides.BulletNumber || b.Format != "romanUcPeriod" || b.StartAt != 3 || b.Scale != 0.75 || !sameColor(b.Color, rgb(0xFF0000)) {
				t.Errorf("bullet %+v", b)
			}
		}},
		{"numbering without a start continues the count", `<a:p><a:pPr><a:buAutoNum type="arabicPeriod"/></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if b := p.Bullet; b == nil || b.Kind != slides.BulletNumber || b.StartAt != 0 {
				t.Errorf("bullet %+v", b)
			}
		}},
		{"empty paragraph has no bullet", `<a:p><a:endParaRPr sz="1200"/></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.Bullet != nil || p.Style.Size != 12 || len(p.Runs) != 0 {
				t.Errorf("paragraph %+v", p)
			}
		}},
		{"spacing, alignment, tabs, direction", `<a:p><a:pPr algn="ctr" rtl="1" marR="12700"><a:lnSpc><a:spcPct val="150000"/></a:lnSpc><a:spcBef><a:spcPts val="600"/></a:spcBef><a:spcAft><a:spcPct val="50%"/></a:spcAft><a:tabLst><a:tab pos="914400"/></a:tabLst></a:pPr><a:r><a:t>x</a:t></a:r><a:br/><a:r><a:t>y</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.Align != css.AlignCenter || !p.RightToLeft || p.MarginRight != 1 || p.LineSpacing != 1.5 || p.SpaceBefore != 6 || p.SpaceAfterPct != 0.5 || !slices.Equal(p.TabStops, []float64{72, 27}) {
				t.Errorf("paragraph %+v", p)
			}
			if len(p.Runs) != 3 || !p.Runs[1].Break {
				t.Errorf("runs %+v", p.Runs)
			}
		}},
		// Only a hanging indent makes a stop (the master's 27 points does
		// in the case above).
		{"no hanging indent, no stop", `<a:p><a:pPr marL="0" indent="0"/><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if len(p.TabStops) != 0 {
				t.Errorf("tab stops %v", p.TabStops)
			}
		}},
		{"a bullet of several characters draws the first", `<a:p><a:pPr><a:buChar char="••"/></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.Bullet == nil || p.Bullet.Char != "•" {
				t.Errorf("bullet %+v", p.Bullet)
			}
		}},
		{"a bullet no level gives a face follows the text's face", `<a:p><a:pPr><a:buChar char="-"/></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.Bullet == nil || p.Bullet.Char != "-" || len(p.Bullet.Families) != 0 {
				t.Errorf("bullet %+v", p.Bullet)
			}
		}},
		{"dist distributes as PowerPoint", `<a:p><a:pPr algn="dist"/><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.Align != css.AlignJustifyAll || p.Justify != css.JustifyDistributeCapped {
				t.Errorf("align %v, justify %v", p.Align, p.Justify)
			}
		}},
		{"thaiDist justifies as PowerPoint, the last line at the start", `<a:p><a:pPr algn="thaiDist"/><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.Align != css.AlignJustify {
				t.Errorf("align %v, want justify", p.Align)
			}
		}},
		{"font alignment", `<a:p><a:pPr fontAlgn="ctr"/><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.FontAlign != slides.FontAlignCenter {
				t.Errorf("font alignment %v, want centre", p.FontAlign)
			}
		}},
		{"exact line spacing", `<a:p><a:pPr><a:lnSpc><a:spcPts val="2400"/></a:lnSpc></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`, func(t *testing.T, p slides.Paragraph) {
			if p.LineSpacingPoints != 24 {
				t.Errorf("paragraph %+v", p)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := oneSlide(t, title("T")+body(tc.p))
			sh := shapeNamed(s.Shapes, "Content Placeholder 2")
			if tc.name == "empty paragraph has no bullet" || strings.Contains(tc.name, "text's face") {
				// An empty placeholder prints nothing: read a text box.
				s = oneSlide(t, textBox("TB", 0, 0, 1, 1, `<a:bodyPr/>`+tc.p))
				sh = s.Shapes[0]
			}
			if sh == nil || sh.Text == nil || len(sh.Text.Paragraphs) != 1 {
				t.Fatalf("shape %+v", sh)
			}
			tc.check(t, sh.Text.Paragraphs[0])
		})
	}
}

func TestText_BodyProperties(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, bodyPr string
		check        func(t *testing.T, b *slides.TextBody)
	}{
		{"defaults", `<a:bodyPr/>`, func(t *testing.T, b *slides.TextBody) {
			if b.Insets != [4]float64{3.6, 7.2, 3.6, 7.2} || b.Anchor != slides.AnchorTop || !b.Wrap || b.Autofit != slides.AutofitNone {
				t.Errorf("body %+v", b)
			}
		}},
		{"set", `<a:bodyPr lIns="0" tIns="12700" rIns="25400" bIns="38100" anchor="b" wrap="none" numCol="2" spcCol="127000" vert="vert270" rtlCol="1"><a:normAutofit fontScale="62500" lnSpcReduction="20000"/></a:bodyPr>`, func(t *testing.T, b *slides.TextBody) {
			if b.Insets != [4]float64{1, 2, 3, 0} || b.Anchor != slides.AnchorBottom || b.Wrap || b.Columns != 2 || b.ColumnGap != 10 || b.Vertical != css.SidewaysLR || !b.ColumnsRightToLeft || b.RightToLeft {
				t.Errorf("body %+v", b)
			}
			if b.Autofit != slides.AutofitShrink || !b.SavedFit || b.FontScale != 0.625 || b.SpacingReduction != 0.2 {
				t.Errorf("autofit %+v", b)
			}
		}},
		{"stacked from the left", `<a:bodyPr vert="wordArtVert"/>`, func(t *testing.T, b *slides.TextBody) {
			if b.Vertical != css.VerticalLR || !b.Stacked {
				t.Errorf("body %+v", b)
			}
		}},
		{"stacked from the right", `<a:bodyPr vert="wordArtVertRtl"/>`, func(t *testing.T, b *slides.TextBody) {
			if b.Vertical != css.VerticalRL || !b.Stacked {
				t.Errorf("body %+v", b)
			}
		}},
		{"East Asian vertical text, not stacked", `<a:bodyPr vert="eaVert"/>`, func(t *testing.T, b *slides.TextBody) {
			if b.Vertical != css.VerticalRL || b.Stacked {
				t.Errorf("body %+v", b)
			}
		}},
		{"a clipped overflow", `<a:bodyPr vertOverflow="clip"/>`, func(t *testing.T, b *slides.TextBody) {
			if !b.Clip {
				t.Errorf("body %+v", b)
			}
		}},
		{"an overflow", `<a:bodyPr vertOverflow="overflow"/>`, func(t *testing.T, b *slides.TextBody) {
			if b.Clip {
				t.Errorf("body %+v", b)
			}
		}},
		{"a block centred horizontally", `<a:bodyPr anchorCtr="1"/>`, func(t *testing.T, b *slides.TextBody) {
			if b.HorizontalAnchor != slides.HorizontalCenter {
				t.Errorf("body %+v", b)
			}
		}},
		{"text turned in its shape", `<a:bodyPr rot="720000"/>`, func(t *testing.T, b *slides.TextBody) {
			if b.Rotation != 12 {
				t.Errorf("rotation %v, want 12 degrees", b.Rotation)
			}
		}},
		{"a block not centred", `<a:bodyPr anchorCtr="0"/>`, func(t *testing.T, b *slides.TextBody) {
			if b.HorizontalAnchor != slides.HorizontalStart {
				t.Errorf("body %+v", b)
			}
		}},
		{"a shape fit to its text keeps its box", `<a:bodyPr anchor="ctr"><a:spAutoFit/></a:bodyPr>`, func(t *testing.T, b *slides.TextBody) {
			if b.Autofit != slides.AutofitNone || b.Anchor != slides.AnchorMiddle {
				t.Errorf("body %+v", b)
			}
		}},
		{"a warped text set on one line a paragraph", `<a:bodyPr wrap="square"><a:prstTxWarp prst="textArchUp"><a:avLst/></a:prstTxWarp></a:bodyPr>`, func(t *testing.T, b *slides.TextBody) {
			if b.Wrap || b.Warp == nil {
				t.Errorf("wrap %v, warp %+v; want a warp that does not wrap", b.Wrap, b.Warp)
			}
		}},
		{"an unwarped text keeps its wrap", `<a:bodyPr wrap="square"><a:prstTxWarp prst="textNoShape"><a:avLst/></a:prstTxWarp></a:bodyPr>`, func(t *testing.T, b *slides.TextBody) {
			if !b.Wrap {
				t.Error("textNoShape stopped the lines wrapping")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := oneSlide(t, textBox("TB", 0, 0, 914400, 914400, tc.bodyPr+`<a:p><a:r><a:t>x</a:t></a:r></a:p>`))
			tc.check(t, s.Shapes[0].Text)
		})
	}
	// A placeholder inherits its master's body properties attribute by
	// attribute: the master title is anchored in the middle and shrinks.
	s := oneSlide(t, title("T"))
	if b := s.Shapes[0].Text; b.Anchor != slides.AnchorMiddle || b.Autofit != slides.AutofitShrink {
		t.Errorf("title body %+v", b)
	}
}

func TestText_OrphanPlaceholder(t *testing.T) {
	t.Parallel()
	doc, _ := readDeck(t, testDeck{
		layoutTree: phShape("Title 1", "title", -1, 0, 0, 0, 0, para("x")),
		slides: []testSlide{{tree: phShape("Orphan", "body", 99, 0, 0, 12700, 12700, para("x")) +
			phShape("Nowhere", "body", 4294967295, 0, 0, 12700, 12700, para("x"))}},
	})
	// A placeholder its layout lacks takes its master's style for its type
	// alone, and so does one of the index looked up nowhere.
	if p := doc.Slides[0].Shapes[0].Text.Paragraphs[0]; p.Bullet == nil || p.Runs[0].Style.Size != 32 {
		t.Errorf("an orphan body placeholder: %+v", p)
	}
	if p := doc.Slides[0].Shapes[1].Text.Paragraphs[0]; p.Bullet == nil || p.MarginLeft != 27 || p.Runs[0].Style.Size != 32 {
		t.Errorf("a placeholder looked up nowhere: %+v", p)
	}
	// One that places itself nowhere takes the place of its type's
	// placeholder in the master, its layout having none, and that one's
	// body properties, but no placeholder of another type.
	doc, _ = readDeck(t, testDeck{
		layoutTree: phShape("Footer", "ftr", -1, 0, 0, 12700, 12700, para("x")),
		slides: []testSlide{{tree: phShape("Title", "title", 4294967295, 0, 0, 0, 0, para("x")) +
			phShape("Body", "body", 4294967295, 0, 0, 12700, 12700, para("x"))}},
	})
	shapes := doc.Slides[0].Shapes
	if len(shapes) != 2 || math.Abs(shapes[0].Box.Y-21.625) > 0.01 || shapes[0].Text.Anchor != slides.AnchorMiddle {
		t.Fatalf("title %+v, want at the master title's place, anchored in the middle", shapes[0])
	}
	if shapes[1].Text.Anchor != slides.AnchorTop {
		t.Errorf("body anchored %v, want at the top as the master body", shapes[1].Text.Anchor)
	}
}

// TestText_DateFieldFormats locks the formats of the date and time
// fields (ECMA-376 Part 1, 21.1.2.2.4 fld type) in the language of their
// run: every field PowerPoint was read printing in eight languages, and
// the rules a language it was not read in takes.
//
// # Corpus evidence
//
//   - probe, pptx: datelang-runs.pptx prints in PowerPoint on 4 December
//     2026 at 18:04:53 the strings of printed, slide by slide.
//   - probe, pptx: pptdates2-languages.pptx prints in PowerPoint on 5
//     December 2026 at 09:58:22 the strings of printed2, slide by slide,
//     and at 16:08:20 the times of afternoon2.
//   - probe, pptx: pptdates3-languages.pptx prints in PowerPoint on 5
//     December 2026 at 15:47:40 the strings of printed3, slide by slide,
//     and at 16:08:26 those of afternoon3.
//   - probe, pptx: pptbidi5-languages.pptx prints in PowerPoint for the
//     web on 6 December 2026 at 08:00 the strings of morning6.
//   - probe, pptx: pptdates4-languages.pptx prints in PowerPoint for the
//     web on 7 December 2026 at 16:41:54 the strings of printed7, a
//     language a slide; pptbidi7-runs.pptx at 16:34 those of afternoon7.
//   - litho/pptx: text-fields prints in PowerPoint on 2 December 2026 at
//     7:08:28 the en-US strings of early, and "02.12.2026" for the
//     datetime1 field of a de-DE run.
//   - libreoffice/pptx: sd/numfmt.pptx prints in PowerPoint en-IN's
//     datetime12 and datetime13 with an hour of one digit.
func TestText_DateFieldFormats(t *testing.T) {
	format := func(t *testing.T, typ, lang string, at time.Time) string {
		t.Helper()
		code, loc := dateFormat(typ, fieldLocale("", lang), at)
		if code == "" {
			return ""
		}
		f, err := numfmt.Parse(code)
		if err != nil {
			t.Fatalf("%s %s: %v", typ, lang, err)
		}
		serial := float64(at.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC))) / float64(24*time.Hour)
		return f.WithLocale(loc).Apply(numfmt.Value{Kind: numfmt.Number, Number: serial}).Text
	}
	printed := map[string]map[string]string{
		"en-US": {
			"datetime":          "12/4/2026",
			"datetime1":         "12/4/2026",
			"datetime2":         "Friday, December 4, 2026",
			"datetime3":         "4 December 2026",
			"datetime4":         "December 4, 2026",
			"datetime5":         "4-Dec-26",
			"datetime6":         "December 26",
			"datetime7":         "Dec-26",
			"datetime8":         "12/4/2026 6:04 PM",
			"datetime9":         "12/4/2026 6:04:53 PM",
			"datetime10":        "18:04",
			"datetime11":        "18:04:53",
			"datetime12":        "6:04 PM",
			"datetime13":        "6:04:53 PM",
			"datetimeFigureOut": "12/4/2026",
		},
		"de-DE": {
			"datetime":          "04.12.2026",
			"datetime1":         "04.12.2026",
			"datetime2":         "Freitag, 4. Dezember 2026",
			"datetime3":         "04/12/26",
			"datetime4":         "4. Dezember 2026",
			"datetime5":         "26-12-04",
			"datetime6":         "Dezember 26",
			"datetime7":         "Dez-26",
			"datetime8":         "04.12.2026 18:04",
			"datetime9":         "04.12.2026 18:04:53",
			"datetime10":        "18:04",
			"datetime11":        "18:04:53",
			"datetime12":        "6:04",
			"datetime13":        "6:04:53",
			"datetimeFigureOut": "04.12.2026",
		},
		"fr-FR": {
			"datetime":          "04/12/2026",
			"datetime1":         "04/12/2026",
			"datetime2":         "vendredi 4 décembre 2026",
			"datetime3":         "04.12.26",
			"datetime4":         "4 décembre 2026",
			"datetime5":         "4-déc.-26",
			"datetime6":         "décembre 26",
			"datetime7":         "déc.-26",
			"datetime8":         "04/12/2026 18:04",
			"datetime9":         "04/12/2026 18:04:53",
			"datetime10":        "18:04",
			"datetime11":        "18:04:53",
			"datetime12":        "6:04",
			"datetime13":        "6:04:53",
			"datetimeFigureOut": "04/12/2026",
		},
		"en-GB": {
			"datetime":          "04/12/2026",
			"datetime1":         "04/12/2026",
			"datetime2":         "Friday, 04 December 2026",
			"datetime3":         "4 December, 2026",
			"datetime4":         "04 December 2026",
			"datetime5":         "4-Dec-26",
			"datetime6":         "December 26",
			"datetime7":         "Dec-26",
			"datetime8":         "04/12/2026 18:04",
			"datetime9":         "04/12/2026 18:04:53",
			"datetime10":        "18:04",
			"datetime11":        "18:04:53",
			"datetime12":        "6:04 PM",
			"datetime13":        "6:04:53 PM",
			"datetimeFigureOut": "04/12/2026",
		},
		"es-ES": {
			"datetime":          "04/12/2026",
			"datetime1":         "04/12/2026",
			"datetime2":         "viernes, 4 de diciembre de 2026",
			"datetime3":         "04.12.26",
			"datetime4":         "4 de diciembre de 2026",
			"datetime5":         "4-dic.-26",
			"datetime6":         "diciembre de 2026",
			"datetime7":         "dic.-26",
			"datetime8":         "04/12/2026 18:04",
			"datetime9":         "04/12/2026 18:04:53",
			"datetime10":        "18:04",
			"datetime11":        "18:04:53",
			"datetime12":        "6:04",
			"datetime13":        "6:04:53",
			"datetimeFigureOut": "04/12/2026",
		},
		"ru-RU": {
			"datetime":          "04.12.2026",
			"datetime1":         "04.12.2026",
			"datetime2":         "пятница, 4 декабря 2026 г.",
			"datetime3":         "04/12/26",
			"datetime4":         "4 декабря 2026 г.",
			"datetime5":         "4-дек-26",
			"datetime6":         "декабрь 26",
			"datetime7":         "дек-26",
			"datetime8":         "04.12.2026 18:04",
			"datetime9":         "04.12.2026 18:04:53",
			"datetime10":        "18:04",
			"datetime11":        "18:04:53",
			"datetime12":        "6:04",
			"datetime13":        "6:04:53",
			"datetimeFigureOut": "04.12.2026",
		},
		"ja-JP": {
			"datetime":          "12/4/2026",
			"datetime1":         "12/4/2026",
			"datetime2":         "Friday, December 4, 2026",
			"datetime3":         "令和8年12月4日",
			"datetime4":         "2026年12月4日",
			"datetime5":         "4-Dec-26",
			"datetime6":         "令和8年12月",
			"datetime7":         "令和八年十二月四日",
			"datetime8":         "26/12/4 18時4分",
			"datetime9":         "26/12/4 18時4分53秒",
			"datetime10":        "18:04",
			"datetime11":        "18:04:53",
			"datetime12":        "18時4分",
			"datetime13":        "18時4分53秒",
			"datetimeFigureOut": "12/4/2026",
		},
		"en-IN": {
			"datetime":          "04-12-2026",
			"datetime1":         "04-12-2026",
			"datetime2":         "Friday, 04 December 2026",
			"datetime3":         "4 December 2026",
			"datetime4":         "04 December 2026",
			"datetime5":         "4-Dec-26",
			"datetime6":         "December 26",
			"datetime7":         "Dec-26",
			"datetime8":         "04-12-2026 18:04",
			"datetime9":         "04-12-2026 18:04:53",
			"datetime10":        "18:04",
			"datetime11":        "18:04:53",
			"datetime12":        "6:04 PM",
			"datetime13":        "6:04:53 PM",
			"datetimeFigureOut": "04-12-2026",
		},
	}
	// The second print, in the morning of a day below ten. "X" is the
	// text the field saved, which PowerPoint prints for zh-CN datetime3
	// and litho replaces by the date in Chinese numerals.
	printed2 := map[string]map[string]string{
		"it-IT": {
			"datetime":          "05/12/2026",
			"datetime1":         "05/12/2026",
			"datetime2":         "sabato 5 dicembre 2026",
			"datetime3":         "dic. ’26",
			"datetime4":         "5 dicembre 2026",
			"datetime5":         "5-12.-26",
			"datetime6":         "dicembre ’26",
			"datetime7":         "dic-26",
			"datetime8":         "05/12/2026 09:58",
			"datetime9":         "05/12/2026 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58",
			"datetime13":        "9:58:22",
			"datetimeFigureOut": "05/12/2026",
		},
		"pt-BR": {
			"datetime":          "05/12/2026",
			"datetime1":         "05/12/2026",
			"datetime2":         "sábado, 5 de dezembro de 2026",
			"datetime3":         "05.12.26",
			"datetime4":         "5 de dezembro de 2026",
			"datetime5":         "5-dez-26",
			"datetime6":         "dezembro de 26",
			"datetime7":         "dez-26",
			"datetime8":         "05/12/2026 09:58",
			"datetime9":         "05/12/2026 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58",
			"datetime13":        "9:58:22",
			"datetimeFigureOut": "05/12/2026",
		},
		"pt-PT": {
			"datetime":          "05/12/2026",
			"datetime1":         "05/12/2026",
			"datetime2":         "sábado, 5 de dezembro de 2026",
			"datetime3":         "05.12.26",
			"datetime4":         "5 de dezembro de 2026",
			"datetime5":         "5-dez-26",
			"datetime6":         "dezembro de 26",
			"datetime7":         "dez-26",
			"datetime8":         "05/12/2026 09:58",
			"datetime9":         "05/12/2026 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58",
			"datetime13":        "9:58:22",
			"datetimeFigureOut": "05/12/2026",
		},
		"nl-NL": {
			"datetime":          "5-12-2026",
			"datetime1":         "5-12-2026",
			"datetime2":         "zaterdag 5 december 2026",
			"datetime3":         "5/12/26",
			"datetime4":         "5 december 2026",
			"datetime5":         "5-dec-26",
			"datetime6":         "december ’26",
			"datetime7":         "dec-26",
			"datetime8":         "5-12-2026 09:58",
			"datetime9":         "5-12-2026 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58",
			"datetime13":        "9:58:22",
			"datetimeFigureOut": "5-12-2026",
		},
		"pl-PL": {
			"datetime":          "05.12.2026",
			"datetime1":         "05.12.2026",
			"datetime2":         "sobota, 5 grudnia 2026",
			"datetime3":         "05/12/26",
			"datetime4":         "5 grudnia 2026",
			"datetime5":         "5-gru-26",
			"datetime6":         "grudzień 26",
			"datetime7":         "gru-26",
			"datetime8":         "05.12.2026 09:58",
			"datetime9":         "05.12.2026 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58 AM",
			"datetime13":        "9:58:22 AM",
			"datetimeFigureOut": "05.12.2026",
		},
		"hu-HU": {
			"datetime":          "2026. 12. 05.",
			"datetime1":         "2026. 12. 05.",
			"datetime2":         "2026. december 5., szombat",
			"datetime3":         "’26 dec.",
			"datetime4":         "2026. december 5.",
			"datetime5":         "26-dec.-5",
			"datetime6":         "’26 december",
			"datetime7":         "dec.-26",
			"datetime8":         "2026. 12. 05. 9:58",
			"datetime9":         "2026. 12. 05. 9:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "de. 9:58",
			"datetime13":        "de. 9:58:22",
			"datetimeFigureOut": "2026. 12. 05.",
		},
		"tr-TR": {
			"datetime":          "5.12.2026",
			"datetime1":         "5.12.2026",
			"datetime2":         "5 Aralık 2026 Cumartesi",
			"datetime3":         "5/12/26",
			"datetime4":         "5 Aralık 2026",
			"datetime5":         "5-Ara-26",
			"datetime6":         "Aralık 26",
			"datetime7":         "Ara-26",
			"datetime8":         "5.12.2026 09:58",
			"datetime9":         "5.12.2026 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58 ÖÖ",
			"datetime13":        "9:58:22 ÖÖ",
			"datetimeFigureOut": "5.12.2026",
		},
		"cs-CZ": {
			"datetime":          "05.12.2026",
			"datetime1":         "05.12.2026",
			"datetime2":         "sobota 5. prosince 2026",
			"datetime3":         "05/12/26",
			"datetime4":         "5. prosince 2026",
			"datetime5":         "5-pro-26",
			"datetime6":         "prosinec ’26",
			"datetime7":         "pro-26",
			"datetime8":         "05.12.2026 9:58",
			"datetime9":         "05.12.2026 9:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58 dop.",
			"datetime13":        "9:58:22 dop.",
			"datetimeFigureOut": "05.12.2026",
		},
		"sv-SE": {
			"datetime":          "2026-12-05",
			"datetime1":         "2026-12-05",
			"datetime2":         "lördag den 5 december 2026",
			"datetime3":         "26-12-05",
			"datetime4":         "5 december 2026",
			"datetime5":         "5 dec -26",
			"datetime6":         "december 2026",
			"datetime7":         "den 5 december 2026",
			"datetime8":         "2026-12-05 09:58",
			"datetime9":         "26-12-05 09:58",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9.58",
			"datetime13":        "9.58",
			"datetimeFigureOut": "2026-12-05",
		},
		"de-AT": {
			"datetime":          "05.12.2026",
			"datetime1":         "05.12.2026",
			"datetime2":         "Samstag, 5. Dezember 2026",
			"datetime3":         "05/12/26",
			"datetime4":         "5. Dezember 2026",
			"datetime5":         "26-12-05",
			"datetime6":         "Dezember 26",
			"datetime7":         "Dez-26",
			"datetime8":         "05.12.2026 09:58",
			"datetime9":         "05.12.2026 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58 AM",
			"datetime13":        "9:58:22 AM",
			"datetimeFigureOut": "05.12.2026",
		},
		"de-CH": {
			"datetime":          "05.12.2026",
			"datetime1":         "05.12.2026",
			"datetime2":         "Samstag, 5. Dezember 2026",
			"datetime3":         "05/12/26",
			"datetime4":         "5. Dezember 2026",
			"datetime5":         "26-12-05",
			"datetime6":         "Dezember 26",
			"datetime7":         "Dez-26",
			"datetime8":         "05.12.2026 09:58",
			"datetime9":         "05.12.2026 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58 AM",
			"datetime13":        "9:58:22 AM",
			"datetimeFigureOut": "05.12.2026",
		},
		"fr-CA": {
			"datetime":          "2026-12-05",
			"datetime1":         "2026-12-05",
			"datetime2":         "samedi, 5 décembre 2026",
			"datetime3":         "26/12/05",
			"datetime4":         "5 décembre 2026",
			"datetime5":         "26-déc.-5",
			"datetime6":         "décembre 26",
			"datetime7":         "déc.-26",
			"datetime8":         "2026-12-05 09:58",
			"datetime9":         "2026-12-05 09:58:22",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58",
			"datetime13":        "9:58:22",
			"datetimeFigureOut": "2026-12-05",
		},
		"es-MX": {
			"datetime":          "05/12/2026",
			"datetime1":         "05/12/2026",
			"datetime2":         "sábado, 5 de diciembre de 2026",
			"datetime3":         "05.12.26",
			"datetime4":         "5 de diciembre de 2026",
			"datetime5":         "5-dic.-26",
			"datetime6":         "diciembre de 2026",
			"datetime7":         "dic.-26",
			"datetime8":         "05/12/2026 09:58 a. m.",
			"datetime9":         "05/12/2026 09:58:22 a. m.",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58 a. m.",
			"datetime13":        "9:58:22 a. m.",
			"datetimeFigureOut": "05/12/2026",
		},
		"en-AU": {
			"datetime":          "5/12/2026",
			"datetime1":         "5/12/2026",
			"datetime2":         "Saturday, 5 December 2026",
			"datetime3":         "5 December, 2026",
			"datetime4":         "5 December 2026",
			"datetime5":         "5-Dec-26",
			"datetime6":         "December 26",
			"datetime7":         "Dec-26",
			"datetime8":         "5/12/2026 9:58 AM",
			"datetime9":         "5/12/2026 9:58:22 AM",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "9:58 AM",
			"datetime13":        "9:58:22 AM",
			"datetimeFigureOut": "5/12/2026",
		},
		"zh-CN": {
			"datetime":          "12/5/2026",
			"datetime1":         "12/5/2026",
			"datetime2":         "2026年12月5日",
			"datetime3":         "X",
			"datetime4":         "2026年12月5日星期六",
			"datetime5":         "5-Dec-26",
			"datetime6":         "2026年12月",
			"datetime7":         "Dec-26",
			"datetime8":         "2026年12月5日9时58分",
			"datetime9":         "12/5/2026 9:58:22 AM",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "上午9时58分",
			"datetime13":        "上午9时58分22秒",
			"datetimeFigureOut": "12/5/2026",
		},
		"ko-KR": {
			"datetime":          "12/5/2026",
			"datetime1":         "12/5/2026",
			"datetime2":         "2026년 12월 5일 토요일",
			"datetime3":         "단기 4359년 12월 5일",
			"datetime4":         "2026년 12월 5일",
			"datetime5":         "5-Dec-26",
			"datetime6":         "2026년 12월",
			"datetime7":         "단기 4359년 12월",
			"datetime8":         "12/5/2026 9:58 AM",
			"datetime9":         "12/5/2026 9:58:22 AM",
			"datetime10":        "09:58",
			"datetime11":        "09:58:22",
			"datetime12":        "오전 9시 58분",
			"datetime13":        "오전 9시 58분 22초",
			"datetimeFigureOut": "12/5/2026",
		},
	}
	// The third print, in the afternoon. The fields of Arabic and Hebrew
	// are their text in reading order, which the print shows laid out
	// right to left ([TestText_RunEmbeddingOrdersTheLine]); "X" is the
	// text the field saved, which PowerPoint prints for zh-TW datetime3.
	printed3 := map[string]map[string]string{
		"zh-TW": {
			"datetime":          "12/5/2026",
			"datetime1":         "12/5/2026",
			"datetime2":         "2026年12月5日",
			"datetime3":         "X",
			"datetime4":         "2026年12月5日星期六",
			"datetime5":         "5-Dec-26",
			"datetime6":         "二○二六年十二月五日星期六",
			"datetime7":         "二○二六年十二月五日星期六",
			"datetime8":         "二○二六年十二月五日",
			"datetime9":         "二○二六年十二月五日星期六",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47 PM",
			"datetime13":        "3:47:40 PM",
			"datetimeFigureOut": "12/5/2026",
		},
		"ar-SA": {
			"datetime":          "25/06/1448",
			"datetime1":         "25/06/1448",
			"datetime2":         "السبت، 25 جمادى الثانية، 1448",
			"datetime3":         "25 جمادى الثانية، 1448",
			"datetime4":         "25/06/48",
			"datetime5":         "25-06-1448",
			"datetime6":         "25-جمادى الثانية-48",
			"datetime7":         "25 جمادى الثانية 1448",
			"datetime8":         "05 كانون الأول، 26",
			"datetime9":         "5 كانون الأول 2026",
			"datetime10":        "السبت، 05 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "05/12/2026 03:47 م",
			"datetime13":        "5-كانون الأول-26",
			"datetimeFigureOut": "25/06/1448",
		},
		"he-IL": {
			"datetime":          `כ"ה/כסלו/תשפ"ז`,
			"datetime1":         `כ"ה/כסלו/תשפ"ז`,
			"datetime2":         `שבת כ"ה כסלו תשפ"ז`,
			"datetime3":         `כ"ה כסלו תשפ"ז`,
			"datetime4":         `כ"ה.כסלו.תשפ"ז`,
			"datetime5":         `כ"ה/כסלו/תשפ"ז 15:47`,
			"datetime6":         `כ"ה-כסלו-תשפ"ז`,
			"datetime7":         `כ"ה/כסלו/תשפ"ז 15:47:40`,
			"datetime8":         "05 דצמבר 26",
			"datetime9":         "5 דצמבר, 2026",
			"datetime10":        "דצמבר 26",
			"datetime11":        "שבת 05 דצמבר 2026",
			"datetime12":        "05/12/2026 15:47",
			"datetime13":        "05.12.2026",
			"datetimeFigureOut": `כ"ה/כסלו/תשפ"ז`,
		},
		"da-DK": {
			"datetime":          "05-12-2026",
			"datetime1":         "05-12-2026",
			"datetime2":         "5. december 2026",
			"datetime3":         "05.12.2026",
			"datetime4":         "26-12-05",
			"datetime5":         "december 2026",
			"datetime6":         "5.12.2026",
			"datetime7":         "05/12 2026",
			"datetime8":         "05-12-2026 15:47",
			"datetime9":         "05-12-2026 15:47:40",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47",
			"datetime13":        "3:47:40",
			"datetimeFigureOut": "05-12-2026",
		},
		"nb-NO": {
			"datetime":          "05.12.2026",
			"datetime1":         "05.12.2026",
			"datetime2":         "lørdag 5. desember 2026",
			"datetime3":         "2026.12.05",
			"datetime4":         "5. desember 2026",
			"datetime5":         "5. des. 2026",
			"datetime6":         "desember 26",
			"datetime7":         "5. des.",
			"datetime8":         "05.12.2026 15:47",
			"datetime9":         "05.12.2026 15:47:40",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47 p.m.",
			"datetime13":        "3:47:40 p.m.",
			"datetimeFigureOut": "05.12.2026",
		},
		"fi-FI": {
			"datetime":          "5.12.2026",
			"datetime1":         "5.12.2026",
			"datetime2":         "lauantai 5. joulukuu 2026",
			"datetime3":         "5/12/26",
			"datetime4":         "5. joulukuu 2026",
			"datetime5":         "5-jouluk-26",
			"datetime6":         "joulukuu 26",
			"datetime7":         "jouluk-26",
			"datetime8":         "5.12.2026 15.47",
			"datetime9":         "5.12.2026 15.47.40",
			"datetime10":        "15.47",
			"datetime11":        "15.47.40",
			"datetime12":        "3.47 ip.",
			"datetime13":        "3.47.40 ip.",
			"datetimeFigureOut": "5.12.2026",
		},
		"el-GR": {
			"datetime":          "5/12/2026",
			"datetime1":         "5/12/2026",
			"datetime2":         "Σάββατο, 5 Δεκεμβρίου 2026",
			"datetime3":         "5.12.26",
			"datetime4":         "5 Δεκεμβρίου 2026",
			"datetime5":         "5-Δεκ-26",
			"datetime6":         "Δεκέμβριος 26",
			"datetime7":         "Δεκ-26",
			"datetime8":         "5/12/2026 3:47 μμ",
			"datetime9":         "5/12/2026 3:47:40 μμ",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47 μμ",
			"datetime13":        "3:47:40 μμ",
			"datetimeFigureOut": "5/12/2026",
		},
		"uk-UA": {
			"datetime":          "05.12.2026",
			"datetime1":         "05.12.2026",
			"datetime2":         "субота, 5 грудня 2026 р.",
			"datetime3":         "05/12/26",
			"datetime4":         "5 грудня 2026 р.",
			"datetime5":         "5-гру-26",
			"datetime6":         "грудень 26 р",
			"datetime7":         "гру-26",
			"datetime8":         "05.12.2026 15:47",
			"datetime9":         "05.12.2026 15:47:40",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47",
			"datetime13":        "3:47:40",
			"datetimeFigureOut": "05.12.2026",
		},
		"ro-RO": {
			"datetime":          "05.12.2026",
			"datetime1":         "05.12.2026",
			"datetime2":         "sâmbătă, 5 decembrie 2026",
			"datetime3":         "05/12/26",
			"datetime4":         "5 decembrie 2026",
			"datetime5":         "5-dec.-26",
			"datetime6":         "decembrie 26",
			"datetime7":         "dec.-26",
			"datetime8":         "05.12.2026 15:47",
			"datetime9":         "05.12.2026 15:47:40",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47 p.m.",
			"datetime13":        "3:47:40 p.m.",
			"datetimeFigureOut": "05.12.2026",
		},
		"th-TH": {
			"datetime":          "05/12/69",
			"datetime1":         "05/12/69",
			"datetime2":         "วันเสาร์ที่ 5 ธันวาคม พ.ศ. 2569",
			"datetime3":         "5 ธันวาคม 2569",
			"datetime4":         "05 ธ.ค. 69",
			"datetime5":         "ธันวาคม 69",
			"datetime6":         "05/12/69 15:47 น.",
			"datetime7":         "05/12/69 15:47:40 น.",
			"datetime8":         "๐๕/๑๒/๖๙",
			"datetime9":         "วันเสาร์ที่ ๕ ธันวาคม พ.ศ. ๒๕๖๙",
			"datetime10":        "๕ ธันวาคม ๒๕๖๙",
			"datetime11":        "๕ ธ.ค. ๖๙",
			"datetime12":        "๐๕/๑๒/๖๙ ๑๕:๔๗ น.",
			"datetime13":        "๐๕/๑๒/๒๕๖๙ ๑๕:๔๗:๔๐ น.",
			"datetimeFigureOut": "05/12/69",
		},
		"vi-VN": {
			"datetime":          "05/12/2026",
			"datetime1":         "05/12/2026",
			"datetime2":         "Thứ Bảy, 05 Tháng Mười Hai 2026",
			"datetime3":         "05 Tháng Mười Hai 2026",
			"datetime4":         "05/12/26",
			"datetime5":         "5-Thg12-26",
			"datetime6":         "5-Tháng Mười Hai-26",
			"datetime7":         "Thg12-26",
			"datetime8":         "05/12/2026 3:47 CH",
			"datetime9":         "05/12/2026 3:47:40 CH",
			"datetime10":        "3:47 CH",
			"datetime11":        "3:47:40 CH",
			"datetime12":        "15:47",
			"datetime13":        "15:47:40",
			"datetimeFigureOut": "05/12/2026",
		},
		"id-ID": {
			"datetime":          "05/12/2026",
			"datetime1":         "05/12/2026",
			"datetime2":         "Sabtu, 05 Desember 2026",
			"datetime3":         "05.12.26",
			"datetime4":         "05 Desember 2026",
			"datetime5":         "5-Des-26",
			"datetime6":         "Desember 26",
			"datetime7":         "Des-26",
			"datetime8":         "05/12/2026 15.47",
			"datetime9":         "05/12/2026 15.47.40",
			"datetime10":        "15.47",
			"datetime11":        "15.47.40",
			"datetime12":        "3.47 PM",
			"datetime13":        "3.47.40 PM",
			"datetimeFigureOut": "05/12/2026",
		},
		"sk-SK": {
			"datetime":          "5. 12. 2026",
			"datetime1":         "5. 12. 2026",
			"datetime2":         "sobota 5. decembra 2026",
			"datetime3":         "5/12/26",
			"datetime4":         "5. decembra 2026",
			"datetime5":         "5-dec-26",
			"datetime6":         "december 26",
			"datetime7":         "dec-26",
			"datetime8":         "5. 12. 2026 15:47",
			"datetime9":         "5. 12. 2026 15:47:40",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47 PM",
			"datetime13":        "3:47:40 PM",
			"datetimeFigureOut": "5. 12. 2026",
		},
		"hi-IN": {
			"datetime":          "शनिवार, 14 अग्रहायन 1948",
			"datetime1":         "शनिवार, 14 अग्रहायन 1948",
			"datetime2":         "14 अग्रहायन 1948",
			"datetime3":         "१४/०९/१९४८",
			"datetime4":         "14-अग्रहायन-1948",
			"datetime5":         "१४ अग्रहायन. १९४८",
			"datetime6":         "१४/०९/४८ १५:४७",
			"datetime7":         "१५:४७ अपराह्न",
			"datetime8":         "०५/१२/२६",
			"datetime9":         "शनिवार, 5 दिसम्बर 2026",
			"datetime10":        "5-दिसम्बर-2026",
			"datetime11":        "दिसम्बर-२६",
			"datetime12":        "०५/१२/२६ १५:४७",
			"datetime13":        "१५:४७:४० अपराह्न",
			"datetimeFigureOut": "शनिवार, 14 अग्रहायन 1948",
		},
		"es-AR": {
			"datetime":          "5/12/2026",
			"datetime1":         "5/12/2026",
			"datetime2":         "sábado, 5 de diciembre de 2026",
			"datetime3":         "5.12.26",
			"datetime4":         "5 de diciembre de 2026",
			"datetime5":         "5-dic.-26",
			"datetime6":         "diciembre de 2026",
			"datetime7":         "dic.-26",
			"datetime8":         "5/12/2026 15:47",
			"datetime9":         "5/12/2026 15:47:40",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47 p. m.",
			"datetime13":        "3:47:40 p. m.",
			"datetimeFigureOut": "5/12/2026",
		},
		"en-CA": {
			"datetime":          "2026-12-05",
			"datetime1":         "2026-12-05",
			"datetime2":         "Saturday, December 5, 2026",
			"datetime3":         "5 December 2026",
			"datetime4":         "December 5, 2026",
			"datetime5":         "26-Dec-5",
			"datetime6":         "December 26",
			"datetime7":         "Dec-26",
			"datetime8":         "2026-12-05 3:47 PM",
			"datetime9":         "2026-12-05 3:47:40 PM",
			"datetime10":        "15:47",
			"datetime11":        "15:47:40",
			"datetime12":        "3:47 PM",
			"datetime13":        "3:47:40 PM",
			"datetimeFigureOut": "2026-12-05",
		},
	}
	afternoon2 := map[string][6]string{
		"it-IT": {"05/12/2026 16:08", "05/12/2026 16:08:20", "16:08", "16:08:20", "4:08", "4:08:20"},
		"pt-BR": {"05/12/2026 16:08", "05/12/2026 16:08:20", "16:08", "16:08:20", "4:08", "4:08:20"},
		"pt-PT": {"05/12/2026 16:08", "05/12/2026 16:08:20", "16:08", "16:08:20", "4:08", "4:08:20"},
		"nl-NL": {"5-12-2026 16:08", "5-12-2026 16:08:20", "16:08", "16:08:20", "4:08", "4:08:20"},
		"pl-PL": {"05.12.2026 16:08", "05.12.2026 16:08:20", "16:08", "16:08:20", "4:08 PM", "4:08:20 PM"},
		"hu-HU": {"2026. 12. 05. 16:08", "2026. 12. 05. 16:08:20", "16:08", "16:08:20", "du. 4:08", "du. 4:08:20"},
		"tr-TR": {"5.12.2026 16:08", "5.12.2026 16:08:20", "16:08", "16:08:20", "4:08 ÖS", "4:08:20 ÖS"},
		"cs-CZ": {"05.12.2026 16:08", "05.12.2026 16:08:20", "16:08", "16:08:20", "4:08 odp.", "4:08:20 odp."},
		"sv-SE": {"2026-12-05 16:08", "26-12-05 04:08", "16:08", "16:08:20", "4.08", "4.08"},
		"de-AT": {"05.12.2026 16:08", "05.12.2026 16:08:20", "16:08", "16:08:20", "4:08 PM", "4:08:20 PM"},
		"de-CH": {"05.12.2026 16:08", "05.12.2026 16:08:20", "16:08", "16:08:20", "4:08 PM", "4:08:20 PM"},
		"fr-CA": {"2026-12-05 16:08", "2026-12-05 16:08:20", "16:08", "16:08:20", "4:08", "4:08:20"},
		"es-MX": {"05/12/2026 04:08 p. m.", "05/12/2026 04:08:20 p. m.", "16:08", "16:08:20", "4:08 p. m.", "4:08:20 p. m."},
		"en-AU": {"5/12/2026 4:08 PM", "5/12/2026 4:08:20 PM", "16:08", "16:08:20", "4:08 PM", "4:08:20 PM"},
		"zh-CN": {"2026年12月5日4时8分", "12/5/2026 4:08:20 PM", "16:08", "16:08:20", "下午4时8分", "下午4时8分20秒"},
		"ko-KR": {"12/5/2026 4:08 PM", "12/5/2026 4:08:20 PM", "16:08", "16:08:20", "오후 4시 8분", "오후 4시 8분 20초"},
	}
	afternoon3 := map[string]map[string]string{
		"zh-TW": {"datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08 PM", "datetime13": "4:08:26 PM"},
		"ar-SA": {"datetime12": "05/12/2026 04:08 م"},
		"he-IL": {"datetime5": `כ"ה/כסלו/תשפ"ז 16:08`, "datetime7": `כ"ה/כסלו/תשפ"ז 16:08:26`, "datetime12": "05/12/2026 16:08"},
		"da-DK": {"datetime8": "05-12-2026 16:08", "datetime9": "05-12-2026 16:08:26", "datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08", "datetime13": "4:08:26"},
		"nb-NO": {"datetime8": "05.12.2026 16:08", "datetime9": "05.12.2026 16:08:26", "datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08 p.m.", "datetime13": "4:08:26 p.m."},
		"fi-FI": {"datetime8": "5.12.2026 16.08", "datetime9": "5.12.2026 16.08.26", "datetime10": "16.08", "datetime11": "16.08.26", "datetime12": "4.08 ip.", "datetime13": "4.08.26 ip."},
		"el-GR": {"datetime8": "5/12/2026 4:08 μμ", "datetime9": "5/12/2026 4:08:26 μμ", "datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08 μμ", "datetime13": "4:08:26 μμ"},
		"uk-UA": {"datetime8": "05.12.2026 16:08", "datetime9": "05.12.2026 16:08:26", "datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08", "datetime13": "4:08:26"},
		"ro-RO": {"datetime8": "05.12.2026 16:08", "datetime9": "05.12.2026 16:08:26", "datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08 p.m.", "datetime13": "4:08:26 p.m."},
		"th-TH": {"datetime6": "05/12/69 16:08 น.", "datetime7": "05/12/69 16:08:26 น.", "datetime12": "๐๕/๑๒/๖๙ ๑๖:๐๘ น.", "datetime13": "๐๕/๑๒/๒๕๖๙ ๑๖:๐๘:๒๖ น."},
		"vi-VN": {"datetime8": "05/12/2026 4:08 CH", "datetime9": "05/12/2026 4:08:26 CH", "datetime10": "4:08 CH", "datetime11": "4:08:26 CH", "datetime12": "16:08", "datetime13": "16:08:26"},
		"id-ID": {"datetime8": "05/12/2026 16.08", "datetime9": "05/12/2026 16.08.26", "datetime10": "16.08", "datetime11": "16.08.26", "datetime12": "4.08 PM", "datetime13": "4.08.26 PM"},
		"sk-SK": {"datetime8": "5. 12. 2026 16:08", "datetime9": "5. 12. 2026 16:08:26", "datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08 PM", "datetime13": "4:08:26 PM"},
		"hi-IN": {"datetime6": "१४/०९/४८ १६:०८", "datetime7": "१६:०८ अपराह्न", "datetime12": "०५/१२/२६ १६:०८", "datetime13": "१६:०८:२६ अपराह्न"},
		"es-AR": {"datetime8": "5/12/2026 16:08", "datetime9": "5/12/2026 16:08:26", "datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08 p. m.", "datetime13": "4:08:26 p. m."},
		"en-CA": {"datetime8": "2026-12-05 4:08 PM", "datetime9": "2026-12-05 4:08:26 PM", "datetime10": "16:08", "datetime11": "16:08:26", "datetime12": "4:08 PM", "datetime13": "4:08:26 PM"},
	}
	morning6 := map[string]map[string]string{
		"fa-IR": {"datetime12": "06/12/2026 08:00 ق،ظ"},
		"ur-PK": {"datetime12": "06/12/2026 8:00 صبح"},
		"ar-EG": {"datetime12": "06/12/2026 08:00 ص"},
	}
	// The fourth print, of right-to-left languages in the afternoon: each
	// field in reading order, read from the print's glyph positions; the
	// print draws no space between a number and a word after it where its
	// glyphs touch, and the strings keep that space.
	printed7 := map[string]map[string]string{
		"fa-IR": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "دوشنبه، 27 جمادی الثانی 1448",
			"datetime3":         "27 جمادی الثانی 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادی الثانی-48",
			"datetime7":         "27،06،48",
			"datetime8":         "07 دسامبر 26",
			"datetime9":         "07،12،26",
			"datetime10":        "دوشنبه، 07 دسامبر 2026",
			"datetime11":        "دسامبر-26",
			"datetime12":        "07/12/2026 04:41 ب،ظ",
			"datetime13":        "7-دسامبر-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"ur-PK": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "پير، 27 جمادى الثانی، 1448",
			"datetime3":         "27 جمادى الثانی، 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانی-48",
			"datetime7":         "27،06،48",
			"datetime8":         "07 دسمبر، 26",
			"datetime9":         "07،12،26",
			"datetime10":        "پير، 07 دسمبر، 2026",
			"datetime11":        "دسمبر-26",
			"datetime12":        "07/12/2026 4:41 شام",
			"datetime13":        "7-دسمبر-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"ar-EG": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "الإثنين، 27 جمادى الآخرة، 1448",
			"datetime3":         "27 جمادى الآخرة، 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الآخرة-48",
			"datetime7":         "27 جمادى الآخرة 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "07/12/2026 04:41 م",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"ar-AE": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "الإثنين، 27 جمادى الثانية، 1448",
			"datetime3":         "27 جمادى الثانية، 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانية-48",
			"datetime7":         "27 جمادى الثانية 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "07/12/2026 04:41 م",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"ar-MA": {
			"datetime":          "1448-06-27",
			"datetime1":         "1448-06-27",
			"datetime2":         "الإثنين، 27 جمادى الثانية، 1448",
			"datetime3":         "27 جمادى الثانية، 1448",
			"datetime4":         "48-06-27",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانية-48",
			"datetime7":         "27 جمادى الثانية 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "2026-12-07 16:41",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "1448-06-27",
		},
		"ar-DZ": {
			"datetime":          "1448-06-27",
			"datetime1":         "1448-06-27",
			"datetime2":         "الإثنين، 27 جمادى الآخرة، 1448",
			"datetime3":         "27 جمادى الآخرة، 1448",
			"datetime4":         "48-06-27",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الآخرة-48",
			"datetime7":         "27 جمادى الآخرة 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "2026-12-07 16:41",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "1448-06-27",
		},
		"ar-IQ": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "الإثنين، 27 جمادى الثانية، 1448",
			"datetime3":         "27 جمادى الثانية، 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانية-48",
			"datetime7":         "27 جمادى الثانية 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "07/12/2026 04:41 م",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"ar-JO": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "الإثنين، 27 جمادى الثانية، 1448",
			"datetime3":         "27 جمادى الثانية، 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانية-48",
			"datetime7":         "27 جمادى الثانية 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "07/12/2026 04:41 م",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"ar-KW": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "الإثنين، 27 جمادى الثانية، 1448",
			"datetime3":         "27 جمادى الثانية، 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانية-48",
			"datetime7":         "27 جمادى الثانية 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "07/12/2026 04:41 م",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"ar-LB": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "الإثنين، 27 جمادى الثانية، 1448",
			"datetime3":         "27 جمادى الثانية، 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانية-48",
			"datetime7":         "27 جمادى الثانية 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "07/12/2026 04:41 م",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"ar-TN": {
			"datetime":          "1448-06-27",
			"datetime1":         "1448-06-27",
			"datetime2":         "الإثنين، 27 جمادى الثانية، 1448",
			"datetime3":         "27 جمادى الثانية، 1448",
			"datetime4":         "48-06-27",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانية-48",
			"datetime7":         "27 جمادى الثانية 1448",
			"datetime8":         "07 كانون الأول، 26",
			"datetime9":         "7 كانون الأول 2026",
			"datetime10":        "الإثنين، 07 كانون الأول، 2026",
			"datetime11":        "كانون الأول-26",
			"datetime12":        "2026-12-07 16:41",
			"datetime13":        "7-كانون الأول-26",
			"datetimeFigureOut": "1448-06-27",
		},
		"ps-AF": {
			"datetime":          "1448/6/27",
			"datetime1":         "1448/6/27",
			"datetime2":         "دوشنبه د 1448 د جمادى الثانى 27",
			"datetime3":         "1448 د جمادى الثانى 27",
			"datetime4":         "48/6/27",
			"datetime5":         "27-06-1448",
			"datetime6":         "48-جمادى الثانى-27",
			"datetime7":         "48،6،27",
			"datetime8":         "26 د مرغومى 7",
			"datetime9":         "26،12،7",
			"datetime10":        "دونۍ د 2026 د مرغومى 7",
			"datetime11":        "مرغومى-26",
			"datetime12":        "2026/12/7 16:41",
			"datetime13":        "26-مرغومى-7",
			"datetimeFigureOut": "1448/6/27",
		},
		"ug-CN": {
			"datetime":          "7-12-2026",
			"datetime1":         "7-12-2026",
			"datetime2":         "دۈشەنبە, 2026-يىل 7-دېكابىر",
			"datetime3":         "26/12/7",
			"datetime4":         "2026-يىل 7-دېكابىر",
			"datetime5":         "26-دېكابىر-7",
			"datetime6":         "26-دېكابىر",
			"datetime7":         "دېكابىر-26",
			"datetime8":         "7-12-2026 16:41",
			"datetime9":         "7-12-2026 16:41:54",
			"datetime10":        "16:41",
			"datetime11":        "16:41:54",
			"datetime12":        "4:41 pm",
			"datetime13":        "4:41:54 pm",
			"datetimeFigureOut": "7-12-2026",
		},
		"sd-Arab-PK": {
			"datetime":          "27/06/1448",
			"datetime1":         "27/06/1448",
			"datetime2":         "اڱارو، 27 جمادى الثانی، 1448",
			"datetime3":         "27 جمادى الثانی، 1448",
			"datetime4":         "27/06/48",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-جمادى الثانی-48",
			"datetime7":         "27،06،48",
			"datetime8":         "07 ڊسمبر، 26",
			"datetime9":         "07،12،26",
			"datetime10":        "اڱارو، 07 ڊسمبر، 2026",
			"datetime11":        "ڊسمبر-26",
			"datetime12":        "07/12/2026 4:41 س",
			"datetime13":        "7-ڊسمبر-26",
			"datetimeFigureOut": "27/06/1448",
		},
		"dv-MV": {
			"datetime":          "27/06/48",
			"datetime1":         "27/06/48",
			"datetime2":         "ހޯމަ، ހޯމަ، 1448 ޖުމާދަލްއާޚިރާ 27",
			"datetime3":         "27، 1448 ޖުމާދަލްއާޚިރާ 27",
			"datetime4":         "27/06/1448",
			"datetime5":         "27-06-1448",
			"datetime6":         "27-ޖުމާދަލްއާޚިރާ-48",
			"datetime7":         "27،06،1448",
			"datetime8":         "07، 26 ޑިސެމްބަރ 7",
			"datetime9":         "07،12،2026",
			"datetime10":        "ހޯމަ، ހޯމަ، 2026 ޑިސެމްބަރ 07",
			"datetime11":        "ޑިސެމްބަރ-26",
			"datetime12":        "07/12/26 16:41",
			"datetime13":        "7-ޑިސެމްބަރ-26",
			"datetimeFigureOut": "27/06/48",
		},
		"syr-SY": {
			"datetime":          "07/12/2026",
			"datetime1":         "07/12/2026",
			"datetime2":         "ܬܪܝܢ ܒܫܒܐ، 07 ܟܢܘܢ ܩܕܝܡ، 2026",
			"datetime3":         "07 ܟܢܘܢ ܩܕܝܡ، 2026",
			"datetime4":         "07/12/26",
			"datetime5":         "07-12-2026",
			"datetime6":         "7-ܟܢܘܢ ܩܕܝܡ-26",
			"datetime7":         "07،12،2026",
			"datetime8":         "07 ܟܢܘܢ ܩܕܝܡ، 26",
			"datetime9":         "07،12،26",
			"datetime10":        "ܟܢܘܢ ܩܕܝܡ 26",
			"datetime11":        "ܟܢܘܢ ܩܕܝܡ-26",
			"datetime12":        "07/12/2026 04:41 ܒ،ܛ",
			"datetime13":        "07/12/2026 04:41:54 ܒ،ܛ",
			"datetimeFigureOut": "07/12/2026",
		},
		"ku-Arab-IQ": {
			"datetime":          "2026/12/07",
			"datetime1":         "2026/12/07",
			"datetime2":         "دووشەممە, 07 کانونی یەکەم, 2026",
			"datetime3":         "26.12.07",
			"datetime4":         "07 کانونی یەکەم, 2026",
			"datetime5":         "26-کانونی یەکەم-7",
			"datetime6":         "کانونی یەکەم 26",
			"datetime7":         "کانونی یەکەم-26",
			"datetime8":         "2026/12/07 04:41 pm",
			"datetime9":         "2026/12/07 04:41:54 pm",
			"datetime10":        "16:41",
			"datetime11":        "16:41:54",
			"datetime12":        "4:41 pm",
			"datetime13":        "4:41:54 pm",
			"datetimeFigureOut": "2026/12/07",
		},
		"yi-001": {
			"datetime":          "07/12/2026",
			"datetime1":         "07/12/2026",
			"datetime2":         "מאָנטיק, 7טן דעצעמבער 2026",
			"datetime3":         "07.12.26",
			"datetime4":         "7טן דעצעמבער 2026",
			"datetime5":         "7-דעצעמבער-26",
			"datetime6":         "דעצעמבער 26",
			"datetime7":         "דעצעמבער-26",
			"datetime8":         "07/12/2026 16:41",
			"datetime9":         "07/12/2026 16:41:54",
			"datetime10":        "16:41",
			"datetime11":        "16:41:54",
			"datetime12":        "4:41 pm",
			"datetime13":        "4:41:54 pm",
			"datetimeFigureOut": "07/12/2026",
		},
	}
	afternoon7 := map[string]map[string]string{
		"fa-IR": {"datetime1": "27/06/1448", "datetime8": "07 دسامبر 26", "datetime12": "07/12/2026 04:34 ب،ظ"},
		"ur-PK": {"datetime1": "27/06/1448", "datetime10": "پير، 07 دسمبر، 2026", "datetime12": "07/12/2026 4:34 شام"},
		"ar-EG": {"datetime1": "27/06/1448", "datetime12": "07/12/2026 04:34 م"},
	}
	// pptdates4-languages.pptx printed again on Tuesday 8 December 2026 at
	// 06:49:48: the names of a second day, the morning halves, and the
	// hour of one digit a morning shows.
	morning8 := map[string]map[string]string{
		"fa-IR":      {"datetime2": "سه\u200cشنبه، 28 جمادی الثانی 1448", "datetime10": "سه\u200cشنبه، 08 دسامبر 2026", "datetime12": "08/12/2026 06:49 ق،ظ"},
		"ur-PK":      {"datetime2": "منگل، 28 جمادى الثانی، 1448", "datetime10": "منگل، 08 دسمبر، 2026", "datetime12": "08/12/2026 6:49 صبح"},
		"ar-EG":      {"datetime2": "الثلاثاء، 28 جمادى الآخرة، 1448", "datetime10": "الثلاثاء، 08 كانون الأول، 2026", "datetime12": "08/12/2026 06:49 ص"},
		"ar-AE":      {"datetime2": "الثلاثاء، 28 جمادى الثانية، 1448", "datetime12": "08/12/2026 06:49 ص"},
		"ar-MA":      {"datetime12": "2026-12-08 6:49"},
		"ar-DZ":      {"datetime12": "2026-12-08 6:49"},
		"ar-TN":      {"datetime12": "2026-12-08 6:49"},
		"ps-AF":      {"datetime2": "سه\u200cشنبه د 1448 د جمادى الثانى 28", "datetime10": "درېنۍ د 2026 د مرغومى 8", "datetime12": "2026/12/8 6:49"},
		"ug-CN":      {"datetime2": "سەيشەنبە, 2026-يىل 8-دېكابىر", "datetime8": "8-12-2026 6:49", "datetime9": "8-12-2026 6:49:48", "datetime11": "06:49:48", "datetime12": "6:49 am", "datetime13": "6:49:48 am"},
		"sd-Arab-PK": {"datetime2": "اربع، 28 جمادى الثانی، 1448", "datetime10": "اربع، 08 ڊسمبر، 2026", "datetime12": "08/12/2026 6:49 ص"},
		"dv-MV":      {"datetime2": "އަންގާރަ، އަންގާރަ، 1448 ޖުމާދަލްއާޚިރާ 28", "datetime10": "އަންގާރަ، އަންގާރަ، 2026 ޑިސެމްބަރ 08", "datetime12": "08/12/26 06:49"},
		"syr-SY":     {"datetime2": "ܬܠܬܐ ܒܫܒܐ، 08 ܟܢܘܢ ܩܕܝܡ، 2026", "datetime12": "08/12/2026 06:49 ܩ،ܛ", "datetime13": "08/12/2026 06:49:48 ܩ،ܛ"},
		"ku-Arab-IQ": {"datetime2": "سێشەممە, 08 کانونی یەکەم, 2026", "datetime8": "2026/12/08 06:49 am", "datetime12": "6:49 am"},
		"yi-001":     {"datetime2": "דינסטיק, 8טן דעצעמבער 2026", "datetime8": "08/12/2026 06:49", "datetime12": "6:49 am"},
	}
	// pptdates4-languages.pptx again, on Wednesday 9 December 2026 at
	// 07:42:04: the names of a third day.
	morning9 := map[string]map[string]string{
		"fa-IR":      {"datetime2": "چهارشنبه، 29 جمادی الثانی 1448", "datetime10": "چهارشنبه، 09 دسامبر 2026"},
		"ur-PK":      {"datetime2": "بدھ، 29 جمادى الثانی، 1448", "datetime10": "بدھ، 09 دسمبر، 2026", "datetime12": "09/12/2026 7:42 صبح"},
		"ar-EG":      {"datetime2": "الأربعاء، 29 جمادى الآخرة، 1448", "datetime10": "الأربعاء، 09 كانون الأول، 2026"},
		"ps-AF":      {"datetime2": "چارشنبه د 1448 د جمادى الثانى 29", "datetime10": "څلرنۍ د 2026 د مرغومى 9", "datetime12": "2026/12/9 7:42"},
		"ug-CN":      {"datetime2": "چارشەنبە, 2026-يىل 9-دېكابىر"},
		"sd-Arab-PK": {"datetime2": "خميس، 29 جمادى الثانی، 1448", "datetime10": "خميس، 09 ڊسمبر، 2026", "datetime12": "09/12/2026 7:42 ص"},
		"syr-SY":     {"datetime2": "ܐܪܒܥܐ ܒܫܒܐ، 09 ܟܢܘܢ ܩܕܝܡ، 2026", "datetime12": "09/12/2026 07:42 ܩ،ܛ"},
		"ku-Arab-IQ": {"datetime2": "چوارشەممە, 09 کانونی یەکەم, 2026"},
		"yi-001":     {"datetime2": "מיטוואך, 9טן דעצעמבער 2026", "datetime12": "7:42 am"},
	}
	at := time.Date(2026, 12, 4, 18, 4, 53, 0, time.UTC)
	at2 := time.Date(2026, 12, 5, 9, 58, 22, 0, time.UTC)
	at3 := time.Date(2026, 12, 5, 15, 47, 40, 0, time.UTC)
	for _, p := range []struct {
		fields map[string]map[string]string
		at     time.Time
	}{{printed, at}, {printed2, at2}, {printed3, at3}, {afternoon3, time.Date(2026, 12, 5, 16, 8, 26, 0, time.UTC)}, {morning6, time.Date(2026, 12, 6, 8, 0, 25, 0, time.UTC)},
		{printed7, time.Date(2026, 12, 7, 16, 41, 54, 0, time.UTC)}, {afternoon7, time.Date(2026, 12, 7, 16, 34, 10, 0, time.UTC)},
		{morning8, time.Date(2026, 12, 8, 6, 49, 48, 0, time.UTC)}, {morning9, time.Date(2026, 12, 9, 7, 42, 4, 0, time.UTC)}} {
		for lang, fields := range p.fields {
			for typ, want := range fields {
				switch {
				case want == "X" && lang == "zh-TW":
					want = "二○二六年十二月五日"
				case want == "X":
					want = "二〇二六年十二月五日"
				}
				if got := format(t, typ, lang, p.at); got != want {
					t.Errorf("%s %s prints %q, want %q", lang, typ, got, want)
				}
			}
		}
	}
	// An Arabic country not printed prints as most printed ones do.
	for _, lang := range []string{"ar-BH", "ar-LY", "ar-OM", "ar-QA", "ar-SY", "ar-YE"} {
		for typ, want := range printed7["ar-AE"] {
			if got := format(t, typ, lang, time.Date(2026, 12, 7, 16, 41, 54, 0, time.UTC)); got != want {
				t.Errorf("%s %s prints %q, want ar-AE's %q", lang, typ, got, want)
			}
		}
	}
	pm := time.Date(2026, 12, 5, 16, 8, 20, 0, time.UTC)
	for lang, fields := range afternoon2 {
		for i, want := range fields {
			typ := "datetime" + strconv.Itoa(8+i)
			if got := format(t, typ, lang, pm); got != want {
				t.Errorf("%s %s prints %q at 16:08:20, want %q", lang, typ, got, want)
			}
		}
	}
	early := time.Date(2026, 12, 2, 7, 8, 28, 0, time.UTC)
	for _, c := range []struct{ typ, lang, want string }{
		{"datetime2", "", "Wednesday, December 2, 2026"},
		{"datetime8", "en-US", "12/2/2026 7:08 AM"},
		{"datetime10", "en-US", "07:08"},
		{"datetime12", "en-US", "7:08 AM"},
		{"datetime12", "en-IN", "7:08 AM"},
		{"datetime12", "de", "7:08"},
		{"datetime13", "fr-FR", "7:08:28"},
		{"datetime1", "de-DE", "02.12.2026"},
		{"datetime1", "x-unknown", "12/2/2026"},
		{"slidenum", "en-US", ""},
		{"slidenum", "de-DE", ""},
		{"datetime3", "it-IT", "dic. ’26"},
		// A language PowerPoint was not read in: its own numeric and long
		// dates, the shared forms in its own names.
		{"datetime1", "sl-SI", "02. 12. 2026"},
		{"datetime3", "sl-SI", "2. december 2026"},
		{"datetime5", "sl-SI", "2-dec-26"},
		{"datetime12", "sl-SI", "7:08"},
		{"datetime3", "hr-HR", "02/12/26"},
		{"datetime5", "sk-SK", "2-dec-26"},
		{"datetime7", "sk-SK", "dec-26"},
		{"datetime12", "en-AU", "7:08 AM"},
		{"datetime6", "ru-RU", "декабрь 26"},
		{"datetime3", "en-AU", "2 December, 2026"},
	} {
		if got := format(t, c.typ, c.lang, early); got != c.want {
			t.Errorf("%s %s prints %q, want %q", c.lang, c.typ, got, c.want)
		}
	}
	if got := format(t, "datetime6", "ru-RU", time.Date(2026, 3, 9, 9, 0, 0, 0, time.UTC)); got != "март 26" {
		t.Errorf("ru-RU datetime6 in March prints %q, want март 26", got)
	}
	// The afternoon, a minute below ten and other months: the halves of
	// the day the languages name, the Windows abbreviations written where
	// the language's data has Roman numerals, the Dangi year.
	late := time.Date(2027, 3, 1, 12, 5, 7, 0, time.UTC)
	for _, c := range []struct{ typ, lang, want string }{
		{"datetime12", "tr-TR", "12:05 ÖS"},
		{"datetime9", "es-MX", "01/03/2027 12:05:07 p. m."},
		{"datetime13", "hu-HU", "du. 12:05:07"},
		{"datetime12", "cs-CZ", "12:05 odp."},
		{"datetime12", "zh-CN", "下午12时5分"},
		{"datetime3", "zh-CN", "二〇二七年三月一日"},
		{"datetime12", "ko-KR", "오후 12시 5분"},
		{"datetime12", "de-AT", "12:05 PM"},
		{"datetime12", "sv-SE", "12.05"},
		{"datetime5", "pl-PL", "1-mar-27"},
		{"datetime7", "cs-CZ", "bře-27"},
		{"datetime3", "hu-HU", "’27 márc."},
		{"datetime7", "ko-KR", "단기 4360년 3월"},
		{"datetime", "nl-NL", "1-3-2027"},
		{"datetime", "tr-TR", "1.03.2027"},
		{"datetime", "en-AU", "1/03/2027"},
	} {
		if got := format(t, c.typ, c.lang, late); got != c.want {
			t.Errorf("%s %s prints %q, want %q", c.lang, c.typ, got, c.want)
		}
	}
	if got := format(t, "datetime7", "sk-SK", time.Date(2027, 7, 1, 9, 0, 0, 0, time.UTC)); got != "júl-27" {
		t.Errorf("sk-SK datetime7 in July prints %q, want júl-27", got)
	}
	if got := format(t, "datetime8", "es-MX", time.Date(2027, 3, 1, 18, 4, 0, 0, time.UTC)); got != "01/03/2027 06:04 p. m." {
		t.Errorf("es-MX datetime8 at 18:04 prints %q, want 01/03/2027 06:04 p. m.", got)
	}
	// The Japanese era: its year counted from 1 on the day it begins, its
	// numbers in kanji numerals for datetime7.
	for _, c := range []struct {
		typ  string
		at   time.Time
		want string
	}{
		{"datetime3", time.Date(2019, 4, 30, 9, 0, 0, 0, time.UTC), "平成31年4月30日"},
		{"datetime3", time.Date(2019, 5, 1, 9, 0, 0, 0, time.UTC), "令和1年5月1日"},
		{"datetime7", time.Date(1989, 1, 7, 9, 0, 0, 0, time.UTC), "昭和六十四年一月七日"},
		{"datetime7", time.Date(2047, 10, 20, 9, 0, 0, 0, time.UTC), "令和二十九年十月二十日"},
		{"datetime7", time.Date(2150, 3, 3, 9, 0, 0, 0, time.UTC), "令和一三二年三月三日"},
		{"datetime6", time.Date(1800, 3, 3, 9, 0, 0, 0, time.UTC), "1800年3月"},
	} {
		if got := format(t, c.typ, "ja-JP", c.at); got != c.want {
			t.Errorf("ja-JP %s on %s prints %q, want %q", c.typ, c.at.Format(time.DateOnly), got, c.want)
		}
	}
}

// TestFieldLocale_RunLanguage locks the language of a date field: the
// one its own run states, else the conversion's locale, whatever the
// presentation's text styles and its masters state.
//
// # Corpus evidence
//
//   - probe, pptx: datelang-deck-de-de.pptx, whose presentation and
//     master text styles state de-DE, prints in PowerPoint the fields of
//     its runs that state no language in en-US: "12/4/2026", "Friday,
//     December 4, 2026", "6:04 PM".
func TestFieldLocale_RunLanguage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		loc  models.Locale
		lang string
		want models.Locale
	}{
		{"", "", ""},
		{"", "fr-FR", models.LocaleFrFR},
		{"", "en-US", ""},
		{models.LocaleDeDE, "", models.LocaleDeDE},
		{models.LocaleDeDE, "en-US", ""},
		{"", "ps", "ps-AF"},
		{"", "sd-Arab-PK", "sd-Arab-PK"},
		{"", "sd-Deva-IN", ""},
		{"", "syr", "syr-SY"},
		{"", "ku-Arab-IQ", "ku-Arab-IQ"},
		{"", "ku_IQ", "ku-Arab-IQ"},
		{"", "ku", ""},
		{"", "ku-Latn-TR", ""},
		{"", "yi-001", models.LocaleYiUS},
	} {
		if got := fieldLocale(tc.loc, tc.lang); got != tc.want {
			t.Errorf("fieldLocale(%q, %q) = %q, want %q", tc.loc, tc.lang, got, tc.want)
		}
	}
	styles := `<a:defPPr><a:defRPr lang="de-DE"/></a:defPPr><a:lvl1pPr><a:defRPr lang="de-DE" sz="1800"/></a:lvl1pPr>`
	doc, _ := readDeck(t, testDeck{
		presExtra:   `<p:defaultTextStyle>` + styles + `</p:defaultTextStyle>`,
		masterExtra: `<p:txStyles><p:titleStyle>` + styles + `</p:titleStyle><p:bodyStyle>` + styles + `</p:bodyStyle><p:otherStyle>` + styles + `</p:otherStyle></p:txStyles>`,
		slides: []testSlide{{tree: phShape("Body", "body", 1, 0, 0, 12700, 12700, `<a:bodyPr/><a:lstStyle/><a:p>`+
			`<a:fld id="{1}" type="datetime1"><a:rPr sz="1400"/><a:t>X</a:t></a:fld>`+
			`<a:fld id="{2}" type="datetime1"><a:rPr lang="de-DE" sz="1400"/><a:t>X</a:t></a:fld></a:p>`)}},
	})
	runs := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs
	if len(runs) != 2 {
		t.Fatalf("runs %+v", runs)
	}
	if runs[0].Format != "M/D/YYYY" || runs[0].Locale != "" {
		t.Errorf("a run stating no language in a de-DE deck: format %q, locale %q, want en-US's", runs[0].Format, runs[0].Locale)
	}
	if runs[1].Format != "DD.MM.YYYY" || runs[1].Locale != models.LocaleDeDE {
		t.Errorf("a de-DE run: format %q, locale %q", runs[1].Format, runs[1].Locale)
	}
}

// TestText_DateFieldChineseNumerals locks the date fields litho does not
// print as PowerPoint: a zh-CN or zh-TW datetime3 field is a date in
// Chinese numerals, not the text the field saved; zh-TW writes its zero
// as the other Chinese numeral dates of its print do.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates2-languages.pptx prints in PowerPoint on 5
//     December 2026 the saved "X" of its zh-CN datetime3 field, where a
//     reader expects a date.
//   - probe, pptx: pptdates3-languages.pptx prints the saved "X" of its
//     zh-TW datetime3 field, and its zh-TW datetime8 "二○二六年十二月五日"
//     with U+25CB for the zero.
func TestText_DateFieldChineseNumerals(t *testing.T) {
	t.Parallel()
	s := oneSlide(t, textBox("TB", 0, 0, 1397000, 127000, `<a:bodyPr/><a:p>`+
		`<a:fld id="{1}" type="datetime3"><a:rPr lang="zh-CN"/><a:t>X</a:t></a:fld></a:p>`))
	runs := s.Shapes[0].Text.Paragraphs[0].Runs
	if len(runs) != 1 {
		t.Fatalf("runs %+v", runs)
	}
	if runs[0].Field != slides.FieldDate || runs[0].Format == "" {
		t.Errorf("zh-CN datetime3: field %v, format %q, want a date", runs[0].Field, runs[0].Format)
	}
	for at, want := range map[time.Time]string{
		time.Date(2026, 12, 5, 9, 58, 22, 0, time.UTC): `"二〇二六年十二月五日"`,
		time.Date(2030, 10, 20, 0, 0, 0, 0, time.UTC):  `"二〇三〇年十月二十日"`,
		time.Date(2031, 11, 21, 23, 0, 0, 0, time.UTC): `"二〇三一年十一月二十一日"`,
	} {
		if got, _ := dateFormat("datetime3", models.LocaleZhCN, at); got != want {
			t.Errorf("zh-CN datetime3 on %s: %s, want %s", at.Format(time.DateOnly), got, want)
		}
	}
	at := time.Date(2030, 10, 20, 0, 0, 0, 0, time.UTC)
	if got, _ := dateFormat("datetime3", models.LocaleZhTW, at); got != `"二○三○年十月二十日"` {
		t.Errorf("zh-TW datetime3 on 2030-10-20: %s, want 二○三○年十月二十日", got)
	}
}

// TestText_RunEmbedding locks the embedding of a run by its language:
// runs of a language written right to left, fields and plain text, read
// in a right-to-left embedding of their own in any paragraph; a run of a
// stated left-to-right language reads as a left-to-right isolate in a
// paragraph marked right to left, unless it holds a right-to-left
// letter; runs that state no language keep their paragraph's context.
func TestText_RunEmbedding(t *testing.T) {
	t.Parallel()
	run := func(lang, text string) string {
		return `<a:r><a:rPr lang="` + lang + `"/><a:t>` + text + `</a:t></a:r>`
	}
	s := oneSlide(t, textBox("TB", 0, 0, 1397000, 127000, `<a:bodyPr/>`+
		`<a:p><a:fld id="{1}" type="datetime12"><a:rPr lang="he-IL"/><a:t>X</a:t></a:fld>`+
		`<a:fld id="{2}" type="datetime1"><a:rPr lang="ar-SA"/><a:t>X</a:t></a:fld>`+
		`<a:fld id="{3}" type="datetime12"><a:rPr lang="en-US"/><a:t>X</a:t></a:fld>`+
		run("he-IL", "שבת")+run("ar-EG", "1")+run("en-US", "a")+run("fa-IR", "2")+`<a:r><a:t>b</a:t></a:r></a:p>`+
		`<a:p><a:pPr rtl="1"/>`+run("en-US", "a: ")+run("he-IL", "1")+run("fa-IR", "2")+run("x-none", "3")+`<a:r><a:t>b</a:t></a:r></a:p>`+
		`<a:p><a:pPr rtl="1"/>`+run("en-US", "a")+run("en-US", "שלום")+run("fr-FR", "c")+run("en-US", "مرحبا.")+run("en-US", "abc ש")+`</a:p>`))
	none, rtl, ltr := slides.EmbedNone, slides.EmbedRightToLeft, slides.EmbedLeftToRight
	for p, want := range [][]slides.Embedding{
		{rtl, rtl, none, rtl, rtl, none, rtl, none},
		{ltr, rtl, rtl, none, none},
		// A left-to-right language's run that holds a Hebrew or Arabic
		// letter reads as pieces of each direction.
		{ltr, rtl, ltr, rtl, ltr, ltr, rtl},
	} {
		runs := s.Shapes[0].Text.Paragraphs[p].Runs
		if len(runs) != len(want) {
			t.Fatalf("paragraph %d: runs %+v", p, runs)
		}
		for i := range want {
			if runs[i].Embedding != want[i] {
				t.Errorf("paragraph %d run %d (%q %q): embedding %d, want %d", p, i, runs[i].Style.Lang, runs[i].Text, runs[i].Embedding, want[i])
			}
		}
	}
}

// TestRightToLeftLanguage locks the tags whose runs read right to left:
// by their language, or by a script subtag of a right-to-left script.
func TestRightToLeftLanguage(t *testing.T) {
	t.Parallel()
	for lang, want := range map[string]bool{
		"he-IL": true, "AR": true, "sd-Arab-PK": true, "ku-Arab-IQ": true, "pa-Arab-PK": true,
		"ku": false, "ku-Latn-TR": false, "en-US": false, "": false, "x-none": false,
	} {
		if got := rightToLeftLanguage(lang); got != want {
			t.Errorf("rightToLeftLanguage(%q) = %v, want %v", lang, got, want)
		}
	}
}

// TestText_RunEmbeddingOrdersTheLine locks the order PowerPoint prints
// the lines of runs of Arabic and Hebrew in, read from left to right
// after layout.
//
// # Corpus evidence
//
//   - probe, pptx: pptdates4-bidi.pptx, printed by PowerPoint for the web
//     at 17:50 UTC on 5 December 2026: every line below, read from the
//     print's glyph positions; the en-US label of a right-to-left
//     paragraph ends at the field's left edge, its space at its right.
//   - probe, pptx: pptbidi5-languages.pptx, printed by PowerPoint for the
//     web at 08:00 UTC on 6 December 2026, lays in a paragraph marked
//     rtl="1" a fa-IR "abc: " before a he-IL "05/12/2026 15:47" as
//     "15:47 05/12/2026 :abc": the Latin letters of the label turn no
//     number of the run after it left to right; the fa-IR, ur-PK and yi
//     lines below and the en-US runs holding Hebrew or Arabic, read the
//     same way.
//   - probe, pptx: pptbidi6-runs.pptx, printed by PowerPoint for the web
//     at 16:44 UTC on 6 December 2026, slide 4 line A: an en-US " 2026
//     abc" after a he-IL word reads left to right, its space at the
//     word's right; slide 1 lines A, C to G and slide 2 every line, the
//     "(abc) 123" of slide 1 line H read as written (the print draws its
//     letters backwards); the en-US runs holding Hebrew or Arabic of
//     slides 3 and 4.
//   - probe, pptx: pptbidi5-languages.pptx, slide 2 line A: a he-IL
//     "Hello world." keeps its full stop at its right.
//   - probe, pptx: pptbidi7-runs.pptx, printed by PowerPoint for the web
//     at 16:33 UTC on 7 December 2026: every line of its first three
//     slides, but for four. On slide 1, line B prints "(abc)" with its
//     brackets facing outwards and line E its letters backwards, as
//     PowerPoint draws a he-IL run that starts with a bracket; line C
//     prints "abc(123)" with its space at the right end, where the line
//     below keeps it after "abc". The print glues the date and the time
//     of the last rtl="1" line, its glyphs placed one by one; the line
//     below keeps the space. A bracket drawn right to left is mirrored and
//     read here as the character it stands for: line D reads ")123(" from
//     the left and shows "(123)".
func TestText_RunEmbeddingOrdersTheLine(t *testing.T) {
	t.Parallel()
	rev := func(s string) string {
		r := []rune(s)
		slices.Reverse(r)
		return string(r)
	}
	run := func(lang, text string) string {
		return `<a:r><a:rPr lang="` + lang + `"/><a:t>` + text + `</a:t></a:r>`
	}
	field := func(lang, typ string) string {
		return `<a:fld id="{1}" type="` + typ + `"><a:rPr lang="` + lang + `"/><a:t>X</a:t></a:fld>`
	}
	for _, tc := range []struct {
		name, pPr, runs, want string
	}{
		{"he-IL text", "", run("en-US", "text in he-IL: ") + run("he-IL", "05/12/2026 15:47"), "text in he-IL: 15:47 05/12/2026"},
		{"en-US text", "", run("en-US", "text in en-US: ") + run("en-US", "05/12/2026 15:47"), "text in en-US: 05/12/2026 15:47"},
		{"he-IL words", "", run("en-US", "text in he-IL: ") + run("he-IL", "5 דצמבר, 2026"), "text in he-IL: 2026 ," + rev("דצמבר") + " 5"},
		{"ar-SA words", "", run("en-US", "text in ar-SA: ") + run("ar-SA", "25 جمادى الثانية، 1448"), "text in ar-SA: 1448 ،" + rev("جمادى الثانية") + " 25"},
		{"ar-SA time", "", run("en-US", "text in ar-SA: ") + run("ar-SA", "05/12/2026 03:47 م"), "text in ar-SA: م 03:47 05/12/2026"},
		{"he-IL field alone", "", field("he-IL", "datetime12"), "17:50 05/12/2026"},
		{"he-IL field after its label", "", run("he-IL", "תאריך: ") + field("he-IL", "datetime12"), "17:50 05/12/2026 :" + rev("תאריך")},
		{"ar-SA field after its label", "", run("ar-SA", "التاريخ: ") + field("ar-SA", "datetime12"), "م 05:50 05/12/2026 :" + rev("التاريخ")},
		{"he-IL field, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "he-IL datetime12: ") + field("he-IL", "datetime12"), "17:50 05/12/2026he-IL datetime12: "},
		{"he-IL date, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "he-IL datetime8: ") + field("he-IL", "datetime8"), "26 " + rev("דצמבר") + " 05he-IL datetime8: "},
		{"ar-SA field, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "ar-SA datetime12: ") + field("ar-SA", "datetime12"), "م 05:50 05/12/2026ar-SA datetime12: "},
		{"ar-SA date, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "ar-SA datetime1: ") + field("ar-SA", "datetime1"), "25/06/1448ar-SA datetime1: "},
		{"he-IL label, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "E ") + run("he-IL", "abc: ") + run("he-IL", "05/12/2026 15:47"), "05/12/2026 15:47E abc: "},
		{"en-US Hebrew, comma, year", "", run("en-US", "abc דצמבר, 2026"), "abc " + rev("דצמבר") + ", 2026"},
		{"en-US Hebrew, Arabic comma, year", "", run("en-US", "abc דצמבר، 2026"), "abc " + rev("דצמבר، ") + "2026"},
		{"en-US Hebrew, year", "", run("en-US", "abc דצמבר 2026"), "abc " + rev("דצמבר ") + "2026"},
		{"en-US Hebrew, full stop", "", run("en-US", "abc דצמבר. def"), "abc " + rev("דצמבר") + ". def"},
		{"en-US Arabic, Arabic comma, year", "", run("en-US", "abc جمادى، 1448"), "abc " + rev("جمادى، ") + "1448"},
		{"en-US Arabic, comma, year", "", run("en-US", "abc جمادى, 1448"), "abc " + rev("جمادى") + ", 1448"},
		{"en-US Arabic, year", "", run("en-US", "abc جمادى 1448"), "abc " + rev("جمادى ") + "1448"},
		{"en-US Arabic, full stop", "", run("en-US", "abc جمادى. def"), "abc " + rev("جمادى") + ". def"},
		{"en-US Arabic, bracketed year", "", run("en-US", "abc جمادى (1448)"), "abc " + rev("جمادى ") + "(1448)"},
		{"en-US Hebrew date", "", run("en-US", "text in en-US: ") + run("en-US", "5 דצמבר, 2026"), "text in en-US: 5 " + rev("דצמבר") + ", 2026"},
		{"en-US Arabic date", "", run("en-US", "text in en-US: ") + run("en-US", "25 جمادى الثانية، 1448"), "text in en-US: 25 " + rev("جمادى الثانية، ") + "1448"},
		{"en-US Arabic time", "", run("en-US", "text in en-US: ") + run("en-US", "05/12/2026 03:47 م"), "text in en-US: 05/12/2026 03:47 م"},
		{"en-US Arabic, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "مرحبا بالعالم."), "." + rev("مرحبا بالعالم")},
		{"en-US Hebrew, comma, Hebrew", "", run("en-US", "שלום, עולם"), rev("שלום") + ", " + rev("עולם")},
		{"en-US Hebrew, comma, Hebrew between Latin", "", run("en-US", "abc שלום, עולם def"), "abc " + rev("שלום") + ", " + rev("עולם ") + "def"},
		{"en-US two Hebrew words, year", "", run("en-US", "abc שלום עולם 2026"), "abc " + rev("שלום עולם ") + "2026"},
		{"en-US Hebrew, day, year", "", run("en-US", "abc דצמבר 5, 2026"), "abc " + rev("דצמבר ") + "5, 2026"},
		{"en-US Hebrew, guillemets", "", run("en-US", "abc «דצמבר» 2026"), "abc «" + rev("דצמבר") + "» 2026"},
		{"en-US Hebrew first", "", run("en-US", "דצמבר, 2026"), rev("דצמבר") + ", 2026"},
		{"en-US Hebrew cut into runs", "", run("en-US", "B abc ") + run("en-US", "דצמבר") + run("en-US", ", 2026"), "B abc " + rev("דצמבר") + ", 2026"},
		{"en-US number before Hebrew", "", run("en-US", "C ") + run("en-US", "2026 דצמבר"), "C 2026 " + rev("דצמבר")},
		{"en-US Hebrew words, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "abc שלום, עולם def"), "def" + rev("עולם ") + ", " + rev("שלום") + "abc "},
		{"en-US Hebrew, year, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "abc דצמבר, 2026"), ", 2026" + rev("דצמבר") + "abc "},
		{"en-US Hebrew first, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "דצמבר 2026 abc"), "2026 abc" + rev("דצמבר ")},
		{"fa-IR text", "", run("en-US", "text in fa-IR: ") + run("fa-IR", "05/12/2026 15:47"), "text in fa-IR: 15:47 05/12/2026"},
		{"ku-Arab-IQ words", "", run("en-US", "text in ku: ") + run("ku-Arab-IQ", "07 کانونی یەکەم, 2026"), "text in ku: 2026 ," + rev("کانونی یەکەم") + " 07"},
		{"ur-PK text", "", run("en-US", "text in ur-PK: ") + run("ur-PK", "05/12/2026 15:47"), "text in ur-PK: 15:47 05/12/2026"},
		{"yi text", "", run("en-US", "text in yi: ") + run("yi", "05/12/2026 15:47"), "text in yi: 15:47 05/12/2026"},
		{"fa-IR label, rtl paragraph", `<a:pPr rtl="1"/>`, run("fa-IR", "abc: ") + run("he-IL", "05/12/2026 15:47"), "15:47 05/12/2026 :abc"},
		{"he-IL word before en-US", "", run("en-US", "A ") + run("he-IL", "שלום") + run("en-US", " 2026 abc"), "A " + rev("שלום") + " 2026 abc"},
		{"he-IL label and date", "", run("en-US", "A ") + run("he-IL", "abc: ") + run("he-IL", "05/12/2026 15:47"), "A abc: 05/12/2026 15:47"},
		{"ar-SA label and number", "", run("en-US", "B ") + run("ar-SA", "abc ") + run("ar-SA", "1448"), "B abc 1448"},
		{"he-IL label and field", "", run("en-US", "C ") + run("he-IL", "abc: ") + field("he-IL", "datetime12"), "C abc: 05/12/2026 17:50"},
		{"fa-IR label, he-IL date", "", run("en-US", "D ") + run("fa-IR", "abc: ") + run("he-IL", "05/12/2026 15:47"), "D abc15:47 05/12/2026 :"},
		{"he-IL letters and number", "", run("en-US", "F ") + run("he-IL", "abc") + run("he-IL", " 123"), "F abc 123"},
		{"he-IL Latin, number", "", run("en-US", "A ") + run("he-IL", "Hello 123"), "A Hello 123"},
		{"he-IL Latin, number, full stop", "", run("en-US", "C ") + run("he-IL", "Hello world 123."), "C Hello world .123"},
		{"he-IL number, Latin", "", run("en-US", "D ") + run("he-IL", "123 abc"), "D  123abc"},
		{"he-IL full stop, Latin", "", run("en-US", "E ") + run("he-IL", ". abc"), "E  .abc"},
		{"he-IL Latin, comma", "", run("en-US", "F ") + run("he-IL", "abc,"), "F abc,"},
		{"he-IL list number, Latin", "", run("en-US", "G ") + run("he-IL", "1. abc"), "G  .1abc"},
		{"he-IL Latin, full stop", "", run("en-US", "A ") + run("he-IL", "Hello world."), "A Hello world."},
		{"he-IL brackets", "", run("en-US", "H ") + run("he-IL", "(abc) 123"), "H (abc) 123"},
		{"he-IL Latin in brackets, number", "", run("en-US", "A ") + run("he-IL", "abc (def) 123"), "A abc (def) 123"},
		{"he-IL Latin in brackets", "", run("en-US", "B ") + run("he-IL", "(abc)"), "B (abc)"},
		{"he-IL square brackets", "", run("en-US", "E ") + run("he-IL", "[abc] def"), "E [abc] def"},
		{"he-IL bracketed number", "", run("en-US", "C ") + run("he-IL", "abc (123)"), "C abc (123)"},
		{"he-IL bracketed number first", "", run("en-US", "D ") + run("he-IL", "(123) abc"), "D  )123(abc"},
		{"he-IL percent, full stop", "", run("en-US", "F ") + run("he-IL", "abc 50%."), "F abc .50%"},
		{"he-IL number between Latin", "", run("en-US", "G ") + run("he-IL", "abc 123 def"), "G abc 123 def"},
		{"he-IL comma, decimal", "", run("en-US", "H ") + run("he-IL", "Hello, world 1.5"), "H Hello, world 1.5"},
		{"he-IL Latin, number, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "A ") + run("he-IL", "Hello 123"), "123A Hello "},
		{"he-IL brackets, number, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "B ") + run("he-IL", "abc (def) 123"), "123B abc (def) "},
		{"he-IL percent, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "C ") + run("he-IL", "abc 50%."), ".50%C abc "},
		{"he-IL number between Latin, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "D ") + run("he-IL", "abc 123 def"), "def123 D abc "},
		{"he-IL number first, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "E ") + run("he-IL", "123 abc"), "abc 123E "},
		{"he-IL date between Latin, rtl paragraph", `<a:pPr rtl="1"/>`, run("he-IL", "abc: ") + run("he-IL", "05/12/2026 15:47") + run("he-IL", " def"), "def05/12/2026 15:47 abc: "},
		{"en-US runs, Hebrew between", "", run("en-US", "A abc ") + run("en-US", "דצמבר") + run("en-US", " 2026"), "A abc " + rev("דצמבר ") + "2026"},
		{"en-US Hebrew, then a run", "", run("en-US", "B abc דצמבר") + run("en-US", " 2026"), "B abc " + rev("דצמבר ") + "2026"},
		{"fr-FR Hebrew and its space", "", run("en-US", "C abc ") + run("fr-FR", "דצמבר ") + run("en-US", "2026"), "C abc " + rev("דצמבר ") + "2026"},
		{"en-US runs, Hebrew between, rtl paragraph", `<a:pPr rtl="1"/>`, run("en-US", "D abc ") + run("en-US", "דצמבר") + run("en-US", " 2026"), "2026" + rev("דצמבר ") + "D abc "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree := textBox("TB", 0, 0, 9000000, 1000000, `<a:bodyPr wrap="none"/><a:p>`+tc.pPr+tc.runs+`</a:p>`)
			doc, err := Convert(context.Background(), bytes.NewReader(zipFiles(t, deckFiles(testDeck{slides: []testSlide{{tree: tree}}}))), testFonts(t),
				office.Options{PrintDate: time.Date(2026, 12, 5, 17, 50, 55, 0, time.UTC)})
			if err != nil {
				t.Fatal(err)
			}
			if got := visualLine(textRuns(doc)); got != tc.want {
				t.Errorf("line %q, want %q", got, tc.want)
			}
		})
	}
}

// TestText_FieldLanguageIsItsOwn locks the direction of a date field that
// states no language: it reads left to right, as the en-US text it
// prints, where a plain run beside it, and a slide number, take the
// right-to-left language its box's list style states.
//
// # Corpus evidence
//
//   - probe, pptx: pptbidi5-languages.pptx, printed by PowerPoint for the
//     web at 08:00 UTC on 6 December 2026, prints the first two lines
//     below in a box whose list style gives lang="he-IL" to its first
//     level; pptbidi6-runs.pptx, printed at 16:44 UTC that day, the
//     third ("E 9 / 5" on its fifth slide).
func TestText_FieldLanguageIsItsOwn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, runs, want string }{
		{"a field", `<a:fld id="{1}" type="datetime12"><a:rPr/><a:t>X</a:t></a:fld>`, "E 8:00 AM"},
		{"a plain run", `<a:r><a:rPr/><a:t>05/12/2026 15:47</a:t></a:r>`, "E 15:47 05/12/2026"},
		{"a slide number", `<a:fld id="{1}" type="slidenum"><a:rPr/><a:t>‹#›</a:t></a:fld><a:r><a:rPr/><a:t> / 9</a:t></a:r>`, "E 9 / 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree := textBox("TB", 0, 0, 9000000, 1000000, `<a:bodyPr wrap="none"/><a:lstStyle><a:lvl1pPr><a:defRPr lang="he-IL"/></a:lvl1pPr></a:lstStyle>`+
				`<a:p><a:r><a:rPr lang="en-US"/><a:t>E </a:t></a:r>`+tc.runs+`</a:p>`)
			doc, err := Convert(context.Background(), bytes.NewReader(zipFiles(t, deckFiles(testDeck{slides: []testSlide{{tree: tree}}}))), testFonts(t),
				office.Options{PrintDate: time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)})
			if err != nil {
				t.Fatal(err)
			}
			if got := visualLine(textRuns(doc)); got != tc.want {
				t.Errorf("line %q, want %q", got, tc.want)
			}
		})
	}
}

// TestText_ColumnsRightToLeftKeepParagraphDirection locks rtlCol as an
// order of columns alone (ECMA-376 Part 1, 21.1.2.1.1): the paragraphs
// of such a body keep their own direction.
//
// # Corpus evidence
//
//   - probe, pptx: pptbidi5-languages.pptx, printed by PowerPoint for the
//     web at 08:00 UTC on 6 December 2026, lays the paragraph below in
//     the right column of its rtlCol="1" body as "abc: 15:47 05/12/2026",
//     the label at the left; [slides.TextBody.ColumnsRightToLeft] puts
//     the first column at the right.
func TestText_ColumnsRightToLeftKeepParagraphDirection(t *testing.T) {
	t.Parallel()
	tree := textBox("TB", 0, 0, 9000000, 1000000, `<a:bodyPr wrap="square" numCol="2" rtlCol="1"/><a:p>`+
		`<a:r><a:rPr lang="en-US"/><a:t>abc: </a:t></a:r><a:r><a:rPr lang="he-IL"/><a:t>05/12/2026 15:47</a:t></a:r></a:p>`)
	doc, err := Convert(context.Background(), bytes.NewReader(zipFiles(t, deckFiles(testDeck{slides: []testSlide{{tree: tree}}}))), testFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := visualLine(textRuns(doc)), "abc: 15:47 05/12/2026"; got != want {
		t.Errorf("line %q, want %q", got, want)
	}
}

// visualLine returns the characters of the glyphs of runs, which lie on
// one line, from left to right.
func visualLine(runs []*typeset.Text) string {
	type glyph struct {
		x    float64
		text string
	}
	var gs []glyph
	for _, r := range runs {
		for gi, g := range r.Glyphs {
			if r.GlyphText(gi) != "" {
				gs = append(gs, glyph{r.Origin.X + g.X, r.GlyphText(gi)})
			}
		}
	}
	slices.SortStableFunc(gs, func(a, b glyph) int { return cmp.Compare(a.x, b.x) })
	var b strings.Builder
	for _, g := range gs {
		b.WriteString(g.text)
	}
	return b.String()
}

func TestText_InsetsFitTheBox(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, bodyPr string
		want         [4]float64
	}{
		{"insets within the box stay", `<a:bodyPr lIns="12700" tIns="12700" rIns="12700" bIns="12700"/>`, [4]float64{1, 1, 1, 1}},
		{"top and bottom past the height lose half the excess each", `<a:bodyPr lIns="0" tIns="1270000" rIns="0" bIns="0"/>`, [4]float64{55, 0, -45, 0}},
		{"left and right past the width", `<a:bodyPr lIns="762000" tIns="0" rIns="762000" bIns="0"/>`, [4]float64{0, 55, 0, 55}},
		{"an inset the file leaves out keeps its default", `<a:bodyPr tIns="1270000"/>`, [4]float64{100, 7.2, 3.6, 7.2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := oneSlide(t, textBox("TB", 0, 0, 1397000, 127000, tc.bodyPr+`<a:p><a:r><a:t>x</a:t></a:r></a:p>`))
			got := s.Shapes[0].Text.Insets
			for i := range got {
				if d := got[i] - tc.want[i]; d > 1e-6 || d < -1e-6 {
					t.Fatalf("insets %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// TestText_UnstatedKern checks the kerning of a text box run that states
// no kern: none where the presentation has a default text style that
// states none, PowerPoint's built-in kern of 12 points where it has no
// default text style.
func TestText_UnstatedKern(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, presExtra string
		size            int
		unkerned        bool
	}{
		{"default text style, 20 pt", `<p:defaultTextStyle><a:defPPr><a:defRPr lang="en-US"/></a:defPPr></p:defaultTextStyle>`, 2000, true},
		{"no default text style, 20 pt", "", 2000, false},
		{"no default text style, 10 pt", "", 1000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := fmt.Sprintf(`<a:bodyPr/><a:p><a:r><a:rPr sz="%d"/><a:t>x</a:t></a:r></a:p>`, tc.size)
			doc, _ := readDeck(t, testDeck{presExtra: tc.presExtra, slides: []testSlide{{tree: textBox("TB", 0, 0, 914400, 914400, body)}}})
			if got := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs[0].Style.NoKerning; got != tc.unkerned {
				t.Errorf("unkerned %v, want %v", got, tc.unkerned)
			}
		})
	}
}

func TestText_DefaultTab(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body, presExtra string
		want                  float64
	}{
		{"none set", `<a:p><a:r><a:t>x</a:t></a:r></a:p>`, "", 0},
		{"the paragraph's", `<a:p><a:pPr defTabSz="457200"><a:tabLst><a:tab pos="635000"/></a:tabLst></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`, "", 36},
		{"the presentation's default", `<a:p><a:r><a:t>x</a:t></a:r></a:p>`, `<p:defaultTextStyle><a:defPPr defTabSz="1828800"/></p:defaultTextStyle>`, 144},
		{"one that does not parse", `<a:p><a:pPr defTabSz="x"/><a:r><a:t>x</a:t></a:r></a:p>`, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, _ := readDeck(t, testDeck{presExtra: tc.presExtra, slides: []testSlide{{tree: textBox("TB", 0, 0, 914400, 914400, `<a:bodyPr/>`+tc.body)}}})
			p := doc.Slides[0].Shapes[0].Text.Paragraphs[0]
			if p.DefaultTab != tc.want {
				t.Errorf("default tab %v, want %v", p.DefaultTab, tc.want)
			}
			if tc.want == 36 && !slices.Equal(p.TabStops, []float64{50}) {
				t.Errorf("tab stops %v, want the explicit one alone", p.TabStops)
			}
		})
	}
}

func TestText_ShapeTakesNoOtherStyle(t *testing.T) {
	t.Parallel()
	doc, _ := readDeck(t, testDeck{
		masterExtra: strings.Replace(defaultTxStyles, `<p:otherStyle><a:lvl1pPr><a:defRPr sz="1800">`, `<p:otherStyle><a:lvl1pPr><a:defRPr sz="1500">`, 1),
		slides:      []testSlide{{tree: textBox("TB", 0, 0, 914400, 914400, `<a:bodyPr/><a:p><a:r><a:t>x</a:t></a:r></a:p>`)}},
	})
	if s := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs[0].Style; s.Size != 18 {
		t.Errorf("text box size %v, want the default text style's 18", s.Size)
	}
}

// TestText_UnderlineAndStrikeStyles locks the line of each
// ST_TextUnderlineType (ECMA-376 Part 1, 20.1.10.82) and the double
// strike of ST_TextStrikeType (20.1.10.79).
//
// # Corpus evidence
//
//   - litho/pptx: text-character-format prints in PowerPoint dbl and
//     dblStrike as two lines, heavy twice as thick as sng, dotted and
//     dash dotted and dashed, wavy wavy, and words under the spaces too.
func TestText_UnderlineAndStrikeStyles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		u     string
		on    bool
		style css.DecorationStyle
		heavy bool
		kind  css.OfficeUnderline
	}{
		{"none", false, css.DecorationSolid, false, css.OfficeUnderlineNone},
		{"sng", true, css.DecorationSolid, false, css.OfficeUnderlineNone},
		{"words", true, css.DecorationSolid, false, css.OfficeUnderlineNone},
		{"dbl", true, css.DecorationDouble, false, css.OfficeUnderlineNone},
		{"heavy", true, css.DecorationSolid, true, css.OfficeUnderlineNone},
		{"dotted", true, css.DecorationDotted, false, css.PowerPointDotted},
		{"dottedHeavy", true, css.DecorationDotted, true, css.PowerPointDotted},
		{"dash", true, css.DecorationDashed, false, css.PowerPointDash},
		{"dashHeavy", true, css.DecorationDashed, true, css.PowerPointDash},
		{"dashLong", true, css.DecorationDashed, false, css.PowerPointDashLong},
		{"dashLongHeavy", true, css.DecorationDashed, true, css.PowerPointDashLong},
		{"dotDash", true, css.DecorationDashed, false, css.PowerPointDotDash},
		{"dotDashHeavy", true, css.DecorationDashed, true, css.PowerPointDotDash},
		{"dotDotDash", true, css.DecorationDashed, false, css.PowerPointDotDotDash},
		{"dotDotDashHeavy", true, css.DecorationDashed, true, css.PowerPointDotDotDash},
		{"wavy", true, css.DecorationWavy, false, css.PowerPointWavy},
		{"wavyHeavy", true, css.DecorationWavy, true, css.PowerPointWavyHeavy},
		{"wavyDbl", true, css.DecorationWavy, false, css.PowerPointWavyDouble},
	} {
		on, style, heavy := underline(tc.u)
		if on != tc.on || style != tc.style || heavy != tc.heavy {
			t.Errorf("u=%s: %v %v %v, want %v %v %v", tc.u, on, style, heavy, tc.on, tc.style, tc.heavy)
		}
		if kind := underlineKind(tc.u); kind != tc.kind {
			t.Errorf("u=%s: kind %v, want %v", tc.u, kind, tc.kind)
		}
	}
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{
		tree: textBox("TB", 0, 0, 1, 1, `<a:bodyPr/><a:p><a:r><a:rPr u="dottedHeavy" strike="dblStrike"/><a:t>x</a:t></a:r><a:r><a:rPr strike="dblStrike"/><a:t>y</a:t></a:r></a:p>`),
	}}})
	runs := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs
	if s := runs[0].Style; !s.Underline || s.UnderlineStyle != css.DecorationDotted || !s.UnderlineHeavy || !s.Strike || !s.DoubleStrike {
		t.Errorf("run %+v", s)
	}
	if s := runs[1].Style; s.Underline || !s.Strike || !s.DoubleStrike {
		t.Errorf("run %+v", s)
	}
}

// TestText_UnderlineApart reads an underline's own fill and line
// (ECMA-376 Part 1, 21.1.2.3.9 rPr uFill and uLn): uFill's colour, uLn's
// width and colour, and uFillTx and uLnTx leave all three to the text.
func TestText_UnderlineApart(t *testing.T) {
	t.Parallel()
	blue, green := `<a:solidFill><a:srgbClr val="0070C0"/></a:solidFill>`, `<a:solidFill><a:srgbClr val="00B050"/></a:solidFill>`
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{
		tree: textBox("TB", 0, 0, 1, 1, `<a:bodyPr/><a:p>`+
			`<a:r><a:rPr u="sng"><a:uFill>`+blue+`</a:uFill></a:rPr><a:t>a</a:t></a:r>`+
			`<a:r><a:rPr u="sng"><a:uLn w="38100">`+green+`</a:uLn><a:uFill>`+blue+`</a:uFill></a:rPr><a:t>b</a:t></a:r>`+
			`<a:r><a:rPr u="sng"><a:uLnTx/><a:uFillTx/></a:rPr><a:t>c</a:t></a:r></a:p>`),
	}}})
	runs := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs
	for i, want := range []struct {
		fill, line css.Color
		width      float64
	}{{rgb(0x0070C0), css.Color{}, 0}, {rgb(0x0070C0), rgb(0x00B050), 3}, {css.Color{}, css.Color{}, 0}} {
		s := runs[i].Style
		if !sameColor(s.UnderlineColor, want.fill) || s.UnderlineColor.A != want.fill.A || !sameColor(s.UnderlineLineColor, want.line) || s.UnderlineLineColor.A != want.line.A || s.UnderlineWidth != want.width {
			t.Errorf("run %d underline fill %+v line %+v at %v, want %+v, %+v at %v", i, s.UnderlineColor, s.UnderlineLineColor, s.UnderlineWidth, want.fill, want.line, want.width)
		}
	}
}

// TestOuterShadow_RotWithShape reads outerShdw rotWithShape (ECMA-376
// Part 1, 20.1.8.45), true when absent by the schema's default.
func TestOuterShadow_RotWithShape(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		xml  string
		want bool
	}{
		{`<a:outerShdw xmlns:a="` + ooxml.NSA + `" dist="38100"/>`, true},
		{`<a:outerShdw xmlns:a="` + ooxml.NSA + `" dist="38100" rotWithShape="0"/>`, false},
		{`<a:outerShdw xmlns:a="` + ooxml.NSA + `" dist="38100" rotWithShape="1"/>`, true},
	} {
		e, err := ooxml.Parse(t.Context(), []byte(tc.xml), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := outerShadow(e, typeset.Rect{Width: 10, Height: 10}).RotateWithShape; got != tc.want {
			t.Errorf("%s: %v, want %v", tc.xml, got, tc.want)
		}
	}
}

// TestText_Highlight checks that a run's highlight is read, and a run
// without one has none.
func TestText_Highlight(t *testing.T) {
	t.Parallel()
	doc, _ := readDeck(t, testDeck{slides: []testSlide{{
		tree: textBox("TB", 0, 0, 1, 1, `<a:bodyPr/><a:p><a:r><a:rPr><a:highlight><a:srgbClr val="00FF00"/></a:highlight></a:rPr><a:t>x</a:t></a:r><a:r><a:t>y</a:t></a:r></a:p>`),
	}}})
	runs := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs
	if h := runs[0].Style.Highlight; !sameColor(h, rgb(0x00FF00)) {
		t.Errorf("highlight %+v, want green", h)
	}
	if h := runs[1].Style.Highlight; h.A != 0 {
		t.Errorf("highlight %+v, want none", h)
	}
}

// A field type the clause does not name keeps the text the file saved
// (ECMA-376 Part 1, 21.1.2.2.4), one that only starts as a date's among
// them.
func TestFieldOf_UnknownTypeKeepsItsText(t *testing.T) {
	t.Parallel()
	for typ, want := range map[string]slides.Field{
		"slidenum":          slides.FieldSlideNumber,
		"datetime":          slides.FieldDate,
		"datetime9":         slides.FieldDate,
		"datetimeFigureOut": slides.FieldDate,
		"datetime12":        slides.FieldTime,
		"datetime'1''7'":    slides.FieldNone,
		"datetime14":        slides.FieldNone,
		"footer":            slides.FieldNone,
	} {
		if got := fieldOf(typ); got != want {
			t.Errorf("fieldOf(%q) = %v, want %v", typ, got, want)
		}
	}
}

// TestText_DateFieldLocale locks the language a date field takes from the
// conversion's locale: a run that states none prints as a run of the
// locale's language, a run that states one keeps it.
func TestText_DateFieldLocale(t *testing.T) {
	tree := phShape("Box", "", -1, 0, 0, 9144000, 914400, `<a:bodyPr/><a:lstStyle/>`+
		`<a:p><a:fld id="{1}" type="datetime1"><a:t>1/1/2026</a:t></a:fld></a:p>`+
		`<a:p><a:fld id="{2}" type="datetime1"><a:rPr lang="en-US"/><a:t>1/1/2026</a:t></a:fld></a:p>`)
	for _, tc := range []struct {
		loc        models.Locale
		plain, set string
	}{
		{"", "M/D/YYYY", "M/D/YYYY"},
		{models.LocaleDeDE, "DD.MM.YYYY", "M/D/YYYY"},
		{models.LocaleFrFR, "DD/MM/YYYY", "M/D/YYYY"},
		{models.LocaleJaJP, "M/D/YYYY", "M/D/YYYY"},
	} {
		doc, _, _, err := load(context.Background(), bytes.NewReader(zipFiles(t, deckFiles(testDeck{slides: []testSlide{{tree: tree}}}))), testFonts(t), office.Options{Locale: tc.loc})
		if err != nil {
			t.Fatal(err)
		}
		body := shapeNamed(doc.Slides[0].Shapes, "Box").Text
		if got := body.Paragraphs[0].Runs[0].Format; got != tc.plain {
			t.Errorf("%q: a run of no language prints %q, want %q", tc.loc, got, tc.plain)
		}
		if got := body.Paragraphs[1].Runs[0].Format; got != tc.set {
			t.Errorf("%q: an en-US run prints %q, want %q", tc.loc, got, tc.set)
		}
	}
}

// TestDirectionPieces_Cap locks the bound on the pieces of one run: a run
// that would be cut into more than maxDirectionPieces keeps its
// paragraph's context, whole.
func TestDirectionPieces_Cap(t *testing.T) {
	t.Parallel()
	under := strings.Repeat("a ש ", maxDirectionPieces/2)
	if got := directionPieces("en-US", under, false); len(got) != maxDirectionPieces {
		t.Errorf("%d pieces, want %d", len(got), maxDirectionPieces)
	}
	if got := directionPieces("en-US", under+"a", false); got != nil {
		t.Errorf("%d pieces past the cap, want none", len(got))
	}
}

// FuzzDirectionPieces checks that the pieces of a run, when it is cut,
// hold its text in order, alternate in direction and stay within the
// bound.
func FuzzDirectionPieces(f *testing.F) {
	f.Add("en-US", "abc דצמבר، 2026", false)
	f.Add("en-US", "abc \xd7", false)
	f.Add("en-US", " 2026", true)
	f.Fuzz(func(t *testing.T, lang, text string, afterRTL bool) {
		pieces := directionPieces(lang, text, afterRTL)
		if pieces == nil {
			return
		}
		if len(pieces) > maxDirectionPieces {
			t.Fatalf("%d pieces", len(pieces))
		}
		var b strings.Builder
		for i, p := range pieces {
			if p.text == "" || (i > 0 && p.rtl == pieces[i-1].rtl) {
				t.Fatalf("pieces %+v", pieces)
			}
			b.WriteString(p.text)
		}
		if b.String() != text {
			t.Fatalf("pieces %+v of %q", pieces, text)
		}
	})
}

// TestText_TabStopsPastTheCapReported reports the tab stops a paragraph
// leaves out past maxTabStops, a hanging indent's stop among them, and
// nothing at the cap.
func TestText_TabStopsPastTheCapReported(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		n       int
		hanging bool
		want    int
	}{{maxTabStops, false, 0}, {maxTabStops - 1, true, 0}, {maxTabStops + 1, false, 1}, {maxTabStops, true, 1}} {
		var stops strings.Builder
		for i := range tc.n {
			fmt.Fprintf(&stops, `<a:tab pos="%d"/>`, (i+1)*12700)
		}
		ppr := `<a:pPr marL="0" indent="0">`
		if tc.hanging {
			ppr = `<a:pPr marL="457200" indent="-457200">`
		}
		body := `<a:bodyPr/><a:p>` + ppr + `<a:tabLst>` + stops.String() + `</a:tabLst></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`
		doc, warnings := readDeck(t, testDeck{slides: []testSlide{{tree: textBox("TB", 0, 0, 914400, 914400, body)}}})
		if got := len(doc.Slides[0].Shapes[0].Text.Paragraphs[0].TabStops); got != maxTabStops && tc.want == 1 {
			t.Errorf("%d stops, hanging %v: the paragraph keeps %d", tc.n, tc.hanging, got)
		}
		got := 0
		for _, w := range warnings {
			if w.Code == warn.LimitReached && w.Effect == warn.Omitted && strings.Contains(w.Message, "tab stops") {
				got++
			}
		}
		if got != tc.want {
			t.Errorf("%d stops, hanging %v: %d tab stop warnings, want %d: %+v", tc.n, tc.hanging, got, tc.want, warnings)
		}
	}
}
