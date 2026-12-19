package odt

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// withSettings returns the flat document data with a set of compatibility
// options holding items, config:config-item elements; no set at all when
// items is nil.
func withSettings(data []byte, items *string) []byte {
	if items == nil {
		return data
	}
	return []byte(strings.Replace(string(data), "<office:font-face-decls>", `<office:settings xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0">`+
		`<config:config-item-set config:name="ooo:configuration-settings">`+*items+`</config:config-item-set></office:settings><office:font-face-decls>`, 1))
}

// configItem returns a boolean config:config-item.
func configItem(name string, v bool) string {
	val := "false"
	if v {
		val = "true"
	}
	return `<config:config-item config:name="` + name + `" config:type="boolean">` + val + `</config:config-item>`
}

// TestConvert_ExternalLeading spaces Liberation Serif lines by the face's
// ascent, descent and line gap, the line gap left out when the document's
// compatibility options state AddExternalLeading false or leave it out.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, 12-point Liberation
//     Serif lines print 13.8 points apart without settings or under
//     AddExternalLeading true, 13.3 under false or a set of options that
//     leaves it out.
func TestConvert_ExternalLeading(t *testing.T) {
	body := `<text:p>one</text:p><text:p>two</text:p><text:p>three</text:p>`
	other := configItem("PrintTables", true)
	on, off := configItem("AddExternalLeading", true), configItem("AddExternalLeading", false)
	cases := []struct {
		name  string
		items *string
		pitch float64
	}{
		{"no settings", nil, 13.79},
		{"option on", &on, 13.79},
		{"option off", &off, 13.28},
		{"option left out", &other, 13.28},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, withSettings(doc{body: body}.flat(), tc.items), office.Options{})
			ls := lines(res.Pages[0])
			if len(ls) != 3 || !near(ls[1].y-ls[0].y, tc.pitch, 0.05) || !near(ls[2].y-ls[1].y, tc.pitch, 0.05) {
				t.Errorf("lines = %+v, want them %.2f apart", ls, tc.pitch)
			}
		})
	}
}

// TestConvert_SpacingOptions spaces paragraphs by the larger of their
// margins under AddParaTableSpacing false, drops the space above the
// paragraph that starts a page under AddParaTableSpacingAtStart false,
// and spaces a section by its edge paragraphs, contextual spacing stopping
// at its edges.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, paragraphs of 1 cm
//     above and 0.5 cm below print 1.5 cm apart, 1 cm under
//     AddParaTableSpacing false; under AddParaTableSpacingAtStart false
//     the first paragraph and the one after a page break print at the top
//     of the page area; paragraphs of contextual spacing print their
//     margins across a section's edges.
func TestConvert_SpacingOptions(t *testing.T) {
	auto := `<style:style style:name="M" style:family="paragraph"><style:paragraph-properties fo:margin-top="0.5cm" fo:margin-bottom="0.25cm"/></style:style>` +
		`<style:style style:name="K" style:family="paragraph"><style:paragraph-properties fo:margin-top="0.5cm" fo:margin-bottom="0.25cm" style:contextual-spacing="true"/></style:style>` +
		`<style:style style:name="F" style:family="paragraph"><style:paragraph-properties fo:margin-top="0.5cm" fo:break-before="page"/></style:style>` +
		`<style:style style:name="S" style:family="section"><style:section-properties/></style:style>`
	cm := 72 / 2.54
	line := 13.79
	leading := configItem("AddExternalLeading", true)
	sum, larger := leading+configItem("AddParaTableSpacing", true), leading+configItem("AddParaTableSpacing", false)
	noStart := leading + configItem("AddParaTableSpacingAtStart", false)
	section := `<text:p text:style-name="K">a</text:p><text:section text:style-name="S" text:name="S1"><text:p text:style-name="K">b</text:p>` +
		`<text:p text:style-name="K">c</text:p></text:section><text:p text:style-name="K">d</text:p>`
	cases := []struct {
		name, body string
		items      string
		gaps       []float64
	}{
		{"margins add up", `<text:p text:style-name="M">a</text:p><text:p text:style-name="M">b</text:p>`, sum, []float64{line + 0.75*cm}},
		{"larger margin", `<text:p text:style-name="M">a</text:p><text:p text:style-name="M">b</text:p>`, larger, []float64{line + 0.5*cm}},
		{"section edges add up", section, sum, []float64{line + 0.75*cm, line, line + 0.75*cm}},
		{"section edges, larger margin", section, larger, []float64{line + 0.5*cm, line, line + 0.5*cm}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, withSettings(doc{contentAuto: auto, body: tc.body}.flat(), &tc.items), office.Options{})
			ls := lines(res.Pages[0])
			if len(ls) != len(tc.gaps)+1 {
				t.Fatalf("lines = %+v, want %d", ls, len(tc.gaps)+1)
			}
			for i, g := range tc.gaps {
				if !near(ls[i+1].y-ls[i].y, g, 0.3) {
					t.Errorf("gap %d = %.2f, want %.2f (lines %+v)", i, ls[i+1].y-ls[i].y, g, ls)
				}
			}
		})
	}
	t.Run("no space at a page's start", func(t *testing.T) {
		body := `<text:p text:style-name="M">a</text:p><text:p text:style-name="F">b</text:p>`
		kept := convertDoc(t, withSettings(doc{contentAuto: auto, body: body}.flat(), &leading), office.Options{})
		dropped := convertDoc(t, withSettings(doc{contentAuto: auto, body: body}.flat(), &noStart), office.Options{})
		if len(kept.Pages) != 2 || len(dropped.Pages) != 2 {
			t.Fatalf("pages %d and %d, want 2", len(kept.Pages), len(dropped.Pages))
		}
		for p := range 2 {
			k, d := lines(kept.Pages[p]), lines(dropped.Pages[p])
			if !near(k[0].y-d[0].y, 0.5*cm, 0.05) {
				t.Errorf("page %d: first line at %.2f, %.2f with the option off, want 0.5 cm higher", p+1, k[0].y, d[0].y)
			}
		}
	})
}

// TestConvert_CellLineSpacing sizes a table cell whose paragraph is at
// 150 % as one at 100 % under compatibility options, and adds Writer's
// space for the spacing, 1.15 times the font size per percent above 100,
// under AddParaSpacingToTableCells and AddParaLineSpacingToTableCells
// true or without options.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, a one-cell table
//     of a 12 pt Liberation Serif paragraph at 150 % is 6.85 pt taller
//     than at 100 % without settings or under both items true, and as
//     tall under settings that leave either out or state it false.
func TestConvert_CellLineSpacing(t *testing.T) {
	auto := `<style:style style:name="N" style:family="paragraph"><style:paragraph-properties fo:line-height="150%"/></style:style>`
	body := func(style string) string {
		return `<table:table table:name="T"><table:table-column/><table:table-row><table:table-cell office:value-type="string">` +
			`<text:p text:style-name="` + style + `">a</text:p></table:table-cell></table:table-row></table:table><text:p>b</text:p>`
	}
	leading := configItem("AddExternalLeading", true)
	para, line := configItem("AddParaSpacingToTableCells", true), configItem("AddParaLineSpacingToTableCells", true)
	both, paraOnly, lineOnly := leading+para+line, leading+para, leading+line
	gap := func(t *testing.T, style string, items *string) float64 {
		t.Helper()
		res := convertDoc(t, withSettings(doc{contentAuto: auto, body: body(style)}.flat(), items), office.Options{})
		ls := lines(res.Pages[0])
		if len(ls) != 2 {
			t.Fatalf("lines = %+v, want 2", ls)
		}
		return ls[1].y - ls[0].y
	}
	cases := []struct {
		name  string
		items *string
		space bool
	}{
		{"no settings", nil, true},
		{"both items", &both, true},
		{"items left out", &leading, false},
		{"paragraph spacing alone", &paraOnly, false},
		{"line spacing alone", &lineOnly, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			single := gap(t, "Standard", tc.items)
			want := single
			if tc.space {
				// 240 twips × 50 × 1.15 / 100 = 138 twips, to the twip the
				// lines round to.
				want += 6.9
			}
			if got := gap(t, "N", tc.items); !near(got, want, 0.06) {
				t.Errorf("cell to next line %.2f, want %.2f (%.2f at 100 %%)", got, want, single)
			}
		})
	}
}

// TestConvert_CellMarginOut ends a table cell after its last paragraph's
// bottom margin without settings or under AddParaSpacingToTableCells
// true, and before it under the item false or a set of options that
// leaves it out.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, a one-cell table
//     of a 12 pt paragraph with a 0.5 cm bottom margin ends 0.5 cm higher
//     under settings that leave the item out than under the item true.
func TestConvert_CellMarginOut(t *testing.T) {
	auto := `<style:style style:name="M" style:family="paragraph"><style:paragraph-properties fo:margin-bottom="0.5cm"/></style:style>`
	body := `<table:table table:name="T"><table:table-column/><table:table-row><table:table-cell office:value-type="string">` +
		`<text:p text:style-name="M">a</text:p></table:table-cell></table:table-row></table:table><text:p>b</text:p>`
	leading := configItem("AddExternalLeading", true)
	on, off := leading+configItem("AddParaSpacingToTableCells", true), leading+configItem("AddParaSpacingToTableCells", false)
	cases := []struct {
		name   string
		items  *string
		margin bool
	}{
		{"no settings", nil, true},
		{"item true", &on, true},
		{"item false", &off, false},
		{"item left out", &leading, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, withSettings(doc{contentAuto: auto, body: body}.flat(), tc.items), office.Options{})
			ls := lines(res.Pages[0])
			if len(ls) != 2 {
				t.Fatalf("lines = %+v, want 2", ls)
			}
			// A 12 pt Liberation Serif line, with the face's line gap.
			want := 13.79
			if tc.margin {
				want += 0.5 * 72 / 2.54
			}
			if got := ls[1].y - ls[0].y; !near(got, want, 0.06) {
				t.Errorf("cell to next line %.2f, want %.2f", got, want)
			}
		})
	}
}

// TestConvert_IndexWithoutMarks prints an alphabetical index or a
// bibliography of a document that holds no mark of its kind as its title
// alone when the indexes are updated, as Writer updates it, and keeps the
// entries an index of marks saved; without the update each prints as
// stored.
func TestConvert_IndexWithoutMarks(t *testing.T) {
	index := `<text:alphabetical-index text:name="I"><text:alphabetical-index-source/><text:index-body>` +
		`<text:index-title text:name="I_Head"><text:p>Main index</text:p></text:index-title>` +
		`<text:p>Entry one, 3</text:p></text:index-body></text:alphabetical-index>`
	biblio := `<text:bibliography text:name="B"><text:bibliography-source/><text:index-body>` +
		`<text:index-title text:name="B_Head"><text:p>References</text:p></text:index-title>` +
		`<text:p>ABC: Author, Title</text:p></text:index-body></text:bibliography>`
	cases := []struct {
		name, body, want string
		update           bool
	}{
		{"no marks", `<text:p>Text</text:p>` + index + biblio, "Text\nMain index\nReferences", true},
		{"no marks, stored", `<text:p>Text</text:p>` + index + biblio, "Text\nMain index\nEntry one, 3\nReferences\nABC: Author, Title", false},
		{"marks", `<text:p>Text<text:alphabetical-index-mark text:string-value="Entry one"/>` +
			`<text:bibliography-mark text:identifier="ABC" text:bibliography-type="book">[ABC]</text:bibliography-mark></text:p>` + index + biblio,
			"Text[ABC]\nMain index\nEntry one, 3\nReferences\nABC: Author, Title", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, doc{body: tc.body}.pack(t), office.Options{UpdateIndexes: tc.update})
			if got := pageText(res.Pages[0]); got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestConvert_LabelWidthAndPosition starts the label of a list level in
// label-width-and-position mode at the paragraph's first-line indent past
// the level's space before, and the text min-label-width past the label,
// or min-label-distance past a wider label; under
// IgnoreFirstLineIndentInNumbering the indent counts for neither.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, labels of a 1 cm
//     space before and min-label-width and a 0.3 cm min-label-distance in
//     paragraphs of a 0.5 cm and a 2 cm indent start 0.5 and 2 cm past the
//     space before, their text 1 cm past them, or 0.3 cm past the label
//     "Chapter 1."; under IgnoreFirstLineIndentInNumbering at the space
//     before.
func TestConvert_LabelWidthAndPosition(t *testing.T) {
	cm := 72 / 2.54
	lvl := func(name, prefix string) string {
		return `<text:list-style style:name="` + name + `"><text:list-level-style-number text:level="1" style:num-prefix="` + prefix + `" style:num-suffix="." style:num-format="1">` +
			`<style:list-level-properties text:space-before="1cm" text:min-label-width="1cm" text:min-label-distance="0.3cm"/></text:list-level-style-number></text:list-style>`
	}
	styles := lvl("N", "") + lvl("W", "Chapter ") +
		`<style:style style:name="I" style:family="paragraph"><style:paragraph-properties fo:text-indent="0.5cm"/></style:style>` +
		`<style:style style:name="K" style:family="paragraph"><style:paragraph-properties fo:text-indent="2cm"/></style:style>`
	item := func(list, para string) string {
		return `<text:list text:style-name="` + list + `"><text:list-item><text:p text:style-name="` + para + `">text</text:p></text:list-item></text:list>`
	}
	margin := 2 * cm
	ignore := configItem("IgnoreFirstLineIndentInNumbering", true) + configItem("AddExternalLeading", true)
	cases := []struct {
		name, list, para string
		items            *string
		label            float64 // the label's start past the page margin
		text             float64 // the text's start past the label's
	}{
		{"indent", "N", "I", nil, 1.5 * cm, 1 * cm},
		{"indent past the label width", "N", "K", nil, 3 * cm, 1 * cm},
		// "Chapter 1." is 49.93 points wide in Liberation Serif 12 pt.
		{"wide label", "W", "I", nil, 1.5 * cm, 49.93 + 0.3*cm},
		{"indent ignored", "N", "K", &ignore, 1 * cm, 1 * cm},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, withSettings(doc{styles: styles, body: item(tc.list, tc.para)}.flat(), tc.items), office.Options{})
			rs := runs(res.Pages[0])
			if len(rs) < 2 {
				t.Fatalf("runs = %+v", rs)
			}
			label, body := rs[0], rs[len(rs)-1]
			if !near(label.x-margin, tc.label, 0.2) {
				t.Errorf("label %q at %.2f past the margin, want %.2f", label.text, label.x-margin, tc.label)
			}
			if !near(body.x-label.x, tc.text, 0.2) {
				t.Errorf("text %.2f past the label, want %.2f", body.x-label.x, tc.text)
			}
		})
	}
}

// TestConvert_JustifyLinesWithShrinking takes one more word on a justified
// line by narrowing its spaces under JustifyLinesWithShrinking: within a
// quarter of a space each, and on a line that does not end its paragraph
// only when Writer's weighing prefers the narrowing to the widening.
// Lines of Liberation Mono 10 points, a character 6.001 points wide, 5.977
// at the printer metrics a set of options without PrinterIndependentLayout
// lays it out at, the line's width set to reach over points short of the
// word's end.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, Writer takes the
//     word on 4-space lines up to 25% of the spaces, and on an 8-space
//     line before a one-letter word up to an overflow of 4.4 to 4.7
//     points (layout.writerShrinks).
func TestConvert_JustifyLinesWithShrinking(t *testing.T) {
	const face = 1229.0 / 2048 * 10
	on := configItem("JustifyLinesWithShrinking", true)
	tail := " " + strings.Repeat("z", 30)
	cases := []struct {
		name  string
		items *string
		words string
		last  bool
		over  float64
		first string
	}{
		{"within the limit", &on, "000 abc abc abc cccccccc", false, 5.5, "000 abc abc abc cccccccc"},
		{"past the limit", &on, "000 abc abc abc cccccccc", false, 6.3, "000 abc abc abc"},
		{"weighed in", &on, "000 abc abc abc abc abc abc abc c", false, 4.4, "000 abc abc abc abc abc abc abc c"},
		{"weighed out", &on, "000 abc abc abc abc abc abc abc c", false, 4.8, "000 abc abc abc abc abc abc abc"},
		{"last line", &on, "000 abc abc abc abc abc abc abc c", true, 4.8, "000 abc abc abc abc abc abc abc c"},
		{"option off", nil, "000 abc abc abc cccccccc", false, 1, "000 abc abc abc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			char := face
			if tc.items != nil {
				char = face * 83 / (10 * 600.0 / 72)
			}
			width := float64(len(tc.words))*char - tc.over
			text := tc.words
			if !tc.last {
				text += tail
			}
			d := doc{
				styles: `<style:style style:name="J" style:family="paragraph"><style:paragraph-properties fo:text-align="justify" ` +
					`fo:margin-right="` + strconv.FormatFloat(481.8898-width, 'f', 4, 64) + `pt"/>` +
					`<style:text-properties style:font-name="Liberation Mono" fo:font-size="10pt"/></style:style>`,
				body: `<text:p text:style-name="J">` + text + `</text:p>`,
			}
			res := convertDoc(t, withSettings(d.flat(), tc.items), office.Options{})
			ls := lines(res.Pages[0])
			if len(ls) == 0 || strings.Join(strings.Fields(ls[0].text), " ") != tc.first {
				t.Errorf("lines = %+v, want the first %q", ls, tc.first)
			}
		})
	}
}

// TestConvert_MsWordCompTrailingBlanks takes the decorations off the
// spaces that end a line of a paragraph that is not justified, under
// MsWordCompTrailingBlanks: one space keeps the decorations it shares
// with the letter before it, and a line of spaces alone keeps them under
// two, one when end-aligned, under MsWordUlTrailSpace; without it such a
// line keeps them under one.
func TestConvert_MsWordCompTrailingBlanks(t *testing.T) {
	const auto = `<style:style style:name="U" style:family="text"><style:text-properties style:text-underline-style="solid"/></style:style>` +
		`<style:style style:name="S" style:family="text"><style:text-properties style:text-line-through-style="solid"/></style:style>` +
		`<style:style style:name="L" style:family="paragraph"><style:paragraph-properties fo:text-align="start"/></style:style>` +
		`<style:style style:name="C" style:family="paragraph"><style:paragraph-properties fo:text-align="center"/></style:style>` +
		`<style:style style:name="E" style:family="paragraph"><style:paragraph-properties fo:text-align="end"/></style:style>` +
		`<style:style style:name="J" style:family="paragraph"><style:paragraph-properties fo:text-align="justify"/></style:style>`
	spaces := `<text:s text:c="5"/>`
	cases := []struct {
		name         string
		comp, ul     bool
		para, inline string
		want         string
	}{
		{"after a word", true, true, "L", `abc <text:span text:style-name="U">` + spaces + `</text:span>`, "abc      "},
		{"line-through", true, true, "L", `abc <text:span text:style-name="S">` + spaces + `</text:span>`, "abc      "},
		{"same run", true, true, "L", `<text:span text:style-name="U">abc` + spaces + `</text:span>`, "ABC_    "},
		{"same run without the option", true, false, "L", `<text:span text:style-name="U">abc` + spaces + `</text:span>`, "ABC     "},
		{"before a line break", true, true, "C", `abc<text:span text:style-name="U">` + spaces + `</text:span><text:line-break/>def`, "abc     def"},
		{"spaces alone", true, true, "L", `<text:span text:style-name="U">` + spaces + `</text:span>`, "__   "},
		{"spaces alone, end-aligned", true, true, "E", `<text:span text:style-name="U">` + spaces + `</text:span>`, "_    "},
		{"spaces alone without the option", true, false, "C", `<text:span text:style-name="U">` + spaces + `</text:span>`, "_    "},
		{"followed by a word", true, true, "L", `abc<text:span text:style-name="U">` + spaces + `</text:span>def`, "abc_____def"},
		{"justified", true, true, "J", `abc<text:span text:style-name="U">` + spaces + `</text:span>`, "abc_____"},
		{"setting off", false, false, "L", `abc<text:span text:style-name="U">` + spaces + `</text:span>`, "abc_____"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestBuilder(t, doc{contentAuto: auto, body: `<text:p text:style-name="` + tc.para + `">` + tc.inline + `</text:p>`})
			b.compTrailingBlanks, b.ulTrailSpace = tc.comp, tc.ul
			root, _ := b.document(odfBody(b))
			var sb strings.Builder
			walkNodes(root, func(n *layout.Node) {
				if n.Kind != layout.Text {
					return
				}
				for _, r := range n.Text {
					switch {
					case n.Style.TextDecoration == 0:
						sb.WriteRune(r)
					case r == ' ':
						sb.WriteByte('_')
					default:
						sb.WriteRune(unicode.ToUpper(r))
					}
				}
			})
			if got := sb.String(); got != tc.want {
				t.Errorf("decorated text = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestConvert_TrailingSpaceUnderlineInLine draws the underline of a
// justified line's trailing spaces up to the line box's end, as Writer
// draws none past it, under MsWordCompTrailingBlanks or not.
func TestConvert_TrailingSpaceUnderlineInLine(t *testing.T) {
	const width = 481.8898
	for _, on := range []bool{true, false} {
		t.Run(strconv.FormatBool(on), func(t *testing.T) {
			items := configItem("MsWordCompTrailingBlanks", on) + configItem("MsWordUlTrailSpace", on)
			d := doc{
				contentAuto: `<style:style style:name="U" style:family="text"><style:text-properties style:text-underline-style="solid"/></style:style>` +
					`<style:style style:name="J" style:family="paragraph"><style:paragraph-properties fo:text-align="justify"/></style:style>`,
				body: `<text:p text:style-name="J">abc<text:span text:style-name="U"><text:s text:c="1000"/></text:span></text:p>`,
			}
			res := convertDoc(t, withSettings(d.flat(), &items), office.Options{})
			pg := res.Pages[0]
			ls := lines(pg)
			if len(ls) == 0 {
				t.Fatal("no line")
			}
			right := ls[0].x + width
			n := 0
			for _, p := range paths(pg) {
				if p.Fill == nil {
					continue
				}
				x0, x1, y0, y1 := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
				for _, op := range p.Ops {
					if op.Kind != typeset.MoveTo && op.Kind != typeset.LineTo {
						continue
					}
					x0, x1, y0, y1 = min(x0, op.P[0].X), max(x1, op.P[0].X), min(y0, op.P[0].Y), max(y1, op.P[0].Y)
				}
				if y1-y0 > 2 {
					continue
				}
				n++
				if x1 > right+0.01 {
					t.Errorf("underline %.2f to %.2f, past the line's end %.2f", x0, x1, right)
				}
			}
			if n == 0 {
				t.Error("no underline")
			}
		})
	}
}

// TestConvert_PrinterMetrics lays out a 10-point Liberation Sans run at
// 0.996 of its advances, 83 pixels of a 600 dpi printer for 83.33, when
// the document's compatibility options leave PrinterIndependentLayout out
// or state it low-resolution or disabled, and at its advances under no
// options, high-resolution, or a text scale.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.15.0, a 40-letter word
//     in 10-point Liberation Sans breaks at 40 advances times 0.996 under
//     options that leave PrinterIndependentLayout out or state it
//     low-resolution or disabled, at 40 advances under no options or
//     high-resolution.
func TestConvert_PrinterMetrics(t *testing.T) {
	const adv = 1139.0 / 2048 * 10 // the advance of n in Liberation Sans at 10 points
	item := func(v string) string {
		return `<config:config-item config:name="PrinterIndependentLayout" config:type="string">` + v + `</config:config-item>`
	}
	other := configItem("PrintTables", true)
	high, low, disabled := item("high-resolution"), item("low-resolution"), item("disabled")
	cases := []struct {
		name  string
		items *string
		scale string
		want  float64
	}{
		{"no settings", nil, "100%", adv},
		{"high-resolution", &high, "100%", adv},
		{"left out", &other, "100%", adv * 83 / (10 * 600.0 / 72)},
		{"low-resolution", &low, "100%", adv * 83 / (10 * 600.0 / 72)},
		{"disabled", &disabled, "100%", adv * 83 / (10 * 600.0 / 72)},
		{"text scale", &other, "80%", adv * 0.8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := doc{
				contentAuto: `<style:style style:name="T" style:family="text"><style:text-properties fo:font-family="'Liberation Sans'" fo:font-size="10pt" style:text-scale="` + tc.scale + `" style:letter-kerning="false"/></style:style>`,
				body:        `<text:p><text:span text:style-name="T">nnnnnnnnnnn</text:span></text:p>`,
			}
			res := convertDoc(t, withSettings(d.flat(), tc.items), office.Options{})
			var got []float64
			var walk func([]typeset.Fragment)
			walk = func(frags []typeset.Fragment) {
				for _, f := range frags {
					switch v := f.(type) {
					case *typeset.Text:
						if len(v.Glyphs) == 11 {
							hs := v.HScale
							if hs == 0 {
								hs = 1
							}
							got = append(got, (v.Glyphs[10].X-v.Glyphs[0].X)*hs/10)
						}
					case *typeset.Group:
						walk(v.Content)
					}
				}
			}
			walk(res.Pages[0].Content)
			if len(got) != 1 || !near(got[0], tc.want, 1e-6) {
				t.Errorf("advances = %v, want [%.6f]", got, tc.want)
			}
		})
	}
}
