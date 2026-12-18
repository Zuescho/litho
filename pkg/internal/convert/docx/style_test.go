package docx

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

func TestRunProperties(t *testing.T) {
	t.Parallel()
	theme := `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:themeElements><a:clrScheme name="x">` +
		`<a:dk1><a:srgbClr val="000000"/></a:dk1><a:accent1><a:srgbClr val="4F81BD"/></a:accent1></a:clrScheme>` +
		`<a:fontScheme name="x"><a:majorFont><a:latin typeface="Major Face"/><a:ea typeface=""/><a:cs typeface=""/></a:majorFont>` +
		`<a:minorFont><a:latin typeface="Minor Face"/><a:ea typeface="EA Face"/><a:cs typeface=""/></a:minorFont></a:fontScheme></a:themeElements></a:theme>`
	styles := stylesPart(`<w:style w:type="character" w:styleId="Strong"><w:rPr><w:b/></w:rPr></w:style>` +
		`<w:style w:type="character" w:styleId="Emph"><w:basedOn w:val="Strong"/><w:rPr><w:i/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Big"><w:rPr><w:sz w:val="40"/><w:color w:val="00FF00"/></w:rPr></w:style>`)
	run := func(rpr, text string) string {
		return `<w:r><w:rPr>` + rpr + `</w:rPr><w:t xml:space="preserve">` + text + `</w:t></w:r>`
	}
	body := `<w:p>` +
		run(`<w:rStyle w:val="Emph"/>`, "chain") +
		run(`<w:b/><w:i/><w:sz w:val="28"/><w:color w:val="FF0000"/>`, "direct") +
		run(`<w:rFonts w:asciiTheme="minorHAnsi" w:eastAsiaTheme="minorEastAsia"/>`, "theme") +
		run(`<w:color w:val="auto" w:themeColor="accent1"/>`, "themecolor") +
		run(`<w:color w:val="000000" w:themeColor="accent1" w:themeShade="BF"/>`, "storedblack") +
		run(`<w:shd w:val="clear" w:color="auto" w:fill="000000" w:themeFill="accent1"/>`, "themefill") +
		run(`<w:u w:val="double" w:color="0000FF"/><w:dstrike/>`, "lines") +
		run(`<w:caps/><w:highlight w:val="yellow"/>`, "caps") +
		run(`<w:smallCaps/><w:spacing w:val="40"/><w:w w:val="150"/>`, "small") +
		run(`<w:vertAlign w:val="superscript"/>`, "sup") +
		run(`<w:position w:val="6"/>`, "raised") +
		run(`<w:shd w:val="clear" w:color="auto" w:fill="000000"/>`, "dark") +
		run(`<w:shd w:val="clear" w:color="auto" w:fill="3060C0"/>`, "midblue") +
		run(`<w:shadow/>`, "shadow") +
		run(`<w:lang w:val="fr-FR"/>`, "langue") +
		run(`<w:vanish/>`, "HIDDEN") +
		`</w:p><w:p><w:pPr><w:pStyle w:val="Big"/></w:pPr>` + run(``, "styled") + run(`<w:b w:val="0"/><w:sz w:val="20"/>`, "unbold") + `</w:p>`
	b := build(t, body, map[string]string{"word/styles.xml": styles, "word/theme/theme1.xml": theme})
	if got := textOf(b.root); contains(got, "HIDDEN") {
		t.Errorf("hidden text built: %q", got)
	}
	for _, tc := range []struct {
		text  string
		check func(*css.Style) bool
	}{
		{"chain", func(s *css.Style) bool {
			return s.FontWeight == 700 && s.FontStyle == css.FontItalic && s.FontSize == 10
		}},
		{"direct", func(s *css.Style) bool {
			return s.FontWeight == 700 && s.FontStyle == css.FontItalic && s.FontSize == 14 && s.Color == css.Color{R: 1, A: 1}
		}},
		{"theme", func(s *css.Style) bool {
			// The high ANSI face the defaults set stays; the theme sets the
			// ASCII and East Asian ones.
			return strings.Join(s.FontFamilies, "|") == "Minor Face|Test Sans|Noto Sans|DejaVu Sans|EA Face"
		}},
		{"themecolor", func(s *css.Style) bool { return s.Color.B > 0.7 && s.Color.R < 0.4 }},
		// Word paints the theme colour, not the value stored beside it.
		{"storedblack", func(s *css.Style) bool {
			return s.Color == css.Color{R: 54.0 / 255, G: 96.0 / 255, B: 145.0 / 255, A: 1}
		}},
		{"themefill", func(s *css.Style) bool {
			return s.BackgroundColor == css.Color{R: 0x4F / 255.0, G: 0x81 / 255.0, B: 0xBD / 255.0, A: 1}
		}},
		{"lines", func(s *css.Style) bool {
			return s.TextDecoration == css.Underline|css.LineThrough && s.TextDecorationStyle == css.DecorationDouble && s.TextDecorationColor == css.Color{B: 1, A: 1}
		}},
		{"caps", func(s *css.Style) bool {
			return s.TextTransform == css.Uppercase && s.BackgroundColor == css.Color{R: 1, G: 1, A: 1}
		}},
		{"small", func(s *css.Style) bool {
			return s.FontVariant == css.SmallCaps && s.WordSmallCaps && s.LetterSpacing == css.Pts(2) && s.TextScale == 1.5
		}},
		{"sup", func(s *css.Style) bool {
			return s.VerticalAlign.Kind == css.AlignLength && s.VerticalAlign.Length.Value > 0 && s.FontSize < 10
		}},
		{"raised", func(s *css.Style) bool {
			return s.VerticalAlign == css.VerticalAlign{Kind: css.AlignLength, Length: css.Pts(3)}
		}},
		{"dark", func(s *css.Style) bool { return s.Color == css.Color{R: 1, G: 1, B: 1, A: 1} }},
		// Word keeps automatic text black on 3060C0.
		{"midblue", func(s *css.Style) bool { return s.Color == css.Color{A: 1} }},
		{"shadow", func(s *css.Style) bool { return len(s.TextShadow) == 1 }},
		{"styled", func(s *css.Style) bool { return s.FontSize == 20 && s.Color == css.Color{G: 1, A: 1} }},
		{"unbold", func(s *css.Style) bool { return s.FontWeight == 400 && s.FontSize == 10 }},
	} {
		if st := runWith(t, b.root, tc.text).Style; !tc.check(st) {
			t.Errorf("run %q: style %+v", tc.text, *st)
		}
	}
	if l := runWith(t, b.root, "langue").Lang; l != "fr-FR" {
		t.Errorf("lang = %q", l)
	}
}

// TestRunProperties_ThemelessPackage holds a document without a theme part
// to Office's theme: Word sets its theme fonts in Calibri and paints its
// scheme colours in Office 2013's accents.
func TestRunProperties_ThemelessPackage(t *testing.T) {
	t.Parallel()
	run := func(rpr, text string) string {
		return `<w:r><w:rPr>` + rpr + `</w:rPr><w:t xml:space="preserve">` + text + `</w:t></w:r>`
	}
	body := `<w:p>` + run(`<w:rFonts w:asciiTheme="minorHAnsi" w:hAnsiTheme="minorHAnsi"/>`, "minor") +
		run(`<w:rFonts w:asciiTheme="majorHAnsi" w:hAnsiTheme="majorHAnsi"/>`, "major") +
		run(`<w:color w:val="auto" w:themeColor="accent2"/>`, "accent") + `</w:p>`
	b := build(t, body, nil)
	if f := runWith(t, b.root, "minor").Style.FontFamilies; len(f) == 0 || f[0] != "Calibri" {
		t.Errorf("minor theme font: families %q, want Calibri first", f)
	}
	if f := runWith(t, b.root, "major").Style.FontFamilies; len(f) == 0 || f[0] != "Calibri Light" {
		t.Errorf("major theme font: families %q, want Calibri Light first", f)
	}
	if c, want := runWith(t, b.root, "accent").Style.Color, (css.Color{R: 0xed / 255.0, G: 0x7d / 255.0, B: 0x31 / 255.0, A: 1}); c != want {
		t.Errorf("accent2 = %+v, want %+v", c, want)
	}
}

// TestAutomaticText_TurnsWhiteOnItsShading checks the background that
// decides the colour of automatic text, as Word paints it in a probe: a
// run's shading, else its paragraph's, else its cell's; never a
// highlight.
func TestAutomaticText_TurnsWhiteOnItsShading(t *testing.T) {
	t.Parallel()
	shd := func(fill string) string { return `<w:shd w:val="clear" w:color="auto" w:fill="` + fill + `"/>` }
	run := func(rpr, text string) string {
		return `<w:r><w:rPr>` + rpr + `</w:rPr><w:t xml:space="preserve">` + text + `</w:t></w:r>`
	}
	cell := func(fill, text string) string {
		return `<w:tc><w:tcPr><w:tcW w:w="2400" w:type="dxa"/>` + shd(fill) + `</w:tcPr><w:p>` + run(``, text) + `</w:p></w:tc>`
	}
	body := `<w:p>` + run(shd("383838"), "run383838") + run(shd("404040"), "run404040") + run(shd("C00000"), "runC00000") +
		run(shd("008000"), "run008000") + run(`<w:highlight w:val="black"/>`, "hlblack") + run(`<w:highlight w:val="darkBlue"/>`, "hldarkblue") + `</w:p>` +
		`<w:p><w:pPr>` + shd("202020") + `</w:pPr>` + run(``, "para202020") + run(shd("FFFFFF"), "runwhite") + `</w:p>` +
		`<w:p><w:pPr>` + shd("404040") + `</w:pPr>` + run(``, "para404040") + `</w:p>` +
		`<w:tbl><w:tblPr><w:tblW w:w="7200" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="2400"/><w:gridCol w:w="2400"/></w:tblGrid><w:tr>` +
		cell("202020", "cell202020") + cell("606060", "cell606060") + `</w:tr></w:tbl>` +
		`<w:p>` + run(``, "after") + `</w:p>`
	b := build(t, body, nil)
	white, black := css.Color{R: 1, G: 1, B: 1, A: 1}, css.Color{A: 1}
	for _, tc := range []struct {
		text string
		want css.Color
	}{
		{"run383838", white}, {"run404040", black}, {"runC00000", white}, {"run008000", black},
		{"hlblack", black}, {"hldarkblue", black},
		{"para202020", white}, {"runwhite", black}, {"para404040", black},
		{"cell202020", white}, {"cell606060", black}, {"after", black},
	} {
		if st := runWith(t, b.root, tc.text).Style; st.Color != tc.want {
			t.Errorf("run %q: colour %+v, want %+v", tc.text, st.Color, tc.want)
		}
	}
}

// TestHighlight_TakesWordsShadesInWord2013Documents checks the colours
// Word paints the highlights in: its own dark shades in a document of
// compatibility mode 15, the clause's in one of no mode.
func TestHighlight_TakesWordsShadesInWord2013Documents(t *testing.T) {
	t.Parallel()
	run := func(name string) string {
		return `<w:r><w:rPr><w:highlight w:val="` + name + `"/></w:rPr><w:t>` + name + `</w:t></w:r>`
	}
	body := `<w:p>` + run("darkBlue") + run("darkMagenta") + run("lightGray") + run("yellow") + `</w:p>`
	compat15 := map[string]string{"word/settings.xml": `<w:settings ` + nsDecl + `><w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat></w:settings>`}
	hex := func(h string) css.Color { c, _ := ooxml.HexColor(h); return c }
	for _, tc := range []struct {
		parts      map[string]string
		name, want string
	}{
		{compat15, "darkBlue", "00008B"}, {compat15, "darkMagenta", "800080"}, {compat15, "lightGray", "D3D3D3"}, {compat15, "yellow", "FFFF00"},
		{nil, "darkBlue", "000080"}, {nil, "lightGray", "C0C0C0"},
	} {
		b := build(t, body, tc.parts)
		if got := runWith(t, b.root, tc.name).Style.BackgroundColor; got != hex(tc.want) {
			t.Errorf("%s (mode 15: %v): %+v, want %s", tc.name, tc.parts != nil, got, tc.want)
		}
	}
}

// contains reports whether s holds sub.
func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TestParagraphProperties_CharacterIndents reads indents in character
// units (17.3.1.12 leftChars, rightChars, firstLineChars, hangingChars,
// in hundredths of a character) as hundredths of the document's default
// run size, over the indents in twips, a value of 0 leaving those.
func TestParagraphProperties_CharacterIndents(t *testing.T) {
	t.Parallel()
	// The default run of stylesPart is 10 points.
	styles := stylesPart(`<w:style w:type="paragraph" w:styleId="Deep"><w:pPr><w:ind w:left="1800" w:leftChars="1844"/></w:pPr><w:rPr><w:sz w:val="32"/></w:rPr></w:style>`)
	p := func(ppr, text string) string {
		return `<w:p><w:pPr>` + ppr + `</w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	body := p(`<w:ind w:left="630" w:leftChars="250" w:right="315" w:rightChars="150"/>`, "chars") +
		p(`<w:ind w:left="440" w:leftChars="0" w:firstLine="440" w:firstLineChars="200"/>`, "first") +
		p(`<w:ind w:left="660" w:hanging="660" w:hangingChars="300"/>`, "hanging") +
		p(`<w:pStyle w:val="Deep"/>`, "styled")
	b := build(t, body, map[string]string{"word/styles.xml": styles})
	for _, tc := range []struct {
		text                string
		left, right, indent float64
	}{{"chars", 25, 15, 0}, {"first", 22, 0, 20}, {"hanging", 33, 0, -30}, {"styled", 184.4, 0, 0}} {
		for _, n := range role(b.root, "P") {
			if textOf(n) != tc.text {
				continue
			}
			s := n.Style
			if math.Abs(s.Margin[css.Left].Value-tc.left) > 1e-9 || math.Abs(s.Margin[css.Right].Value-tc.right) > 1e-9 || math.Abs(s.TextIndent.Value-tc.indent) > 1e-9 {
				t.Errorf("%s: left %v right %v indent %v, want %v %v %v", tc.text, s.Margin[css.Left], s.Margin[css.Right], s.TextIndent, tc.left, tc.right, tc.indent)
			}
		}
	}
}

func TestParagraphProperties(t *testing.T) {
	t.Parallel()
	settings := `<w:settings ` + nsDecl + `><w:defaultTabStop w:val="360"/></w:settings>`
	styles := stylesPart(`<w:style w:type="paragraph" w:styleId="Indented"><w:pPr><w:ind w:left="1440"/><w:spacing w:before="240" w:after="120"/></w:pPr></w:style>`)
	p := func(ppr, text string) string {
		return `<w:p><w:pPr>` + ppr + `</w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	body := p(`<w:jc w:val="center"/>`, "center") +
		p(`<w:jc w:val="both"/><w:ind w:left="720" w:right="360" w:firstLine="360"/>`, "justify") +
		p(`<w:ind w:left="1440" w:hanging="720"/><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="5000"/><w:tab w:val="bar" w:pos="3000"/><w:tab w:val="left" w:pos="100"/></w:tabs>`, "tabs") +
		p(`<w:spacing w:line="360" w:lineRule="exact"/>`, "exact") +
		p(`<w:spacing w:line="480" w:lineRule="atLeast"/>`, "atleast") +
		p(`<w:spacing w:line="360" w:lineRule="auto"/>`, "proportional") +
		p(`<w:spacing w:line="240" w:lineRule="auto"/>`, "single") +
		p(`<w:keepNext/><w:keepLines/><w:widowControl w:val="0"/>`, "keep") +
		p(`<w:bidi/>`, "rtl") +
		p(`<w:pBdr><w:top w:val="single" w:sz="8" w:space="2" w:color="FF0000"/><w:left w:val="double" w:sz="4" w:space="4"/></w:pBdr><w:shd w:val="clear" w:color="auto" w:fill="EEEEEE"/>`, "border") +
		p(`<w:pStyle w:val="Indented"/><w:ind w:left="360"/>`, "styled")
	b := build(t, body, map[string]string{"word/styles.xml": styles, "word/settings.xml": settings})
	para := func(text string) *css.Style {
		for _, n := range role(b.root, "P") {
			if textOf(n) == text {
				return n.Style
			}
		}
		t.Fatalf("no paragraph %q", text)
		return nil
	}
	for _, tc := range []struct {
		text  string
		check func(*css.Style) bool
	}{
		{"center", func(s *css.Style) bool {
			return s.TextAlign == css.AlignCenter && s.TabSize == css.Pts(18) && s.WhiteSpace == css.PreWrap
		}},
		{"justify", func(s *css.Style) bool {
			return s.TextAlign == css.AlignJustify && s.Margin[css.Left] == css.Pts(36) && s.Margin[css.Right] == css.Pts(18) && s.TextIndent == css.Pts(18)
		}},
		{"tabs", func(s *css.Style) bool {
			// Stops measured from the 72-point indent: the left stop before
			// it is dropped, the hanging indent adds one at 0.
			want := []css.TabStop{{Pos: 0}, {Pos: 78, Align: css.TabBar}, {Pos: 178, Align: css.TabRight, Leader: css.TabLeaderDots}}
			if len(s.TabStops) != len(want) {
				return false
			}
			for i := range want {
				if s.TabStops[i] != want[i] {
					return false
				}
			}
			return s.TextIndent == css.Pts(-36)
		}},
		{"exact", func(s *css.Style) bool { return s.LineHeight == css.Pts(18) && s.LineRule == css.LineRuleExact }},
		{"atleast", func(s *css.Style) bool {
			return s.MinLineHeight == 24 && s.LineHeight.Kind == css.Normal && s.LineRule == css.LineRuleCSS
		}},
		{"proportional", func(s *css.Style) bool {
			return s.LineRule == css.LineRuleMultiple && s.LineHeight == css.Dimension{Kind: css.Number, Value: 1.5}
		}},
		{"single", func(s *css.Style) bool { return s.LineRule == css.LineRuleCSS && s.LineHeight.Kind == css.Normal }},
		{"keep", func(s *css.Style) bool {
			return s.BreakAfter == css.BreakAvoidPage && s.BreakInside == css.InsideAvoidPage && s.Orphans == 1 && s.Widows == 1
		}},
		{"rtl", func(s *css.Style) bool { return s.Direction == css.RTL }},
		{"border", func(s *css.Style) bool {
			return s.Border[css.Top] == css.Border{Width: 1, Style: css.Solid, Color: css.Color{R: 1, A: 1}} && s.Padding[css.Top] == css.Pts(2) &&
				s.Border[css.Left].Style == css.Double && s.BackgroundColor.R > 0.9 && s.BoxDecorationBreak == css.DecorationCloneAll
		}},
		{"styled", func(s *css.Style) bool { return s.Margin[css.Left] == css.Pts(18) && s.Margin[css.Top] == css.Pts(12) }},
	} {
		if st := para(tc.text); !tc.check(st) {
			t.Errorf("paragraph %q: style %+v", tc.text, *st)
		}
	}
}

func TestParagraphSpacing(t *testing.T) {
	t.Parallel()
	styles := stylesPart(`<w:style w:type="paragraph" w:styleId="List"><w:pPr><w:spacing w:before="120" w:after="240"/><w:contextualSpacing/></w:pPr></w:style>`)
	p := func(style, text string) string {
		return `<w:p><w:pPr><w:pStyle w:val="` + style + `"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	b := build(t, p("List", "a")+p("List", "b")+p("Normal", "c"), map[string]string{"word/styles.xml": styles})
	ps := role(b.root, "P")
	// The styles part states no pPrDefault: Normal spaces 8 points after.
	want := [][2]float64{{6, 0}, {0, 12}, {0, 8}}
	for i, n := range ps {
		if n.Style.Margin[css.Top].Value != want[i][0] || n.Style.Margin[css.Bottom].Value != want[i][1] {
			t.Errorf("paragraph %d margins %v / %v, want %v", i, n.Style.Margin[css.Top], n.Style.Margin[css.Bottom], want[i])
		}
	}
}

// TestParagraphSpacing_Automatic checks the automatic spacing of
// 17.3.1.33 as Word gives it: 14 points, none before the first paragraph
// of the document or of a cell, none between items of one list.
func TestParagraphSpacing_Automatic(t *testing.T) {
	t.Parallel()
	numbering := `<w:numbering ` + nsDecl + `>` +
		`<w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="bullet"/><w:lvlText w:val="-"/></w:lvl></w:abstractNum>` +
		`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num><w:num w:numId="2"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
	auto := `<w:spacing w:before="100" w:beforeAutospacing="1" w:after="100" w:afterAutospacing="1"/>`
	p := func(num, text string) string {
		pPr := auto
		if num != "" {
			pPr = `<w:numPr><w:ilvl w:val="0"/><w:numId w:val="` + num + `"/></w:numPr>` + auto
		}
		return `<w:p><w:pPr>` + pPr + `</w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	body := p("", "first") + p("1", "item one") + p("1", "item two") + p("2", "other list") + p("", "plain") +
		`<w:tbl><w:tr><w:tc>` + p("", "cell") + `</w:tc></w:tr></w:tbl>`
	b := build(t, body, map[string]string{"word/numbering.xml": numbering})
	for _, tc := range []struct {
		text          string
		before, after float64
	}{
		{"first", 0, 14},
		{"item one", 14, 0},
		{"item two", 0, 14},
		{"other list", 14, 14},
		{"plain", 14, 14},
		{"cell", 0, 14},
	} {
		ps := find(b.root, func(n *layout.Node) bool {
			return (n.Role == "P" || n.Role == "LI") && strings.HasSuffix(textOf(n), tc.text)
		})
		if len(ps) != 1 {
			t.Fatalf("%q: %d paragraphs", tc.text, len(ps))
		}
		if m := ps[0].Style.Margin; m[css.Top] != css.Pts(tc.before) || m[css.Bottom] != css.Pts(tc.after) {
			t.Errorf("%q: margins %v / %v, want %v / %v", tc.text, m[css.Top], m[css.Bottom], tc.before, tc.after)
		}
	}
}

// TestParagraphBorders_GroupByValue checks that adjacent paragraphs whose
// borders draw alike in CSS but name different ST_Border values (single
// and thick, dashed and dotDash) keep their own boxes, as 17.3.1.24 groups
// identical settings alone, and that identical ones share a box.
func TestParagraphBorders_GroupByValue(t *testing.T) {
	t.Parallel()
	p := func(val, text string) string {
		b := `w:val="` + val + `" w:sz="12" w:space="1"`
		return `<w:p><w:pPr><w:pBdr><w:top ` + b + `/><w:bottom ` + b + `/></w:pBdr></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	b := build(t, p("single", "a")+p("thick", "b")+p("dashed", "c")+p("dotDash", "d")+p("dotDash", "e"), nil)
	ps := role(b.root, "P")
	if len(ps) != 5 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	for i, want := range []struct{ top, bottom bool }{{true, true}, {true, true}, {true, true}, {true, false}, {false, true}} {
		st := ps[i].Style
		if got := st.Border[css.Top].Width > 0; got != want.top {
			t.Errorf("paragraph %d top border %v, want %v", i, got, want.top)
		}
		if got := st.Border[css.Bottom].Width > 0; got != want.bottom {
			t.Errorf("paragraph %d bottom border %v, want %v", i, got, want.bottom)
		}
	}
}

// TestBorders_BoxGap reaches a bordered or shaded paragraph's box
// boxGapLeft and boxGapRight past its indents, its side borders their
// space outside that, its top border its space alone above its text; a
// plain paragraph keeps its indents.
func TestBorders_BoxGap(t *testing.T) {
	t.Parallel()
	bdr := `w:val="single" w:sz="4" w:space="0" w:color="auto"`
	ind := `<w:ind w:left="1440" w:right="1440"/>`
	for _, tc := range []struct {
		name, ppr   string
		left, right float64
	}{
		{"borders", `<w:pBdr><w:top ` + bdr + `/><w:left ` + bdr + `/><w:right ` + bdr + `/></w:pBdr>`, 72 - boxGapLeft - 0.5, 72 - boxGapRight - 0.5},
		{"shading", `<w:shd w:val="clear" w:color="auto" w:fill="FFF2CC"/>`, 72 - boxGapLeft, 72 - boxGapRight},
		{"plain", ``, 72, 72},
	} {
		ps := role(build(t, `<w:p><w:pPr>`+tc.ppr+ind+`</w:pPr><w:r><w:t>x</w:t></w:r></w:p>`, nil).root, "P")
		if len(ps) != 1 {
			t.Fatalf("%s: %d paragraphs", tc.name, len(ps))
		}
		st := ps[0].Style
		if math.Abs(st.Margin[css.Left].Value-tc.left) > 1e-9 || math.Abs(st.Margin[css.Right].Value-tc.right) > 1e-9 ||
			math.Abs(st.Margin[css.Left].Value+st.Padding[css.Left].Value+st.Border[css.Left].Width-72) > 1e-9 {
			t.Errorf("%s: margins %v %v, paddings %v %v", tc.name, st.Margin[css.Left], st.Margin[css.Right], st.Padding[css.Left], st.Padding[css.Right])
		}
		if st.Padding[css.Top].Value != 0 {
			t.Errorf("%s: top padding %v, want 0", tc.name, st.Padding[css.Top])
		}
	}
}

// TestBorders_InsetOutsetSingleLine prints inset and outset borders of a
// paragraph and of a table of touching cells as solid lines (see
// singleLine3D), and between spaced cells as solid lines of two shades
// (see spacedShade).
func TestBorders_InsetOutsetSingleLine(t *testing.T) {
	t.Parallel()
	for _, val := range []string{"inset", "outset"} {
		bdr := `w:val="` + val + `" w:sz="12" w:space="1" w:color="2F5496"`
		ps := role(build(t, `<w:p><w:pPr><w:pBdr><w:top `+bdr+`/><w:left `+bdr+`/></w:pBdr></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`, nil).root, "P")
		if len(ps) != 1 || ps[0].Style.Border[css.Top].Style != css.Solid || ps[0].Style.Border[css.Left].Style != css.Solid {
			t.Errorf("%s paragraph borders %+v, want solid", val, ps)
		}
		for _, spacing := range []string{``, `<w:tblCellSpacing w:w="72" w:type="dxa"/>`} {
			var sides strings.Builder
			for _, side := range []string{"top", "left", "bottom", "right", "insideH", "insideV"} {
				sides.WriteString(`<w:` + side + ` ` + bdr + `/>`)
			}
			body := `<w:tbl><w:tblPr>` + spacing + `<w:tblBorders>` + sides.String() + `</w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid>` +
				`<w:tr><w:tc><w:p/></w:tc></w:tr></w:tbl>`
			td := role(build(t, body, styled(nil)).root, "TD")
			if len(td) != 1 {
				t.Fatalf("%d cells", len(td))
			}
			want := css.Solid
			if got := td[0].Style.Border[css.Top].Style; got != want {
				t.Errorf("%s cell border, spacing %q: style %v, want %v", val, spacing, got, want)
			}
		}
	}
}

// TestParagraphBorders_CompoundWidths checks the room borders of several
// lines take, as Word draws them (see css.BorderLines.Bands).
func TestParagraphBorders_CompoundWidths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		val   string
		sz    int
		width float64
	}{
		{"single", 12, 1.5},
		{"double", 4, 1.5},
		{"double", 12, 4.5},
		{"triple", 24, 15},
		{"thickThinSmallGap", 24, 4.5},
		{"thinThickThinSmallGap", 12, 4.5},
		{"thinThickMediumGap", 12, 3},
		{"thinThickMediumGap", 2, 0.75},
		{"thinThickLargeGap", 24, 5.25},
		{"thinThickThinMediumGap", 18, 6.25},
		{"thinThickThinLargeGap", 18, 7.5},
		{"threeDEmboss", 6, 2.25},
		{"threeDEngrave", 36, 7.5},
		{"wave", 6, 3},
		{"wave", 24, 3},
		{"doubleWave", 6, 5.25},
		{"doubleWave", 24, 5.25},
	} {
		body := `<w:p><w:pPr><w:pBdr><w:top w:val="` + tc.val + `" w:sz="` + strconv.Itoa(tc.sz) + `" w:space="1"/></w:pBdr></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`
		ps := role(build(t, body, nil).root, "P")
		if len(ps) != 1 {
			t.Fatalf("%d paragraphs", len(ps))
		}
		if got := ps[0].Style.Border[css.Top].Width; math.Abs(got-tc.width) > 1e-9 {
			t.Errorf("%s at %d: width %v, want %v", tc.val, tc.sz, got, tc.width)
		}
	}
}

func TestEmptyParagraphKeepsALine(t *testing.T) {
	t.Parallel()
	b := build(t, `<w:p/><w:p><w:pPr><w:rPr><w:sz w:val="48"/></w:rPr></w:pPr></w:p>`, nil)
	ps := role(b.root, "P")
	if len(ps) != 2 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	tests := []struct {
		name string
		size float64
	}{
		// Without a styles part the default is Calibri 12, as Word prints
		// such a document.
		{"default mark", 12},
		{"24-point mark", 24},
	}
	for i, tt := range tests {
		p := ps[i]
		// The paragraph holds one line break in its mark's font, the
		// line its strut sizes.
		if len(p.Children) != 1 || p.Children[0].Kind != layout.LineBreak || p.Style.FontSize != tt.size || p.Children[0].Style.FontSize != tt.size {
			t.Errorf("%s: %d children, font size %v", tt.name, len(p.Children), p.Style.FontSize)
		}
	}
}

func TestParagraphSpacing_AtBreaks(t *testing.T) {
	t.Parallel()
	styles := stylesPart(`<w:style w:type="paragraph" w:styleId="Head"><w:pPr><w:spacing w:before="480" w:after="0"/></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Body"><w:pPr><w:spacing w:after="200"/></w:pPr></w:style>`)
	p := func(style, text string) string {
		return `<w:p><w:pPr><w:pStyle w:val="` + style + `"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	body := p("Body", "a") + `<w:p><w:r><w:br w:type="page"/></w:r></w:p>` + p("Head", "after break") +
		p("Body", "b") + `<w:p><w:pPr><w:sectPr/></w:pPr></w:p>` + p("Head", "new section") + `<w:sectPr/>`
	b := build(t, body, map[string]string{"word/styles.xml": styles})
	ps := role(b.root, "P")
	var got []string
	for _, n := range ps {
		got = append(got, textOf(n))
	}
	// The paragraph that holds a page break alone keeps its empty line
	// before the break, as LibreOffice prints it.
	if len(ps) != 5 || got[1] != "" || ps[1].Style.BreakBefore != css.BreakAuto {
		t.Fatalf("paragraphs %q: the page break paragraph leaves no empty line", got)
	}
	// The hard break drops the space before; the section's first page
	// keeps what the previous paragraph's space after did not give.
	if ps[2].Style.BreakBefore != css.Page || ps[2].Style.Margin[css.Top] != css.Pts(0) {
		t.Errorf("after break: break %v margin %v", ps[2].Style.BreakBefore, ps[2].Style.Margin[css.Top])
	}
	if m := ps[4].Style.Margin[css.Top]; m != css.Pts(14) {
		t.Errorf("new section margin %v, want 14", m)
	}
}

func TestRunKerning(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, defaults, rpr string
		want                css.FontKerning
	}{
		{"no kern", ``, `<w:sz w:val="24"/>`, css.KerningNone},
		{"below the threshold", ``, `<w:kern w:val="28"/><w:sz w:val="24"/>`, css.KerningNone},
		{"at the threshold", ``, `<w:kern w:val="28"/><w:sz w:val="28"/>`, css.KerningNormal},
		{"kern zero", ``, `<w:kern w:val="0"/><w:sz w:val="48"/>`, css.KerningNone},
		{"document default", `<w:kern w:val="2"/>`, `<w:sz w:val="22"/>`, css.KerningNormal},
		{"turned off", `<w:kern w:val="2"/>`, `<w:kern w:val="0"/>`, css.KerningNone},
	} {
		styles := `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault><w:rPr>` + tc.defaults + `</w:rPr></w:rPrDefault></w:docDefaults></w:styles>`
		b := build(t, `<w:p><w:r><w:rPr>`+tc.rpr+`</w:rPr><w:t>kerned</w:t></w:r></w:p>`, map[string]string{"word/styles.xml": styles})
		if got := runWith(t, b.root, "kerned").Style.FontKerning; got != tc.want {
			t.Errorf("%s: kerning %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestRunCombine checks that a run of eastAsianLayout vert (17.3.2.10)
// combines its text upright in a vertical section, its style's own or its
// paragraph style's, that in a horizontal line it is turned a quarter
// turn counter-clockwise in a box of its own ([document.turnedRun]), and
// that vert off does neither (combine alone: see
// TestTwoLines_BuildsRubyOfHalves).
//
// # Corpus evidence
//
//   - litho/docx: intl-vertical-text prints in Word, in its tbRl
//     section, the run "12" of eastAsianLayout vert as one upright
//     character between 和 and 年.
func TestRunCombine(t *testing.T) {
	t.Parallel()
	styles := `<w:styles ` + nsDecl + `><w:style w:type="character" w:styleId="TCY"><w:rPr><w:eastAsianLayout w:id="1" w:vert="1"/></w:rPr></w:style></w:styles>`
	for _, tc := range []struct {
		name, rpr string
		vert      bool
	}{
		{"none", ``, false},
		{"vert", `<w:eastAsianLayout w:id="10" w:vert="1"/>`, true},
		{"vert on", `<w:eastAsianLayout w:vert="on"/>`, true},
		{"vert off", `<w:eastAsianLayout w:vert="0"/>`, false},
		{"style", `<w:rStyle w:val="TCY"/>`, true},
		{"style turned off", `<w:rStyle w:val="TCY"/><w:eastAsianLayout w:vert="false"/>`, false},
	} {
		run := `<w:p><w:r><w:rPr>` + tc.rpr + `</w:rPr><w:t>12</w:t></w:r></w:p>`
		b := build(t, run+`<w:sectPr><w:textDirection w:val="tbRl"/></w:sectPr>`, map[string]string{"word/styles.xml": styles})
		want := css.CombineNone
		if tc.vert {
			want = css.CombineAll
		}
		if got := runWith(t, b.root, "12").Style.TextCombineUpright; got != want {
			t.Errorf("%s: text-combine-upright %v, want %v", tc.name, got, want)
		}
		b = build(t, run, map[string]string{"word/styles.xml": styles})
		st := runWith(t, b.root, "12").Style
		if turned := st.Display == css.InlineBlock && st.WritingMode == css.SidewaysLR; turned != tc.vert || st.TextCombineUpright != css.CombineNone {
			t.Errorf("%s: horizontal line: display %v writing mode %v combine %v, want turned %v", tc.name, st.Display, st.WritingMode, st.TextCombineUpright, tc.vert)
		}
	}
}

// TestRunKerningWithoutDefaults kerns the runs of a document that states no
// default run properties, as Word and LibreOffice do, and leaves a stated
// default and a run's own w:kern in charge.
func TestRunKerningWithoutDefaults(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, styles, rpr string
		want              css.FontKerning
	}{
		{"no styles part", ``, `<w:sz w:val="12"/>`, css.KerningNormal},
		{"no docDefaults", `<w:styles ` + nsDecl + `/>`, `<w:sz w:val="48"/>`, css.KerningNormal},
		{"empty docDefaults", `<w:styles ` + nsDecl + `><w:docDefaults/></w:styles>`, `<w:sz w:val="48"/>`, css.KerningNormal},
		{"paragraph defaults alone", `<w:styles ` + nsDecl + `><w:docDefaults><w:pPrDefault/></w:docDefaults></w:styles>`, `<w:sz w:val="48"/>`, css.KerningNormal},
		{"empty rPrDefault", `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault/></w:docDefaults></w:styles>`, `<w:sz w:val="48"/>`, css.KerningNone},
		{"run turns it off", ``, `<w:kern w:val="0"/><w:sz w:val="48"/>`, css.KerningNone},
		{"run raises the threshold", ``, `<w:kern w:val="28"/><w:sz w:val="24"/>`, css.KerningNone},
	} {
		var extra map[string]string
		if tc.styles != "" {
			extra = map[string]string{"word/styles.xml": tc.styles}
		}
		b := build(t, `<w:p><w:r><w:rPr>`+tc.rpr+`</w:rPr><w:t>kerned</w:t></w:r></w:p>`, extra)
		if got := runWith(t, b.root, "kerned").Style.FontKerning; got != tc.want {
			t.Errorf("%s: kerning %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestJustifyShrink shrinks the spaces of justified lines in Word 2013's
// compatibility mode and later, as Word lays them out, and not before.
func TestJustifyShrink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		compat string
		want   float64
	}{
		{"word 2013", "15", 0.22},
		{"word 2010", "14", 0},
		{"none", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			extra := map[string]string{}
			if tt.compat != "" {
				extra["word/settings.xml"] = `<w:settings ` + nsDecl + `><w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="` + tt.compat + `"/></w:compat></w:settings>`
			}
			b := build(t, `<w:p><w:pPr><w:jc w:val="both"/></w:pPr><w:r><w:t>a b</w:t></w:r></w:p>`, extra)
			ps := role(b.root, "P")
			if len(ps) != 1 || ps[0].Style.JustifyShrink != tt.want {
				t.Fatalf("paragraphs %d, shrink %v, want %v", len(ps), ps[0].Style.JustifyShrink, tt.want)
			}
		})
	}
}

// TestWordRules lays every paragraph of a document out by Word's rules
// of its compatibility mode, Word 2007's when it names none.
func TestWordRules(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		compat string
		want   int
	}{
		{"word 2013", "15", 15},
		{"word 2010", "14", 14},
		{"none", "", 12},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			extra := map[string]string{}
			if tt.compat != "" {
				extra["word/settings.xml"] = `<w:settings ` + nsDecl + `><w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="` + tt.compat + `"/></w:compat></w:settings>`
			}
			b := build(t, `<w:p><w:r><w:t>a b</w:t></w:r></w:p>`, extra)
			ps := role(b.root, "P")
			if len(ps) != 1 || ps[0].Style.WordRules != tt.want {
				t.Fatalf("paragraphs %d, rules %v, want %v", len(ps), ps[0].Style.WordRules, tt.want)
			}
		})
	}
}

// TestDefaultParagraphStyle takes the last of the paragraph styles marked
// default (17.7.4.17), as LibreOffice does.
func TestDefaultParagraphStyle(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		defs string
		size float64
	}{
		{"one", ``, 10},
		{"last wins", `<w:style w:type="paragraph" w:default="1" w:styleId="Title"><w:rPr><w:sz w:val="56"/></w:rPr></w:style>`, 28},
		{"not default", `<w:style w:type="paragraph" w:default="0" w:styleId="Title"><w:rPr><w:sz w:val="56"/></w:rPr></w:style>`, 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := build(t, `<w:p><w:r><w:t>a</w:t></w:r></w:p>`, map[string]string{"word/styles.xml": stylesPart(tt.defs)})
			r := runWith(t, b.root, "a")
			if r.Style.FontSize != tt.size {
				t.Errorf("font size %v, want %v", r.Style.FontSize, tt.size)
			}
		})
	}
}

func TestDefaults_WithoutStylesPart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		extra  map[string]string
		size   float64
		family string
	}{
		{"no styles part", nil, 12, "Calibri"},
		{"styles without docDefaults", map[string]string{"word/styles.xml": `<w:styles ` + nsDecl + `/>`}, 12, "Calibri"},
		{"docDefaults without rPrDefault", map[string]string{"word/styles.xml": `<w:styles ` + nsDecl + `><w:docDefaults><w:pPrDefault/></w:docDefaults></w:styles>`}, 12, "Calibri"},
		{"rPrDefault without a size", map[string]string{"word/styles.xml": `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Test Sans" w:hAnsi="Test Sans"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`}, defaultFontSize, "Test Sans"},
		{"styles with defaults", map[string]string{"word/styles.xml": stylesPart(``)}, defaultFontSize, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ps := role(build(t, `<w:p><w:r><w:t>x</w:t></w:r></w:p>`, tc.extra).root, "P")
			if len(ps) != 1 {
				t.Fatalf("%d paragraphs", len(ps))
			}
			st := ps[0].Style
			if st.FontSize != tc.size || tc.family != "" && (len(st.FontFamilies) == 0 || st.FontFamilies[0] != tc.family) {
				t.Errorf("font %v %v, want %v %s", st.FontFamilies, st.FontSize, tc.size, tc.family)
			}
		})
	}
}

func TestThemeFont_ScriptOfThemeFontLang(t *testing.T) {
	t.Parallel()
	d := &document{theme: &ooxml.Theme{
		Minor: ooxml.FontScheme{Latin: "Calibri", Scripts: map[string]string{"Arab": "Arial", "Hebr": "David", "Hant": "PMingLiU", "Jpan": "MS Mincho"}},
		Major: ooxml.FontScheme{Latin: "Cambria", ComplexScript: "Times New Roman"},
	}, settings: settings{langBidi: "ar-SA", langEastAsia: "zh-TW"}}
	for name, want := range map[string]string{
		"minorBidi": "Arial", "minorEastAsia": "PMingLiU", "minorHAnsi": "Calibri", "majorBidi": "Times New Roman", "majorEastAsia": "",
	} {
		if got := d.themeFont(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	d.settings.langBidi = "he-IL"
	if got := d.themeFont("minorBidi"); got != "David" {
		t.Errorf("minorBidi under he-IL: %q, want David", got)
	}
}

func TestStyles_BuiltinHeadingOutlineLevel(t *testing.T) {
	t.Parallel()
	defs := `<w:style w:type="paragraph" w:styleId="H2"><w:name w:val="heading 2"/></w:style>` +
		`<w:style w:type="paragraph" w:styleId="H3"><w:name w:val="Heading 3"/><w:pPr><w:outlineLvl w:val="5"/></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Mine"><w:name w:val="heading two"/></w:style>`
	body := `<w:p><w:pPr><w:pStyle w:val="H2"/></w:pPr><w:r><w:t>a</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="H3"/></w:pPr><w:r><w:t>b</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Mine"/></w:pPr><w:r><w:t>c</w:t></w:r></w:p>`
	b := build(t, body, map[string]string{"word/styles.xml": stylesPart(defs)})
	var got []int
	for _, h := range b.d.headings {
		got = append(got, h.level)
	}
	if len(got) != 2 || got[0] != 2 || got[1] != 6 {
		t.Errorf("heading levels %v, want [2 6]", got)
	}
}

// TestRunLigatures checks that no run asks for the font's common
// ligatures, whatever w14:ligatures says, as Word prints none (see
// [runLigatures]).
func TestRunLigatures(t *testing.T) {
	t.Parallel()
	for _, rpr := range []string{``, `<w14:ligatures w14:val="none"/>`, `<w14:ligatures w14:val="standard"/>`, `<w14:ligatures w14:val="all"/>`} {
		b := build(t, `<w:p><w:r><w:rPr>`+rpr+`</w:rPr><w:t>office</w:t></w:r></w:p>`, nil)
		if got := runWith(t, b.root, "office").Style.FontVariantLigatures; got&css.LigaturesCommonOff == 0 {
			t.Errorf("%q: ligatures %v, want the common ones off", rpr, got)
		}
	}
}

// TestRunEmojiPresentation checks that the emoji of a run of a stated
// colour or of a shading ask for the text presentation, as Word draws
// them in one glyph of the run's colour, while those of a run of
// automatic colour, of a highlight or of no colour keep the emoji
// presentation (see [monochromeEmoji]).
func TestRunEmojiPresentation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rpr  string
		want css.VariantEmoji
	}{
		{``, css.EmojiNormal},
		{`<w:color w:val="auto"/>`, css.EmojiNormal},
		{`<w:highlight w:val="yellow"/>`, css.EmojiNormal},
		{`<w:color w:val="C00000"/>`, css.EmojiText},
		{`<w:color w:val="000000"/>`, css.EmojiText},
		{`<w:shd w:val="clear" w:color="auto" w:fill="3060C0"/>`, css.EmojiText},
		{`<w:shd w:val="clear" w:color="auto" w:fill="auto"/>`, css.EmojiNormal},
		{`<w:b/><w:color w:val="C00000"/>`, css.EmojiText},
	} {
		b := build(t, `<w:p><w:r><w:rPr>`+tc.rpr+`</w:rPr><w:t>smile</w:t></w:r></w:p>`, nil)
		if got := runWith(t, b.root, "smile").Style.FontVariantEmoji; got != tc.want {
			t.Errorf("%q: font-variant-emoji %v, want %v", tc.rpr, got, tc.want)
		}
	}
}

// TestRunEmojiPresentation_FromStyles checks that a colour a character or
// paragraph style states makes a run's emoji ask for the text
// presentation, as a direct colour does, and that a paragraph's shading
// does not (see [monochromeEmoji]).
func TestRunEmojiPresentation_FromStyles(t *testing.T) {
	t.Parallel()
	styles := stylesPart(`<w:style w:type="character" w:styleId="RedChar"><w:rPr><w:color w:val="C00000"/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="RedPara"><w:rPr><w:color w:val="C00000"/></w:rPr></w:style>`)
	body := `<w:p><w:r><w:rPr><w:rStyle w:val="RedChar"/></w:rPr><w:t>char</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="RedPara"/></w:pPr><w:r><w:t>para</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:shd w:val="clear" w:color="auto" w:fill="3060C0"/></w:pPr><w:r><w:t>shaded</w:t></w:r></w:p>`
	b := build(t, body, map[string]string{"word/styles.xml": styles})
	for text, want := range map[string]css.VariantEmoji{"char": css.EmojiText, "para": css.EmojiText, "shaded": css.EmojiNormal} {
		if got := runWith(t, b.root, text).Style.FontVariantEmoji; got != want {
			t.Errorf("%s: font-variant-emoji %v, want %v", text, got, want)
		}
	}
}

// TestDefaults_ParagraphSpacing checks the paragraph spacing of a document
// that states no pPrDefault, as Word prints it, and that a stated one,
// even empty, keeps the spacing of 17.3.1.33.
func TestDefaults_ParagraphSpacing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		styles string
		after  float64
		mult   float64
	}{
		{"no styles part", ``, 8, 1.15},
		{"no docDefaults", `<w:styles ` + nsDecl + `/>`, 8, 1.15},
		{"rPrDefault alone", `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault/></w:docDefaults></w:styles>`, 8, 1.15},
		{"empty pPrDefault", `<w:styles ` + nsDecl + `><w:docDefaults><w:pPrDefault/></w:docDefaults></w:styles>`, 0, 0},
	} {
		extra := map[string]string{}
		if tc.styles != "" {
			extra["word/styles.xml"] = tc.styles
		}
		ps := role(build(t, `<w:p><w:r><w:t>x</w:t></w:r></w:p><w:p><w:r><w:t>y</w:t></w:r></w:p>`, extra).root, "P")
		if len(ps) != 2 {
			t.Fatalf("%s: %d paragraphs", tc.name, len(ps))
		}
		st := ps[0].Style
		mult := 0.0
		if st.LineRule == css.LineRuleMultiple {
			mult = st.LineHeight.Value
		}
		if st.Margin[css.Bottom] != css.Pts(tc.after) || math.Abs(mult-tc.mult) > 1e-9 {
			t.Errorf("%s: after %v, line %v (%v), want %v and %v", tc.name, st.Margin[css.Bottom], st.LineHeight, st.LineRule, tc.after, tc.mult)
		}
	}
}

// TestBorders_SpacedAutoShades prints the inset and outset borders of a
// table of spaced cells in a light and a dark shade, Word's own two in
// auto colour, the colour and its half in a colour of its own: the
// table's outset light on its top and left, its cells' the other way
// round, an inset the opposite of an outset (see spacedShade).
func TestBorders_SpacedAutoShades(t *testing.T) {
	t.Parallel()
	light, dark := spacedLight, spacedDark
	blue, navy := css.Color{R: 0x2F / 255.0, G: 0x54 / 255.0, B: 0x96 / 255.0, A: 1}, css.Color{R: 0x17 / 255.0, G: 0x2A / 255.0, B: 0x4B / 255.0, A: 1}
	for _, tc := range []struct {
		val, color                 string
		tableTop, cellTop, cellBot css.Color
	}{
		{"outset", "auto", light, dark, light},
		{"inset", "auto", dark, light, dark},
		{"outset", "2F5496", blue, navy, blue},
		{"inset", "2F5496", navy, blue, navy},
	} {
		bdr := `w:val="` + tc.val + `" w:sz="6" w:space="0" w:color="` + tc.color + `"`
		var sides strings.Builder
		for _, side := range []string{"top", "left", "bottom", "right", "insideH", "insideV"} {
			sides.WriteString(`<w:` + side + ` ` + bdr + `/>`)
		}
		body := `<w:tbl><w:tblPr><w:tblCellSpacing w:w="20" w:type="dxa"/><w:tblBorders>` + sides.String() + `</w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid>` +
			`<w:tr><w:tc><w:p/></w:tc></w:tr></w:tbl>`
		b := build(t, body, styled(nil))
		tables := find(b.root, func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.Table })
		td := role(b.root, "TD")
		if len(tables) != 1 || len(td) != 1 {
			t.Fatalf("%s: %d tables, %d cells", tc.val, len(tables), len(td))
		}
		if got := tables[0].Style.Border[css.Top]; got.Style != css.Solid || got.Color != tc.tableTop {
			t.Errorf("%s: table top %+v, want solid %+v", tc.val, got, tc.tableTop)
		}
		cs := td[0].Style
		if cs.Border[css.Top].Color != tc.cellTop || cs.Border[css.Left].Color != tc.cellTop || cs.Border[css.Bottom].Color != tc.cellBot || cs.Border[css.Right].Color != tc.cellBot {
			t.Errorf("%s: cell borders %+v, want %+v on top and left, %+v at the bottom and right", tc.val, cs.Border, tc.cellTop, tc.cellBot)
		}
	}
}

// TestParagraphBorders_WaveGroupsBySize keeps paragraphs of doubleWave
// borders of different sz apart, though their zigzags take the same room:
// each keeps its own box (see parseBorder).
func TestParagraphBorders_WaveGroupsBySize(t *testing.T) {
	t.Parallel()
	p := func(sz string) string {
		b := `w:val="doubleWave" w:sz="` + sz + `" w:space="1"`
		return `<w:p><w:pPr><w:pBdr><w:top ` + b + `/><w:bottom ` + b + `/></w:pBdr></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`
	}
	ps := role(build(t, p("6")+p("6")+p("24"), nil).root, "P")
	if len(ps) != 3 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	for i, want := range []struct{ top, bottom bool }{{true, false}, {false, true}, {true, true}} {
		st := ps[i].Style
		if got := st.Border[css.Top].Width > 0; got != want.top {
			t.Errorf("paragraph %d top border %v, want %v", i, got, want.top)
		}
		if got := st.Border[css.Bottom].Width > 0; got != want.bottom {
			t.Errorf("paragraph %d bottom border %v, want %v", i, got, want.bottom)
		}
	}
}

// TestRunEmphasisMarks maps w:em onto the emphasis mark of each value
// ([emphasisMark]), in the run's colour, and none or an unknown value
// onto none.
func TestRunEmphasisMarks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		val, mark string
		pos       css.EmphasisPosition
	}{
		{"dot", "．", css.EmphasisOver},
		{"comma", "、", css.EmphasisOver},
		{"circle", "˚", css.EmphasisOver},
		{"underDot", "．", css.EmphasisUnder},
		{"none", "", css.EmphasisOver},
		{"sesame", "", css.EmphasisOver},
	} {
		b := build(t, `<w:p><w:r><w:rPr><w:color w:val="FF0000"/><w:em w:val="`+tc.val+`"/></w:rPr><w:t>強調</w:t></w:r></w:p>`, nil)
		st := runWith(t, b.root, "強調").Style
		if st.TextEmphasisMark != tc.mark || st.TextEmphasisPosition != tc.pos {
			t.Errorf("%s: mark %q %v, want %q %v", tc.val, st.TextEmphasisMark, st.TextEmphasisPosition, tc.mark, tc.pos)
		}
		if st.TextEmphasisColor != st.Color {
			t.Errorf("%s: mark colour %v, want the run's %v", tc.val, st.TextEmphasisColor, st.Color)
		}
	}
}
