package docx

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestRuns_WordAutospace spaces East Asian text from Latin letters unless
// autoSpaceDE is off and from digits unless autoSpaceDN is off, at a
// paragraph, its style or the document defaults, in a document under
// useFELayout, without run defaults or with run defaults naming an East
// Asian face, whatever language its run defaults state, by a quarter of the run's size rounded up to a quarter
// point (see document.autospace, document.eastAsianSpacing and
// wordAutospace).
func TestRuns_WordAutospace(t *testing.T) {
	t.Parallel()
	const both = css.AutospaceIdeographAlpha | css.AutospaceIdeographNumeric
	const fe = `<w:useFELayout/>`
	const zh = `<w:rPrDefault><w:rPr><w:lang w:val="en-US" w:eastAsia="zh-CN"/></w:rPr></w:rPrDefault>`
	for _, tc := range []struct {
		name, compat, run, defaults, style, ppr string
		want                                    css.TextAutospace
	}{
		{"absent", fe, zh, ``, ``, ``, both},
		{"no run defaults", ``, ``, ``, ``, ``, both},
		{"no run defaults, east asian layout off", `<w:useFELayout w:val="0"/>`, ``, ``, ``, ``, both},
		{"chinese defaults", ``, zh, ``, ``, ``, 0},
		{"korean defaults", ``, `<w:rPrDefault><w:rPr><w:lang w:eastAsia="ko-KR"/></w:rPr></w:rPrDefault>`, ``, ``, ``, 0},
		{"empty run defaults", ``, `<w:rPrDefault><w:rPr/></w:rPrDefault>`, ``, ``, ``, 0},
		{"run defaults without a language", ``, `<w:rPrDefault><w:rPr><w:sz w:val="22"/></w:rPr></w:rPrDefault>`, ``, ``, ``, 0},
		{"run defaults naming an east asian face", ``, `<w:rPrDefault><w:rPr><w:rFonts w:eastAsia="MS Mincho"/><w:lang w:eastAsia="ja-JP"/></w:rPr></w:rPrDefault>`, ``, ``, ``, both},
		{"run defaults naming a latin face", ``, `<w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri"/><w:lang w:eastAsia="ja-JP"/></w:rPr></w:rPrDefault>`, ``, ``, ``, 0},
		{"run defaults naming a theme face", ``, `<w:rPrDefault><w:rPr><w:rFonts w:eastAsiaTheme="minorHAnsi"/></w:rPr></w:rPrDefault>`, ``, ``, ``, 0},
		{"letters off", fe, zh, ``, ``, `<w:autoSpaceDE w:val="0"/>`, css.AutospaceIdeographNumeric},
		{"digits off", fe, zh, ``, ``, `<w:autoSpaceDN w:val="0"/>`, css.AutospaceIdeographAlpha},
		{"style off", fe, zh, ``, `<w:autoSpaceDE w:val="0"/><w:autoSpaceDN w:val="0"/>`, ``, 0},
		{"defaults off", fe, zh, `<w:autoSpaceDE w:val="0"/>`, ``, ``, css.AutospaceIdeographNumeric},
		{"paragraph on over style", fe, zh, ``, `<w:autoSpaceDE w:val="0"/>`, `<w:autoSpaceDE/>`, both},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			settings := `<w:settings ` + nsDecl + `><w:compat>` + tc.compat + `</w:compat></w:settings>`
			styles := `<w:styles ` + nsDecl + `><w:docDefaults>` + tc.run + `<w:pPrDefault><w:pPr>` + tc.defaults + `</w:pPr></w:pPrDefault></w:docDefaults>` +
				`<w:style w:type="paragraph" w:styleId="P"><w:pPr>` + tc.style + `</w:pPr></w:style></w:styles>`
			body := `<w:p><w:pPr><w:pStyle w:val="P"/>` + tc.ppr + `</w:pPr><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>中文English混排123数字</w:t></w:r></w:p>`
			b := build(t, body, map[string]string{"word/settings.xml": settings, "word/styles.xml": styles})
			// The run's ideographs, set in its East Asian face, are text
			// apart from its Latin letters and digits: each takes the
			// paragraph's autospace.
			texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text })
			if len(texts) == 0 {
				t.Fatal("no text")
			}
			for _, tn := range texts {
				st := tn.Style
				if st.TextAutospace != tc.want {
					t.Fatalf("%q: text-autospace %b, want %b", tn.Text, st.TextAutospace, tc.want)
				}
				if tc.want != 0 {
					if got := st.TextAutospaceSize * st.FontSize; math.Abs(got-2.75) > 1e-9 {
						t.Errorf("%q: autospace %.4f points at 10.5, want 2.75", tn.Text, got)
					}
				}
			}
		})
	}
}

// TestWordAutospace rounds a quarter of the size up to a quarter point.
func TestWordAutospace(t *testing.T) {
	t.Parallel()
	for size, want := range map[float64]float64{10: 2.5, 10.5: 2.75, 11: 2.75, 11.5: 3, 12: 3, 18: 4.5, 9.000000001: 2.25} {
		if got := wordAutospace(size); got != want {
			t.Errorf("wordAutospace(%v) = %v, want %v", size, got, want)
		}
	}
}

// TestParagraphs_OverflowPunctuation lets a paragraph's line-ending
// punctuation hang under useFELayout before compatibility mode 15, and
// from mode 15 under Word's East Asian spacing unless punctuation
// compresses, unless overflowPunct is off, at the paragraph or its style
// (see document.overflowPunctuation).
func TestParagraphs_OverflowPunctuation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, compat, style, ppr string
		want                     bool
	}{
		{"absent", feLayout, ``, ``, true},
		{"off", feLayout, ``, `<w:overflowPunct w:val="0"/>`, false},
		{"style off", feLayout, `<w:overflowPunct w:val="0"/>`, ``, false},
		{"paragraph on over style", feLayout, `<w:overflowPunct w:val="0"/>`, `<w:overflowPunct/>`, true},
		{"without useFELayout", ``, ``, `<w:overflowPunct/>`, false},
		{"compatibility mode 15", feLayout15, ``, `<w:overflowPunct/>`, true},
		{"mode 15 compressing", `<w:characterSpacingControl w:val="compressPunctuation"/>` + feLayout15, ``, ``, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			styles := `<w:styles ` + nsDecl + `><w:style w:type="paragraph" w:styleId="P"><w:pPr>` + tc.style + `</w:pPr></w:style></w:styles>`
			body := `<w:p><w:pPr><w:pStyle w:val="P"/>` + tc.ppr + `</w:pPr><w:r><w:t>中文，中文</w:t></w:r></w:p>`
			settings := `<w:settings ` + nsDecl + `>` + tc.compat + `</w:settings>`
			b := build(t, body, map[string]string{"word/styles.xml": styles, "word/settings.xml": settings})
			paras := find(b.root, func(n *layout.Node) bool {
				return n.Kind == layout.Element && n.Style != nil && len(find(n, func(c *layout.Node) bool { return c.Kind == layout.Text })) > 0 && n.Style.Display == css.Block
			})
			if len(paras) == 0 {
				t.Fatal("no paragraph")
			}
			if got := paras[len(paras)-1].Style.OverflowPunctuation; got != tc.want {
				t.Errorf("overflow punctuation %v, want %v", got, tc.want)
			}
		})
	}
}

// feLayout is the compatibility setting useFELayout (ECMA-376 Part 1,
// 17.15.3.3), Word's East Asian layout.
const feLayout = `<w:compat><w:useFELayout/></w:compat>`

// compatMode15 is Word 2013's compatibility mode (MS-DOCX, 2.3.4
// compatibilityMode 15).
const compatMode15 = `<w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat>`

// feLayout15 is useFELayout in Word 2013's compatibility mode (MS-DOCX,
// 2.3.4 compatibilityMode 15).
const feLayout15 = `<w:compat><w:useFELayout/><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat>`

// TestRuns_FullwidthPunctuation keeps adjacent fullwidth punctuation full
// width in a Word document unless characterSpacingControl compresses
// punctuation under useFELayout before compatibility mode 15, or from
// mode 15 under Word's East Asian spacing in a run it kerns (see
// document.blockOf and document.runStyle).
func TestRuns_FullwidthPunctuation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, settings, rpr string
		full                bool
	}{
		{"absent", ``, ``, true},
		{"doNotCompress", `<w:characterSpacingControl w:val="doNotCompress"/>`, ``, true},
		{"compressPunctuation", `<w:characterSpacingControl w:val="compressPunctuation"/>` + feLayout, ``, false},
		{"compressPunctuation without useFELayout", `<w:characterSpacingControl w:val="compressPunctuation"/>`, ``, true},
		{"compressPunctuation in mode 15", `<w:characterSpacingControl w:val="compressPunctuation"/>` + feLayout15, `<w:kern w:val="0"/>`, true},
		{"kerned in mode 15", `<w:characterSpacingControl w:val="doNotCompress"/>` + feLayout15, `<w:kern w:val="2"/>`, false},
		{"kerned below its size in mode 15", feLayout15, `<w:kern w:val="40"/>`, true},
		{"kerned before mode 15", feLayout, `<w:kern w:val="2"/>`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			settings := `<w:settings ` + nsDecl + `>` + tc.settings + `</w:settings>`
			b := build(t, `<w:p><w:r><w:rPr>`+tc.rpr+`</w:rPr><w:t>“引号”、（括号）</w:t></w:r></w:p>`, map[string]string{"word/settings.xml": settings})
			texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text })
			if len(texts) != 1 {
				t.Fatalf("%d texts, want 1", len(texts))
			}
			if got := texts[0].Style.NoSpacingTrim; got != tc.full {
				t.Errorf("full width %v, want %v", got, tc.full)
			}
		})
	}
}

// TestParagraphs_CompressPunctuation narrows punctuation to fit a line
// under characterSpacingControl compressPunctuation or
// compressPunctuationAndJapaneseKana with useFELayout before compatibility
// mode 15, or under Word's East Asian spacing from mode 15, and not under
// doNotCompress, without the setting, or without either (see
// document.blockOf).
func TestParagraphs_CompressPunctuation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, settings string
		want           bool
	}{
		{"absent", ``, false},
		{"doNotCompress", `<w:characterSpacingControl w:val="doNotCompress"/>`, false},
		{"compressPunctuation", `<w:characterSpacingControl w:val="compressPunctuation"/>` + feLayout, true},
		{"and kana", `<w:characterSpacingControl w:val="compressPunctuationAndJapaneseKana"/>` + feLayout, true},
		{"without useFELayout", `<w:characterSpacingControl w:val="compressPunctuation"/>`, false},
		{"compatibility mode 15", `<w:characterSpacingControl w:val="compressPunctuation"/>` + feLayout15, true},
		{"mode 15 without East Asian spacing", `<w:characterSpacingControl w:val="compressPunctuation"/>` + compatMode15, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			settings := `<w:settings ` + nsDecl + `>` + tc.settings + `</w:settings>`
			// Run defaults that name no East Asian typeface turn Word's
			// East Asian spacing off without useFELayout.
			styles := `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="22"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`
			b := build(t, `<w:p><w:r><w:t>中文，中文</w:t></w:r></w:p>`, map[string]string{"word/settings.xml": settings, "word/styles.xml": styles})
			texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text })
			if len(texts) != 1 {
				t.Fatalf("%d texts, want 1", len(texts))
			}
			if got := texts[0].Style.CompressPunctuation; got != tc.want {
				t.Errorf("compress punctuation %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRuns_WideLetterSpacing spaces a run's double-byte characters twice
// by its w:spacing under balanceSingleByteDoubleByteWidth only (see
// document.applyRun).
func TestRuns_WideLetterSpacing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, compat string
		want         bool
	}{
		{"balanceSingleByteDoubleByteWidth", `<w:compat><w:balanceSingleByteDoubleByteWidth/></w:compat>`, true},
		{"useFELayout alone", feLayout, false},
		{"absent", ``, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			settings := `<w:settings ` + nsDecl + `>` + tc.compat + `</w:settings>`
			b := build(t, `<w:p><w:r><w:rPr><w:spacing w:val="40"/></w:rPr><w:t>汉字排版</w:t></w:r></w:p>`, map[string]string{"word/settings.xml": settings})
			texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text })
			if len(texts) != 1 {
				t.Fatalf("%d texts, want 1", len(texts))
			}
			if got := texts[0].Style.WideLetterSpacing; got != tc.want {
				t.Errorf("wide letter spacing %v, want %v", got, tc.want)
			}
		})
	}
}
