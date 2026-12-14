package odp

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// presStyles are a master's presentation styles as LibreOffice writes
// them: the title, and outline levels one to three, each from the last.
const presStyles = `<style:style style:name="Default-title" style:family="presentation"><style:graphic-properties draw:stroke="none" draw:fill="none" draw:textarea-vertical-align="middle"/>` +
	`<style:paragraph-properties fo:text-align="center"/><style:text-properties fo:font-family="'Liberation Sans'" fo:font-size="44pt"/></style:style>` +
	`<style:style style:name="Default-outline1" style:family="presentation"><style:graphic-properties draw:stroke="none" draw:fill="none" style:shrink-to-fit="true"/>` +
	`<style:paragraph-properties fo:margin-top="0.5cm"/><style:text-properties fo:font-family="'Liberation Sans'" fo:font-size="32pt"/></style:style>` +
	`<style:style style:name="Default-outline2" style:family="presentation" style:parent-style-name="Default-outline1"><style:paragraph-properties fo:margin-top="0.4cm"/><style:text-properties fo:font-size="28pt"/></style:style>` +
	`<style:style style:name="Default-outline3" style:family="presentation" style:parent-style-name="Default-outline2"><style:text-properties fo:font-size="24pt"/></style:style>`

func TestRead_ParagraphStyles(t *testing.T) {
	f := flat{
		fonts:  `<style:font-face style:name="DejaVu Sans1" svg:font-family="'DejaVu Sans'"/>`,
		styles: presStyles,
		auto: `<style:style style:name="pr1" style:family="presentation" style:parent-style-name="Default-outline1"><style:text-properties fo:color="#00ff00"/></style:style>` +
			`<style:style style:name="pr2" style:family="presentation" style:parent-style-name="Default-title"/>` +
			`<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties fo:text-align="end" fo:line-height="150%" fo:margin-bottom="0.2cm"/><style:text-properties fo:font-size="50%"/></style:style>` +
			`<style:style style:name="T1" style:family="text"><style:text-properties fo:font-weight="bold" fo:font-style="italic" style:text-underline-style="solid" style:text-position="super 58%" style:font-name="DejaVu Sans1" fo:language="de" fo:country="DE"/></style:style>`,
		body: page(`<draw:frame presentation:style-name="pr2" presentation:class="title" svg:width="10cm" svg:height="2cm"><draw:text-box><text:p>Title</text:p></draw:text-box></draw:frame>` +
			`<draw:frame presentation:style-name="pr1" presentation:class="outline" svg:width="10cm" svg:height="8cm"><draw:text-box>` +
			`<text:list><text:list-item><text:p>One</text:p><text:list><text:list-item><text:p text:style-name="P1">Two <text:span text:style-name="T1">x</text:span></text:p>` +
			`<text:list><text:list-item><text:p>Three</text:p></text:list-item></text:list></text:list-item></text:list></text:list-item></text:list>` +
			`</draw:text-box></draw:frame>`),
	}
	doc, _ := read(t, f.bytes())
	title := doc.Slides[0].Shapes[0]
	if p := title.Text.Paragraphs[0]; p.Align != css.AlignCenter || p.Style.Size != 44 || title.Text.Anchor != slides.AnchorMiddle || title.Fill.Kind != slides.FillNone {
		t.Errorf("title = %+v %+v", title, p)
	}
	ps := doc.Slides[0].Shapes[1].Text.Paragraphs
	if len(ps) != 3 {
		t.Fatalf("paragraphs = %d", len(ps))
	}
	green := css.Color{G: 1, A: 1}
	for i, want := range []struct {
		level  int
		size   float64
		before float64
	}{{0, 32, cm(0.5)}, {1, 28, cm(0.4)}, {2, 24, cm(0.4)}} {
		p := ps[i]
		if p.Level != want.level || !near(p.Style.Size, want.size) || !near(p.SpaceBefore, want.before) || p.Style.Color != green {
			t.Errorf("paragraph %d = level %d size %v before %v colour %v, want %+v", i, p.Level, p.Style.Size, p.SpaceBefore, p.Style.Color, want)
		}
	}
	two := ps[1]
	if two.Align != css.AlignEnd || two.LineSpacing != 1.5 || !near(two.SpaceAfter, cm(0.2)) {
		t.Errorf("paragraph style = %+v", two)
	}
	x := two.Runs[len(two.Runs)-1].Style
	if !x.Bold || !x.Italic || !x.Underline || x.Script != slides.Superscript || x.Lang != "de-DE" || x.Families[0] != "DejaVu Sans" {
		t.Errorf("span style = %+v", x)
	}
}

func TestRead_AutomaticColour(t *testing.T) {
	for _, tt := range []struct {
		name, fill string
		want       css.Color
	}{
		// The built-in standard style's green, #18a303, is dark: Impress
		// prints its text white.
		{"dark fill", `draw:fill="solid" draw:fill-color="#18a303"`, css.Color{R: 1, G: 1, B: 1, A: 1}},
		{"light fill", `draw:fill="solid" draw:fill-color="#ffff00"`, css.Color{A: 1}},
		{"default blue", `draw:fill="solid" draw:fill-color="#729fcf"`, css.Color{A: 1}},
		{"no fill on white", `draw:fill="none"`, css.Color{A: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := styledRect("", tt.fill)
			f.auto += `<style:style style:name="t" style:family="graphic" style:parent-style-name="s"><style:text-properties style:use-window-font-color="true"/></style:style>`
			f.body = page(`<draw:custom-shape draw:style-name="t" svg:width="1cm" svg:height="1cm"><text:p>x</text:p><draw:enhanced-geometry draw:type="rectangle"/></draw:custom-shape>`)
			if got := firstShape(t, f).Text.Paragraphs[0].Runs[0].Style.Color; got != tt.want {
				t.Errorf("colour = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRead_Runs(t *testing.T) {
	tests := []struct {
		name, p string
		want    []slides.Run
	}{
		{"white space", "<text:p>  a \n\t b  </text:p>", []slides.Run{{Text: "a b"}}},
		{
			"spaces tabs breaks", `<text:p>a<text:s text:c="3"/>b<text:tab/>c<text:line-break/>d <text:s/> e</text:p>`,
			[]slides.Run{{Text: "a   b\tc"}, {Break: true}, {Text: "d   e"}},
		},
		{
			"link", `<text:p>go <text:a xlink:href="https://x.test/">here</text:a></text:p>`,
			[]slides.Run{{Text: "go "}, {Text: "here", Href: "https://x.test/"}},
		},
		{
			"fields", `<text:p><text:page-number>3</text:page-number>/<text:page-count>9</text:page-count> <text:date>1/1/26</text:date> <text:time text:fixed="true">10:00</text:time> <loext:page-name>&lt;slide-name&gt;</loext:page-name></text:p>`,
			[]slides.Run{
				{Text: "3", Field: slides.FieldSlideNumber},
				{Text: "/"},
				{Text: "9", Field: slides.FieldSlideCount},
				{Text: " "},
				{Text: "1/1/26", Field: slides.FieldDate},
				{Text: " 10:00 "},
				{Text: "<slide-name>", Field: slides.FieldSlideName},
			},
		},
		// Measured on the pinned LibreOffice: an author field that is not
		// fixed prints nothing.
		{
			"author", `<text:p>by <text:author-name text:fixed="false">Ann</text:author-name><text:author-name text:fixed="true">Bob</text:author-name></text:p>`,
			[]slides.Run{{Text: "by Bob"}},
		},
		// A file-name field prints the name the file stores, as the
		// Writer and Word converters print theirs.
		{
			"file name", `<text:p>in <text:file-name text:display="name">Untitled1</text:file-name></text:p>`,
			[]slides.Run{{Text: "in Untitled1"}},
		},
		{"break trims", "<text:p>a <text:line-break/> b </text:p>", []slides.Run{{Text: "a"}, {Break: true}, {Text: "b"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := firstShape(t, flat{body: page(`<draw:frame svg:width="5cm" svg:height="2cm"><draw:text-box>` + tt.p + `</draw:text-box></draw:frame>`)})
			got := s.Text.Paragraphs[0].Runs
			if !slices.EqualFunc(got, tt.want, func(a, b slides.Run) bool {
				return a.Text == b.Text && a.Break == b.Break && a.Field == b.Field && a.Href == b.Href
			}) {
				t.Errorf("runs = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRead_Lists(t *testing.T) {
	lists := `<text:list-style style:name="L1">` +
		`<text:list-level-style-bullet text:level="1" text:bullet-char="▪"><style:list-level-properties text:space-before="1cm" text:min-label-width="2cm"/><style:text-properties fo:font-family="'DejaVu Sans'" fo:font-size="100%" fo:color="#ff0000"/></text:list-level-style-bullet>` +
		`<text:list-level-style-number text:level="2" style:num-format="a" style:num-suffix=")" text:start-value="3"><style:list-level-properties text:space-before="2cm" text:min-label-width="1cm"/></text:list-level-style-number>` +
		`<text:list-level-style-number text:level="3" style:num-format="1" style:num-suffix="."><style:list-level-properties text:list-level-position-and-space-mode="label-alignment"><style:list-level-label-alignment fo:margin-left="3cm" fo:text-indent="-1cm"/></style:list-level-properties></text:list-level-style-number>` +
		`<text:list-level-style-bullet text:level="4" text:bullet-char="&#xf095;"><style:text-properties fo:font-family="StarBats"/></text:list-level-style-bullet>` +
		`</text:list-style>`
	item := func(p string, nested string) string {
		return `<text:list-item><text:p>` + p + `</text:p>` + nested + `</text:list-item>`
	}
	body := page(`<draw:frame svg:width="10cm" svg:height="8cm"><draw:text-box>` +
		`<text:list>` + item("default", `<text:list>`+item("default two", "")+`</text:list>`) + `</text:list>` +
		`<text:list text:style-name="L1">` + item("bullet", `<text:list>`+item("number", `<text:list>`+item("aligned", `<text:list>`+item("starbats", "")+`</text:list>`)+`</text:list>`)+`</text:list>`) +
		`<text:list-header><text:p>header</text:p></text:list-header></text:list>` +
		`</draw:text-box></draw:frame>`)
	ps := firstShape(t, flat{auto: lists, body: body}).Text.Paragraphs
	type want struct {
		margin, indent float64
		bullet         *slides.Bullet
	}
	wants := []want{
		// Measured on the pinned LibreOffice: a list of no style indents
		// each level 0.6 cm, its bullet 45% of the text, StarBats'
		// U+F095, which the builder draws as OpenSymbol's bullet.
		{cm(0.6), -cm(0.6), &slides.Bullet{Kind: slides.BulletChar, Char: "\uf095", Families: []string{"StarBats"}, Scale: 0.45}},
		{cm(1.2), -cm(0.6), &slides.Bullet{Kind: slides.BulletChar, Char: "\uf095", Families: []string{"StarBats"}, Scale: 0.45}},
		{cm(3), -cm(2), &slides.Bullet{Kind: slides.BulletChar, Char: "▪", Families: []string{"DejaVu Sans"}, Scale: 1, Color: css.Color{R: 1, A: 1}}},
		{cm(3), -cm(1), &slides.Bullet{Kind: slides.BulletNumber, Format: "alphaLcParenR", StartAt: 3, Scale: 0.45}},
		// Impress lays a label-alignment level out with no indent; a level
		// starting at 1 continues the count (StartAt 0).
		{0, 0, &slides.Bullet{Kind: slides.BulletNumber, Format: "arabicPeriod", Scale: 0.45}},
		// A list style's StarBats bullet is recoded on reading.
		{0, 0, &slides.Bullet{Kind: slides.BulletChar, Char: "•", Families: []string{"OpenSymbol"}, Scale: 0.45}},
		// A list header starts where its level's item text does, with no
		// label.
		{cm(3), 0, nil},
	}
	if len(ps) != len(wants) {
		t.Fatalf("paragraphs = %q", texts(ps))
	}
	for i, w := range wants {
		p := ps[i]
		// The label starts its label width before the first line.
		if !near(p.MarginLeft, w.margin) || !near(p.Indent-p.LabelWidth, w.indent) {
			t.Errorf("%d: margin %v label at %v, want %v %v", i, p.MarginLeft, p.Indent-p.LabelWidth, w.margin, w.indent)
		}
		switch {
		case w.bullet == nil && p.Bullet != nil:
			t.Errorf("%d: bullet %+v, want none", i, *p.Bullet)
		case w.bullet != nil && (p.Bullet == nil || p.Bullet.Kind != w.bullet.Kind || p.Bullet.Char != w.bullet.Char || !slices.Equal(p.Bullet.Families, w.bullet.Families) ||
			p.Bullet.Format != w.bullet.Format || p.Bullet.StartAt != w.bullet.StartAt || p.Bullet.Scale != w.bullet.Scale || p.Bullet.Color != w.bullet.Color):
			t.Errorf("%d: bullet %+v, want %+v", i, p.Bullet, *w.bullet)
		}
	}
}

func TestNumberScheme(t *testing.T) {
	tests := []struct{ format, prefix, suffix, want string }{
		{"1", "", ".", "arabicPeriod"},
		{"1", "", "", "arabicPlain"},
		{"1", "(", ")", "arabicParenBoth"},
		{"i", "", ")", "romanLcParenR"},
		{"A", "", ".", "alphaUcPeriod"},
		{"I", "", "-", "romanUcPeriod"},
		{"I", "", "", "romanUcPlain"},
		{"a", "", "", "alphaLcPlain"},
		{"一, 二, 三, ...", "", ".", "arabicPeriod"},
	}
	for _, tt := range tests {
		if got := numberScheme(tt.format, tt.prefix, tt.suffix); got != tt.want {
			t.Errorf("numberScheme(%q, %q, %q) = %q, want %q", tt.format, tt.prefix, tt.suffix, got, tt.want)
		}
	}
}

func TestRead_ListStart(t *testing.T) {
	style := `<text:list-style style:name="N"><text:list-level-style-number text:level="1" style:num-format="1" text:start-value="4"/></text:list-style>`
	item := func(attr string) string { return `<text:list-item` + attr + `><text:p>x</text:p></text:list-item>` }
	tests := []struct {
		name, lists string
		want        []int
	}{
		{"level start at a list's first item", `<text:list text:style-name="N">` + item("") + item("") + `</text:list>`, []int{4, 0}},
		{"continued list", `<text:list text:style-name="N">` + item("") + `</text:list><text:list text:style-name="N" text:continue-numbering="true">` + item("") + `</text:list>`, []int{4, 0}},
		{"item restart", `<text:list text:style-name="N">` + item("") + item(` text:start-value="9"`) + `</text:list>`, []int{4, 9}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps := firstShape(t, flat{auto: style, body: page(`<draw:frame svg:width="10cm" svg:height="8cm"><draw:text-box>` + tt.lists + `</draw:text-box></draw:frame>`)}).Text.Paragraphs
			var got []int
			for _, p := range ps {
				got = append(got, p.Bullet.StartAt)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("starts = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestRead_FieldFormat locks the format a date or time field takes:
// the Impress format its data style chooses ([reader.fieldCode]), the
// numeric date of fixed order in the locale's order.
func TestRead_FieldFormat(t *testing.T) {
	ds := `<number:date-style style:name="D1"><number:day number:style="long"/><number:text>.</number:text><number:month number:style="long"/><number:text>.</number:text><number:year number:style="long"/></number:date-style>` +
		`<number:time-style style:name="T1"><number:hours number:style="long"/><number:text>:</number:text><number:minutes number:style="long"/></number:time-style>`
	tests := []struct{ name, p, want string }{
		{"date", `<text:date style:data-style-name="D1">1.1.2026</text:date>`, "mm/dd/yyyy"},
		{"time", `<text:time style:data-style-name="T1">10:00</text:time>`, "hh:mm"},
		{"default", `<text:date>1/1/26</text:date>`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := firstShape(t, flat{auto: ds, body: page(`<draw:frame svg:width="5cm" svg:height="2cm"><draw:text-box><text:p>` + tt.p + `</text:p></draw:text-box></draw:frame>`)})
			if r := s.Text.Paragraphs[0].Runs[0]; r.Format != tt.want {
				t.Errorf("format = %q, want %q", r.Format, tt.want)
			}
		})
	}
}

func TestRead_PlaceholderBaseStyle(t *testing.T) {
	f := flat{
		styles: `<style:style style:name="M-title" style:family="presentation"><style:paragraph-properties fo:text-align="center"/><style:text-properties fo:font-size="40pt"/></style:style>`,
		auto: `<style:style style:name="pr1" style:family="presentation"><style:graphic-properties draw:fill="none"/></style:style>` +
			`<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="15.75cm"/></style:page-layout>`,
		master: `<style:master-page style:name="M" style:page-layout-name="pm1"/>`,
		body:   `<draw:page draw:master-page-name="M"><draw:frame presentation:class="title" presentation:style-name="pr1" svg:width="20cm" svg:height="3cm"><draw:text-box><text:p>T</text:p></draw:text-box></draw:frame></draw:page>`,
	}
	doc, _ := read(t, f.bytes())
	p := doc.Slides[0].Shapes[0].Text.Paragraphs[0]
	if p.Align != css.AlignCenter || !near(p.Runs[0].Style.Size, 40) {
		t.Errorf("paragraph = align %v size %v, want the master title's", p.Align, p.Runs[0].Style.Size)
	}
}

// TestRead_BuiltinPresentationStyles checks that a placeholder whose
// master has no presentation style of its class takes Impress's built-in
// one: the title centred at 44 points, the outline's second level at 28
// points 0.4 cm below the first, neither filled nor inset.
func TestRead_BuiltinPresentationStyles(t *testing.T) {
	f := flat{
		auto:   `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="28cm" fo:page-height="15.75cm"/></style:page-layout>`,
		master: `<style:master-page style:name="M" style:page-layout-name="pm1"/>`,
		body: `<draw:page draw:master-page-name="M"><draw:frame presentation:class="title" presentation:style-name="none" svg:width="20cm" svg:height="3cm"><draw:text-box><text:p>T</text:p></draw:text-box></draw:frame>` +
			`<draw:frame presentation:class="outline" presentation:style-name="none" svg:width="20cm" svg:height="8cm"><draw:text-box><text:list><text:list-item><text:p>A</text:p><text:list><text:list-item><text:p>B</text:p></text:list-item></text:list></text:list-item></text:list></draw:text-box></draw:frame></draw:page>`,
	}
	doc, _ := read(t, f.bytes())
	title, outline := doc.Slides[0].Shapes[0], doc.Slides[0].Shapes[1]
	if p := title.Text.Paragraphs[0]; p.Align != css.AlignCenter || !near(p.Runs[0].Style.Size, 44) {
		t.Errorf("title = align %v size %v, want centred at 44", p.Align, p.Runs[0].Style.Size)
	}
	if title.Fill.Kind != slides.FillNone || outline.Fill.Kind != slides.FillNone {
		t.Errorf("fills = %v, %v, want none", title.Fill, outline.Fill)
	}
	if b := outline.Text.Paragraphs[1]; !near(b.Runs[0].Style.Size, 28) || !near(b.SpaceBefore, cm(0.4)) {
		t.Errorf("second level = size %v before %v, want 28 and %v", b.Runs[0].Style.Size, b.SpaceBefore, cm(0.4))
	}
	if in := outline.Text.Insets; in != [4]float64{} {
		t.Errorf("outline insets = %+v, want none", in)
	}
}

func TestRead_ParagraphSpacingTabsAndRise(t *testing.T) {
	t.Parallel()
	f := flat{
		styles: `<style:default-style style:family="graphic"><style:paragraph-properties style:tab-stop-distance="1.25cm"/></style:default-style>`,
		auto: `<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties fo:line-height="150%" style:line-height-at-least="0.5cm"/></style:style>` +
			`<style:style style:name="P2" style:family="paragraph"><style:paragraph-properties style:tab-stop-distance="2cm"/></style:style>` +
			`<style:style style:name="T1" style:family="text"><style:text-properties fo:font-size="20pt" style:text-position="-33% 50%"/></style:style>` +
			`<style:style style:name="T2" style:family="text"><style:text-properties fo:font-size="20pt" style:text-position="10%"/></style:style>`,
		body: page(`<draw:frame svg:width="10cm" svg:height="8cm"><draw:text-box>` +
			`<text:p text:style-name="P1">a<text:span text:style-name="T1">b</text:span><text:span text:style-name="T2">c</text:span></text:p>` +
			`<text:p text:style-name="P2">d</text:p></draw:text-box></draw:frame>`),
	}
	doc, _ := read(t, f.bytes())
	ps := doc.Slides[0].Shapes[0].Text.Paragraphs
	if p := ps[0]; !near(p.LineSpacingAtLeast, cm(0.5)) || p.LineSpacing != 1 || p.LineSpacingPoints != 0 || !near(p.DefaultTab, cm(1.25)) {
		t.Errorf("first paragraph %+v", p)
	}
	if !near(ps[1].DefaultTab, cm(2)) || ps[1].LineSpacingAtLeast != 0 {
		t.Errorf("second paragraph %+v", ps[1])
	}
	runs := ps[0].Runs
	for i, want := range []struct{ rise, size float64 }{{0, 18}, {-0.33, 10}, {0.1, 11.6}} {
		if s := runs[i].Style; !near(s.Rise, want.rise) || !near(s.Size, want.size) || s.Script != slides.Baseline {
			t.Errorf("run %d style %+v, want rise %v size %v", i, s, want.rise, want.size)
		}
	}
}

func TestRead_TextLinkJumps(t *testing.T) {
	t.Parallel()
	f := flat{body: page(`<draw:frame svg:width="10cm" svg:height="8cm"><draw:text-box><text:p>`+
		`<text:a xlink:href="#Slide 2">a</text:a><text:a xlink:href="#shape">b</text:a><text:a xlink:href="#nowhere">c</text:a><text:a xlink:href="https://example.com">d</text:a>`+
		`</text:p></draw:text-box></draw:frame>`) +
		`<draw:page draw:name="page2" draw:master-page-name="Default"><draw:g><draw:rect draw:name="shape" svg:width="1cm" svg:height="1cm"/></draw:g></draw:page>`}
	doc, _ := read(t, f.bytes())
	runs := doc.Slides[0].Shapes[0].Text.Paragraphs[0].Runs
	want := []struct {
		href string
		jump int
	}{{"", 2}, {"", 2}, {"#nowhere", 0}, {"https://example.com", 0}}
	if len(runs) != len(want) {
		t.Fatalf("runs %+v", runs)
	}
	for i, w := range want {
		if runs[i].Href != w.href || runs[i].Jump != w.jump {
			t.Errorf("run %d %q href %q jump %d, want %+v", i, runs[i].Text, runs[i].Href, runs[i].Jump, w)
		}
	}
}

func TestRead_ParagraphDirection(t *testing.T) {
	t.Parallel()
	f := flat{
		styles: `<style:default-style style:family="graphic"><style:paragraph-properties style:writing-mode="rl-tb"/></style:default-style>` +
			`<style:style style:name="gL" style:family="graphic"><style:paragraph-properties style:writing-mode="lr-tb"/></style:style>` +
			`<style:style style:name="gN" style:family="graphic"/>`,
		auto: `<style:style style:name="gA" style:family="graphic" style:parent-style-name="gN"><style:paragraph-properties style:writing-mode="lr-tb"/></style:style>` +
			`<style:style style:name="PL" style:family="paragraph"><style:paragraph-properties style:writing-mode="lr-tb"/></style:style>`,
		body: page(`<draw:frame draw:style-name="gL" svg:width="5cm" svg:height="1cm"><draw:text-box><text:p>common</text:p></draw:text-box></draw:frame>` +
			`<draw:frame draw:style-name="gA" svg:width="5cm" svg:height="1cm"><draw:text-box><text:p>automatic</text:p></draw:text-box></draw:frame>` +
			`<draw:frame draw:style-name="gN" svg:width="5cm" svg:height="1cm"><draw:text-box><text:p text:style-name="PL">paragraph</text:p></draw:text-box></draw:frame>` +
			`<draw:frame draw:style-name="gN" svg:width="5cm" svg:height="1cm"><draw:text-box><text:p>default</text:p></draw:text-box></draw:frame>`),
	}
	doc, _ := read(t, f.bytes())
	for i, want := range []bool{false, true, false, true} {
		if got := doc.Slides[0].Shapes[i].Text.Paragraphs[0].RightToLeft; got != want {
			t.Errorf("frame %d right to left %v, want %v", i, got, want)
		}
	}
}

// TestRead_Highlight paints a run's fo:background-color behind its text,
// as Impress prints a highlighted run, and a transparent one clears it.
func TestRead_Highlight(t *testing.T) {
	f := flat{body: page(`<draw:frame svg:width="5cm" svg:height="2cm"><draw:text-box><text:p><text:span text:style-name="hl">a</text:span><text:span text:style-name="hl"><text:span text:style-name="clear">b</text:span></text:span></text:p></draw:text-box></draw:frame>`)}
	f.auto = `<style:style style:name="hl" style:family="text"><style:text-properties fo:background-color="#ffff00"/></style:style>` +
		`<style:style style:name="clear" style:family="text"><style:text-properties fo:background-color="transparent"/></style:style>`
	runs := firstShape(t, f).Text.Paragraphs[0].Runs
	if len(runs) != 2 {
		t.Fatalf("runs = %+v", runs)
	}
	if got, want := runs[0].Style.Highlight, (css.Color{R: 1, G: 1, A: 1}); got != want {
		t.Errorf("highlight = %v, want %v", got, want)
	}
	if got := runs[1].Style.Highlight; got.A != 0 {
		t.Errorf("cleared highlight = %v, want none", got)
	}
}

// TestRead_LinkColour draws a link's text in Impress's link colour, navy,
// unless a span or paragraph style of the text's own sets a colour.
func TestRead_LinkColour(t *testing.T) {
	navy := css.Color{B: 128.0 / 255, A: 1}
	red := css.Color{R: 1, A: 1}
	f := flat{body: page(`<draw:frame svg:width="10cm" svg:height="4cm"><draw:text-box>` +
		`<text:p><text:a xlink:href="https://x.test/">a</text:a></text:p>` +
		`<text:p><text:span text:style-name="red"><text:a xlink:href="https://x.test/">b</text:a></text:span></text:p>` +
		`<text:p text:style-name="P"><text:a xlink:href="#page1">c</text:a></text:p>` +
		`</draw:text-box></draw:frame>`)}
	f.auto = `<style:style style:name="red" style:family="text"><style:text-properties fo:color="#ff0000"/></style:style>` +
		`<style:style style:name="P" style:family="paragraph"><style:text-properties fo:color="#ff0000"/></style:style>`
	paras := firstShape(t, f).Text.Paragraphs
	for i, want := range []css.Color{navy, red, red} {
		if got := paras[i].Runs[0].Style.Color; got != want {
			t.Errorf("paragraph %d: colour %v, want %v", i+1, got, want)
		}
	}
}

// TestRead_TextStyleNameStylesNothing checks that a shape's
// draw:text-style-name reaches none of its paragraphs, an outline
// placeholder's levels included, as Impress prints them.
func TestRead_TextStyleNameStylesNothing(t *testing.T) {
	f := flat{
		styles: presStyles,
		auto: `<style:style style:name="pr1" style:family="presentation" style:parent-style-name="Default-outline1"/>` +
			`<style:style style:name="P9" style:family="paragraph"><style:paragraph-properties fo:text-align="end" fo:margin-bottom="1cm" fo:margin-left="2cm"/><style:text-properties fo:font-size="12pt"/></style:style>`,
		body: page(`<draw:frame presentation:style-name="pr1" draw:text-style-name="P9" presentation:class="outline" svg:width="10cm" svg:height="8cm"><draw:text-box>` +
			`<text:p>One</text:p><text:list><text:list-item><text:list><text:list-item><text:p>Two</text:p></text:list-item></text:list></text:list-item></text:list>` +
			`</draw:text-box></draw:frame>` +
			`<draw:frame draw:text-style-name="P9" svg:width="10cm" svg:height="2cm"><draw:text-box><text:p>Three</text:p></draw:text-box></draw:frame>`),
	}
	doc, _ := read(t, f.bytes())
	var ps []slides.Paragraph
	for _, s := range doc.Slides[0].Shapes {
		ps = append(ps, s.Text.Paragraphs...)
	}
	for i, want := range []float64{32, 28, 18} {
		p := ps[i]
		if !near(p.Style.Size, want) || p.Align == css.AlignEnd || p.SpaceAfter != 0 || p.MarginLeft >= cm(2) {
			t.Errorf("paragraph %d = size %v align %v after %v margin %v, want size %v and nothing of P9", i, p.Style.Size, p.Align, p.SpaceAfter, p.MarginLeft, want)
		}
	}
}

// TestRead_ListItemIndents checks that a list item's paragraph margin and
// first-line offset add to its level's space before and label width, as
// Impress prints sd/tdf169524.odp's second outline level: a 1.6 cm margin
// and -1 cm offset under 0.6 cm and 1 cm wrap at 3.2 cm, start at 2.2 cm
// and label in the 1 cm before.
func TestRead_ListItemIndents(t *testing.T) {
	f := flat{
		auto: `<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties fo:margin-left="1.6cm" fo:text-indent="-1cm"/></style:style>` +
			`<text:list-style style:name="L1"><text:list-level-style-bullet text:level="1" text:bullet-char="o"><style:list-level-properties text:space-before="0.6cm" text:min-label-width="1cm"/></text:list-level-style-bullet></text:list-style>`,
		body: page(`<draw:frame svg:width="10cm" svg:height="8cm"><draw:text-box><text:list text:style-name="L1">` +
			`<text:list-item><text:p text:style-name="P1">One</text:p></text:list-item><text:list-item><text:p>Two</text:p></text:list-item>` +
			`</text:list></draw:text-box></draw:frame>`),
	}
	doc, _ := read(t, f.bytes())
	ps := doc.Slides[0].Shapes[0].Text.Paragraphs
	for i, want := range [][3]float64{{cm(3.2), cm(-1), cm(1)}, {cm(1.6), 0, cm(1)}} {
		p := ps[i]
		if !near(p.MarginLeft, want[0]) || !near(p.Indent, want[1]) || !near(p.LabelWidth, want[2]) || p.Bullet == nil {
			t.Errorf("paragraph %d: margin %.2f indent %.2f label %.2f bullet %v, want %.2f", i, p.MarginLeft, p.Indent, p.LabelWidth, p.Bullet, want)
		}
	}
}

// TestRead_TextStyleSpacesTheText checks that font-independent line
// spacing named by a shape's draw:text-style-name holds for its text, and
// named by a paragraph's own style does not.
func TestRead_TextStyleSpacesTheText(t *testing.T) {
	for _, tc := range []struct {
		name, frame, para string
		fontLines         bool
	}{
		{"text style", ` draw:text-style-name="PF"`, ``, false},
		{"paragraph style", ``, ` text:style-name="PF"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := flat{
				auto: `<style:style style:name="PF" style:family="paragraph"><style:paragraph-properties style:font-independent-line-spacing="true"/></style:style>`,
				body: page(`<draw:frame` + tc.frame + ` svg:width="10cm" svg:height="2cm"><draw:text-box><text:p` + tc.para + `>One</text:p></draw:text-box></draw:frame>`),
			}
			doc, _ := read(t, f.bytes())
			if got := doc.Slides[0].Shapes[0].Text.FontLineSpacing; got != tc.fontLines {
				t.Errorf("font line spacing %v, want %v", got, tc.fontLines)
			}
		})
	}
}

// TestRead_EmptyParagraphTakesItsSpan checks that an empty paragraph whose
// only span is empty takes that span's size, as Impress prints the empty
// line of sd/tdf161430.odp.
func TestRead_EmptyParagraphTakesItsSpan(t *testing.T) {
	f := flat{
		auto: `<style:style style:name="T1" style:family="text"><style:text-properties fo:font-size="38pt"/></style:style>`,
		body: page(`<draw:frame svg:width="10cm" svg:height="4cm"><draw:text-box><text:p>One</text:p><text:p><text:span text:style-name="T1"/></text:p><text:p><text:span text:style-name="T1">x</text:span></text:p></draw:text-box></draw:frame>`),
	}
	doc, _ := read(t, f.bytes())
	ps := doc.Slides[0].Shapes[0].Text.Paragraphs
	if got := ps[1].Style.Size; got != 38 {
		t.Errorf("empty paragraph at %v points, want 38", got)
	}
	if got := ps[0].Style.Size; got == 38 {
		t.Errorf("first paragraph at %v points, want the frame's", got)
	}
}

// TestRead_SpansAlikeMergedOnce pins the merging of a paragraph's spans
// that draw alike: 100,000 one-letter spans make one run, its text copied
// a few times, where joining each span to the run so far copies about 5
// GB. The read allocates about 120 MB for the tree of 300,000 nodes.
func TestRead_SpansAlikeMergedOnce(t *testing.T) {
	const spans = 100_000
	f := flat{body: page(`<draw:frame svg:x="1cm" svg:y="1cm" svg:width="20cm" svg:height="10cm"><draw:text-box><text:p>` +
		strings.Repeat(`<text:span>a</text:span>`, spans) + ` <text:span>b </text:span></text:p></draw:text-box></draw:frame>`)}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	sh := firstShape(t, f)
	runtime.ReadMemStats(&after)
	if len(sh.Text.Paragraphs) != 1 || len(sh.Text.Paragraphs[0].Runs) != 1 {
		t.Fatalf("read %+v, want one paragraph of one run", sh.Text.Paragraphs)
	}
	if got, want := sh.Text.Paragraphs[0].Runs[0].Text, strings.Repeat("a", spans)+" b"; got != want {
		t.Errorf("run of %d bytes, want %d", len(got), len(want))
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 1<<30 {
		t.Errorf("the read allocated %d bytes, want at most 1 GiB", alloc)
	}
}

// TestFinal_SubstituteBeforeAsian checks that a run's family list puts
// the face LibreOffice substitutes for a missing Latin face ahead of the
// Asian and complex faces, which a Latin letter does not take (see
// [runState.final]).
func TestFinal_SubstituteBeforeAsian(t *testing.T) {
	rs := runState{latin: "Arial Black", asian: "DejaVu Sans", complex: "Lohit Devanagari"}
	got := rs.final(css.Color{}).Families
	if len(got) < 3 || got[0] != "Arial Black" || got[1] == "DejaVu Sans" || got[len(got)-2] != "DejaVu Sans" {
		t.Errorf("families = %q, want Arial Black, its substitute, then DejaVu Sans and Lohit Devanagari", got)
	}
}

// TestRead_TabStopsPastTheCapReported reports the tab stops a paragraph
// leaves out past maxTabStops, and nothing at the cap.
func TestRead_TabStopsPastTheCapReported(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]int{maxTabStops: 0, maxTabStops + 1: 1} {
		var stops strings.Builder
		for i := range n {
			fmt.Fprintf(&stops, `<style:tab-stop style:position="%dmm"/>`, i+1)
		}
		f := flat{
			auto: `<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties><style:tab-stops>` + stops.String() + `</style:tab-stops></style:paragraph-properties></style:style>`,
			body: page(`<draw:frame svg:width="10cm" svg:height="8cm"><draw:text-box><text:p text:style-name="P1">a<text:tab/>b</text:p><text:p text:style-name="P1">c</text:p></draw:text-box></draw:frame>`),
		}
		doc, warnings := read(t, f.bytes())
		if got := len(doc.Slides[0].Shapes[0].Text.Paragraphs[0].TabStops); got != min(n, maxTabStops) {
			t.Errorf("%d stops: the paragraph keeps %d", n, got)
		}
		got := 0
		for _, w := range warnings {
			if w.Code == warn.LimitReached && w.Effect == warn.Omitted && strings.Contains(w.Message, "tab stops") {
				got++
			}
		}
		if got != want {
			t.Errorf("%d stops: %d tab stop warnings, want %d: %+v", n, got, want, warnings)
		}
	}
}
