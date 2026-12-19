package docx

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestFormatNumber(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		n      int
		format string
		want   string
	}{
		{3, "decimal", "3"},
		{7, "decimalZero", "07"},
		{14, "decimalZero", "14"},
		{1994, "upperRoman", "MCMXCIV"},
		{4, "lowerRoman", "iv"},
		{28, "upperLetter", "BB"},
		{3, "lowerLetter", "c"},
		{22, "ordinal", "22nd"},
		{13, "ordinal", "13th"},
		{42, "cardinalText", "Forty-two"},
		{21, "ordinalText", "Twenty-first"},
		{12, "ordinalText", "Twelfth"},
		{3, "decimalEnclosedCircle", "③"},
		{15, "chineseCounting", "十五"},
		{12, "decimalFullWidth", "１２"},
		{2, "russianUpper", "Б"},
		{5, "none", ""},
		{5, "someUnknownFormat", "5"},
	} {
		if got := formatNumber(tc.n, tc.format); got != tc.want {
			t.Errorf("formatNumber(%d, %s) = %q, want %q", tc.n, tc.format, got, tc.want)
		}
	}
}

// listNumbering is a numbering part: abstract 0 with three levels (a
// legal third level), abstract 1 a Symbol bullet, abstract 2 linked by
// style; num 1 and 2 share abstract 0, num 2 restarting it at 5.
const listNumbering = `<w:numbering ` + nsDecl + `>` +
	`<w:abstractNum w:abstractNumId="0">` +
	`<w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1."/><w:pPr><w:ind w:left="720" w:hanging="360"/></w:pPr></w:lvl>` +
	`<w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="lowerLetter"/><w:lvlText w:val="%1.%2)"/><w:lvlJc w:val="right"/><w:pPr><w:ind w:left="1440" w:hanging="360"/></w:pPr></w:lvl>` +
	`<w:lvl w:ilvl="2"><w:start w:val="1"/><w:numFmt w:val="upperRoman"/><w:isLgl/><w:lvlText w:val="%1.%2.%3"/><w:suff w:val="space"/><w:pPr><w:ind w:left="2160" w:hanging="360"/></w:pPr></w:lvl>` +
	`</w:abstractNum>` +
	`<w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="0"><w:numFmt w:val="bullet"/><w:lvlText w:val="` + "" + `"/><w:pPr><w:ind w:left="720" w:hanging="360"/></w:pPr><w:rPr><w:rFonts w:ascii="Symbol" w:hAnsi="Symbol"/></w:rPr></w:lvl></w:abstractNum>` +
	`<w:abstractNum w:abstractNumId="2"><w:numStyleLink w:val="ListStyle"/></w:abstractNum>` +
	`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>` +
	`<w:num w:numId="2"><w:abstractNumId w:val="0"/><w:lvlOverride w:ilvl="0"><w:startOverride w:val="5"/></w:lvlOverride></w:num>` +
	`<w:num w:numId="3"><w:abstractNumId w:val="1"/></w:num>` +
	`<w:num w:numId="4"><w:abstractNumId w:val="2"/></w:num>` +
	`</w:numbering>`

func TestNumbering_Labels(t *testing.T) {
	t.Parallel()
	styles := stylesPart(`<w:style w:type="numbering" w:styleId="ListStyle"><w:pPr><w:numPr><w:numId w:val="1"/></w:numPr></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Numbered"><w:pPr><w:numPr><w:numId w:val="3"/></w:numPr></w:pPr></w:style>`)
	item := func(num, lvl int, text string) string {
		return `<w:p><w:pPr><w:numPr><w:ilvl w:val="` + string(rune('0'+lvl)) + `"/><w:numId w:val="` + string(rune('0'+num)) + `"/></w:numPr></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	body := item(1, 0, "one") + item(1, 1, "one-a") + item(1, 1, "one-b") + item(1, 2, "deep") + item(1, 0, "two") + item(1, 1, "two-a") +
		item(2, 0, "restart") + item(2, 0, "restart-next") + item(3, 0, "bullet") + item(4, 0, "linked") +
		`<w:p><w:pPr><w:pStyle w:val="Numbered"/></w:pPr><w:r><w:t>by style</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Numbered"/><w:numPr><w:numId w:val="0"/></w:numPr></w:pPr><w:r><w:t>unnumbered</w:t></w:r></w:p>`
	b := build(t, body, map[string]string{"word/styles.xml": styles, "word/numbering.xml": listNumbering})
	items := role(b.root, "LI")
	var got []string
	for _, n := range items {
		got = append(got, textOf(n.Marker)+"|"+textOf(n))
	}
	want := []string{
		"1.|one", "1.a)|one-a", "1.b)|one-b", "1.2.1 |deep", "2.|two", "2.a)|two-a",
		"5.|restart", "6.|restart-next", "•|bullet", "7.|linked", "•|by style",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("labels:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if n := items[0]; n.Style.Display != css.ListItem || n.ListValue != 1 || n.Style.ListStylePosition != css.Outside ||
		n.Marker.Style.Width != css.Pts(18) || n.Style.Margin[css.Left] != css.Pts(36) || n.Style.TextIndent != css.Pts(0) {
		t.Errorf("first item: display %v value %d position %v marker width %v margin %v indent %v",
			n.Style.Display, n.ListValue, n.Style.ListStylePosition, n.Marker.Style.Width, n.Style.Margin[css.Left], n.Style.TextIndent)
	}
	if a := items[1].Marker.Style.TextAlign; a != css.AlignEnd {
		t.Errorf("right-justified level marker aligns %v", a)
	}
	if deep := items[3]; deep.Style.ListStylePosition != css.Inside {
		t.Errorf("space suffix marker is %v, want inside", deep.Style.ListStylePosition)
	}
	if fam := items[8].Marker.Style.FontFamilies; fam[0] == "Symbol" {
		t.Errorf("Symbol bullet keeps the Symbol family: %v", fam)
	}
	if a := items[8].Marker.Style.LabelAscent; a != 1.005 {
		t.Errorf("Symbol bullet's line ascent %v em, want Symbol's 1.005", a)
	}
	if a := items[0].Marker.Style.LabelAscent; a != 0 {
		t.Errorf("a number's line ascent %v em, want its own face's", a)
	}
	if len(role(b.root, "LI")) != len(want) {
		t.Errorf("numId 0 still numbers")
	}
	if lists := role(b.root, "L"); len(lists) != 1 || len(lists[0].Children) != len(want) {
		t.Errorf("list items not grouped in one L: %d groups", len(lists))
	} else if lists[0].Numbering != typeset.NumberingDecimal {
		t.Errorf("list numbering %d, want decimal", lists[0].Numbering)
	}
	if items[8].Numbering != typeset.NumberingDisc || items[1].Numbering != typeset.NumberingLowerAlpha {
		t.Errorf("bullet numbering %d, letter %d", items[8].Numbering, items[1].Numbering)
	}
}

// TestNumbering_LabelSlots sets a label's characters in the typefaces of
// their slots, as Word prints them: the number of decimalEnclosedCircle
// and a bullet under hint eastAsia in the East Asian typeface, MS Mincho
// where none is named.
func TestNumbering_LabelSlots(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		format, text, rpr string
		// want is the label's text nodes, each its text and first face.
		want []string
	}{
		{"decimalEnclosedCircle", "%1.", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/>`, []string{"③", "MS Mincho", ".", "Calibri"}},
		{"decimalEnclosedCircle", "%1", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="MS Gothic"/>`, []string{"③", "MS Gothic"}},
		{"decimalEnclosedCircleChinese", "%1", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/>`, []string{"③", "Calibri"}},
		{"bullet", "○", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:hint="eastAsia"/>`, []string{"○", "MS Mincho"}},
		{"bullet", "○", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/>`, []string{"○", "Calibri"}},
		{"bullet", "○", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:hint="eastAsia"/><w:lang w:eastAsia="zh-CN"/>`, []string{"○", "Calibri"}},
		{"decimal", "%1.", `<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/>`, []string{"3.", "Calibri"}},
	} {
		numbering := `<w:numbering ` + nsDecl + `><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="3"/><w:numFmt w:val="` + tc.format +
			`"/><w:lvlText w:val="` + tc.text + `"/><w:pPr><w:ind w:left="720" w:hanging="360"/></w:pPr><w:rPr>` + tc.rpr +
			`</w:rPr></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
		b := build(t, `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>item</w:t></w:r></w:p>`,
			map[string]string{"word/numbering.xml": numbering})
		items := role(b.root, "LI")
		if len(items) != 1 || items[0].Marker == nil {
			t.Fatalf("%s %s: no label", tc.format, tc.rpr)
		}
		var got []string
		for _, n := range items[0].Marker.Children {
			got = append(got, n.Text, n.Style.FontFamilies[0])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %s: %q, want %q", tc.format, tc.rpr, got, tc.want)
		}
	}
}

func TestNumbering_LabelWiderThanHangPushesTheText(t *testing.T) {
	t.Parallel()
	numbering := `<w:numbering ` + nsDecl + `><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1."/><w:pPr><w:ind w:left="480" w:hanging="480"/></w:pPr></w:lvl></w:abstractNum>` +
		`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>` +
		`<w:num w:numId="2"><w:abstractNumId w:val="0"/><w:lvlOverride w:ilvl="0"><w:startOverride w:val="1000000"/></w:lvlOverride></w:num></w:numbering>`
	settings := `<w:settings ` + nsDecl + `><w:defaultTabStop w:val="480"/></w:settings>`
	for _, tc := range []struct {
		name   string
		num    int
		indent float64
	}{
		{"label fits", 1, 0},
		// LibreOffice measured (cjklist34.docx): the text goes to the
		// next default stop, 48 points from the margin.
		{"label too wide", 2, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="` + strconv.Itoa(tc.num) + `"/></w:numPr></w:pPr><w:r><w:t>Item</w:t></w:r></w:p>`
			styles := `<w:styles ` + nsDecl + `><w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="22"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`
			b := build(t, body, map[string]string{"word/numbering.xml": numbering, "word/settings.xml": settings, "word/styles.xml": styles})
			items := find(b.root, func(n *layout.Node) bool { return n.Marker != nil })
			if len(items) != 1 {
				t.Fatalf("%d items", len(items))
			}
			if got := items[0].Style.TextIndent.Value; math.Abs(got-tc.indent) > 0.01 {
				t.Errorf("text indent %.2f, want %.2f", got, tc.indent)
			}
		})
	}
}

// TestNumbering_EmptyLabelKeepsItsTab sets the text of an item whose level
// has an empty lvlText and a tab suffix at the indent, as Word prints it:
// the marker spans the hanging indent and draws nothing, not even the
// level's picture bullet. A suffix of nothing, or no hanging indent,
// leaves no marker.
func TestNumbering_EmptyLabelKeepsItsTab(t *testing.T) {
	t.Parallel()
	const ind = `<w:pPr><w:ind w:left="720" w:hanging="360"/></w:pPr>`
	for _, tc := range []struct {
		name, lvl string
		marker    bool
	}{
		{"tab", `<w:numFmt w:val="bullet"/><w:lvlText w:val=""/>` + ind, true},
		{"picture", `<w:numFmt w:val="bullet"/><w:lvlText w:val=""/><w:lvlPicBulletId w:val="0"/>` + ind, true},
		{"nothing", `<w:numFmt w:val="bullet"/><w:lvlText w:val=""/><w:suff w:val="nothing"/>` + ind, false},
		{"no hanging indent", `<w:numFmt w:val="decimal"/><w:lvlText w:val=""/>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			numbering := `<w:numbering ` + nsDecl + `><w:numPicBullet w:numPicBulletId="0"><w:pict><v:shape style="width:20pt;height:40pt"><v:imagedata r:id="rIdpic"/></v:shape></w:pict></w:numPicBullet>` +
				`<w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0">` + tc.lvl + `</w:lvl></w:abstractNum>` +
				`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
			rels := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rIdpic" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/a.png"/></Relationships>`
			body := `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>Item</w:t></w:r></w:p>`
			b := build(t, body, map[string]string{"word/numbering.xml": numbering, "word/_rels/numbering.xml.rels": rels, "word/media/a.png": pngData(t, 4, 8)})
			items := find(b.root, func(n *layout.Node) bool { return n.Marker != nil })
			if !tc.marker {
				if len(items) != 0 {
					t.Fatalf("%d labelled items, want none", len(items))
				}
				return
			}
			if len(items) != 1 {
				t.Fatalf("%d labelled items, want 1", len(items))
			}
			m := items[0].Marker
			if m.Style.Width.Value != 18 || items[0].Style.ListStylePosition != css.Outside {
				t.Errorf("marker %v wide, position %v; want the 18-point hanging indent outside", m.Style.Width.Value, items[0].Style.ListStylePosition)
			}
			if textOf(m) != "" || len(find(m, func(n *layout.Node) bool { return n.Picture != nil })) != 0 {
				t.Errorf("the empty label draws %q or a picture", textOf(m))
			}
		})
	}
}

func TestNumbering_SoftHyphenBulletPrints(t *testing.T) {
	t.Parallel()
	numbering := `<w:numbering ` + nsDecl + `><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:numFmt w:val="bullet"/><w:lvlText w:val="` + "\u00ad" + `"/><w:pPr><w:ind w:left="720" w:hanging="360"/></w:pPr></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
	body := `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>Item</w:t></w:r></w:p>`
	items := find(build(t, body, map[string]string{"word/numbering.xml": numbering}).root, func(n *layout.Node) bool { return n.Marker != nil })
	if len(items) != 1 || textOf(items[0].Marker) != "-" {
		t.Fatalf("labels %d, %q", len(items), textOf(items[0].Marker))
	}
}

// TestRuns_SymbolActualText locks what a reader hears of a run in a symbol
// font: the characters its codes stand for, as its ActualText, while a run
// in a text font carries none.
func TestRuns_SymbolActualText(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:rPr><w:rFonts w:ascii="Symbol" w:hAnsi="Symbol"/></w:rPr><w:t>` + "a" + `</w:t></w:r><w:r><w:t>plain</w:t></w:r></w:p>`
	b := build(t, body, nil)
	runs := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text })
	if len(runs) != 2 {
		t.Fatalf("%d runs, want 2", len(runs))
	}
	if runs[0].ActualText != "•α" || runs[1].ActualText != "" {
		t.Errorf("actual texts %q and %q, want \"•α\" and none", runs[0].ActualText, runs[1].ActualText)
	}
}

// TestNumbering_PictureBullet labels the items of a level of a picture
// bullet (17.9.10 lvlPicBulletId, 17.9.21 numPicBullet) with its picture,
// as tall as the label's size less 2 points, as wide as its shape's
// proportions give (see bulletPicture).
func TestNumbering_PictureBullet(t *testing.T) {
	t.Parallel()
	numbering := `<w:numbering ` + nsDecl + `><w:numPicBullet w:numPicBulletId="0"><w:pict><v:shape style="width:20pt;height:40pt"><v:imagedata r:id="rIdpic"/></v:shape></w:pict></w:numPicBullet>` +
		`<w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:numFmt w:val="bullet"/><w:lvlText w:val="` + "" + `"/><w:lvlPicBulletId w:val="0"/><w:pPr><w:ind w:left="720" w:hanging="360"/></w:pPr></w:lvl></w:abstractNum>` +
		`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`
	rels := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rIdpic" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/a.png"/></Relationships>`
	body := `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>item</w:t></w:r></w:p>`
	b := build(t, body, map[string]string{"word/numbering.xml": numbering, "word/_rels/numbering.xml.rels": rels, "word/media/a.png": pngData(t, 4, 8)})
	items := role(b.root, "LI")
	if len(items) != 1 || items[0].Marker == nil {
		t.Fatalf("%d items", len(items))
	}
	pics := find(items[0].Marker, func(n *layout.Node) bool { return n.Kind == layout.Replaced && n.Picture != nil })
	if len(pics) != 1 {
		t.Fatalf("the label holds %d pictures, want the bullet", len(pics))
	}
	if p := pics[0].Picture; math.Abs(p.Height-(items[0].Marker.Style.FontSize-2)) > 1e-9 || math.Abs(p.Width-p.Height/2) > 1e-9 {
		t.Errorf("bullet %v by %v in a label of %v points, want its size less 2 tall, half as wide", p.Width, p.Height, items[0].Marker.Style.FontSize)
	}
	if strings.Contains(textOf(items[0].Marker), "") {
		t.Errorf("the label draws its text %q too", textOf(items[0].Marker))
	}
}
