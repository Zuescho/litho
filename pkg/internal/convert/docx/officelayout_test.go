package docx

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

func TestSetWritingMode_TurnsCellsAndTextBoxes(t *testing.T) {
	t.Parallel()
	for dir, want := range map[string]css.WritingMode{"btLr": css.SidewaysLR, "tbRl": css.VerticalRL, "vert": css.SidewaysRL, "tbLrV": css.VerticalLR, "lrTb": css.HorizontalTB, "": css.HorizontalTB} {
		st := css.Initial()
		setWritingMode(st, dir)
		if st.WritingMode != want {
			t.Errorf("%q: writing mode %v, want %v", dir, st.WritingMode, want)
		}
	}
	body := `<w:tbl><w:tr><w:tc><w:tcPr><w:textDirection w:val="btLr"/></w:tcPr><w:p><w:r><w:t>up</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:textDirection w:val="tbRlV"/></w:tcPr><w:p><w:r><w:t>down</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:textDirection w:val="lrTbV"/></w:tcPr><w:p><w:r><w:t>across</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:textDirection w:val="tbLrV"/></w:tcPr><w:p><w:r><w:t>down, lines left to right</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>flat</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:tcPr><w:textDirection w:val="tbRl"/></w:tcPr><w:p><w:r><w:t>down, all turned</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	b := build(t, body, nil)
	cells := role(b.root, "TD")
	if len(cells) != 6 {
		t.Fatalf("%d cells, want 6", len(cells))
	}
	for i, want := range []css.WritingMode{css.SidewaysLR, css.VerticalRL, css.HorizontalTB, css.VerticalLR, css.HorizontalTB, css.SidewaysRL} {
		if cells[i].Style.WritingMode != want {
			t.Errorf("cell %d writing mode %v, want %v", i, cells[i].Style.WritingMode, want)
		}
	}
	approximated := 0
	for _, w := range b.d.warnings {
		if w.Effect == warn.Approximated && (strings.Contains(w.Message, "text direction lrTbV") || strings.Contains(w.Message, "lines from left to right")) {
			approximated++
		}
	}
	if approximated != 1 {
		t.Errorf("warnings %v, want the upright East Asian characters of lrTbV approximated alone: tbLrV stacks its lines left to right", b.d.warnings)
	}
	n := &layout.Node{Kind: layout.Element, Style: css.Initial()}
	b.d.turn(n, "btLr")
	b.d.turn(nil, "btLr")
	if n.Style.WritingMode != css.SidewaysLR {
		t.Errorf("text box writing mode %v, want sideways-lr", n.Style.WritingMode)
	}
}

func TestSetFrameWrap_MapsTheWrapElements(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		wrap, text string
		want       css.FrameWrap
	}{
		{"wrapSquare", "bothSides", css.FrameWrapParallel},
		{"wrapTight", "", css.FrameWrapParallel},
		{"wrapThrough", "left", css.FrameWrapLeft},
		{"wrapSquare", "right", css.FrameWrapRight},
		{"wrapSquare", "largest", css.FrameWrapLargest},
		{"wrapTopAndBottom", "", css.FrameWrapNone},
		{"wrapNone", "", css.FrameWrapThrough},
	} {
		st := css.Initial()
		setFrameWrap(st, tc.wrap, tc.text)
		if st.FrameWrap != tc.want {
			t.Errorf("%s %q: wrap %v, want %v", tc.wrap, tc.text, st.FrameWrap, tc.want)
		}
	}
	body := `<w:p><w:r><w:drawing><wp:anchor behindDoc="0" distT="12700" distR="25400" distB="38100" distL="50800">` +
		`<wp:positionH relativeFrom="page"><wp:posOffset>381000</wp:posOffset></wp:positionH><wp:positionV relativeFrom="page"><wp:posOffset>508000</wp:posOffset></wp:positionV>` +
		`<wp:extent cx="1270000" cy="635000"/><wp:wrapNone/><wp:docPr id="2" name="q"/>` + graphic("") + `</wp:anchor></w:drawing></w:r><w:r><w:t>text</w:t></w:r></w:p>`
	b := build(t, body, map[string]string{"word/media/a.png": pngData(t, 4, 2)})
	pics := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(pics) != 1 {
		t.Fatalf("%d pictures", len(pics))
	}
	if st := pics[0].Style; !st.PageAnchor || st.FrameWrap != css.FrameWrapThrough || st.WrapGap != [4]float64{1, 2, 3, 4} {
		t.Errorf("page anchor %v wrap %v gap %v, want true, through, [1 2 3 4]", st.PageAnchor, st.FrameWrap, st.WrapGap)
	}
}

func TestSetChain_LinksTextBoxes(t *testing.T) {
	t.Parallel()
	box := func(txbx string) string {
		return `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="4" name="t"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:wsp><wps:spPr><a:prstGeom prst="rect"/><a:ln w="12700"><a:solidFill><a:srgbClr val="0000FF"/></a:solidFill></a:ln></wps:spPr>` + txbx + `<wps:bodyPr/></wps:wsp>` +
			`</a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	}
	body := box(`<wps:txbx id="3"><w:txbxContent><w:p><w:r><w:t>chained</w:t></w:r></w:p></w:txbxContent></wps:txbx>`) +
		box(`<wps:linkedTxbx id="3" seq="1"/>`) +
		box(`<wps:txbx><w:txbxContent><w:p><w:r><w:t>alone</w:t></w:r></w:p></w:txbxContent></wps:txbx>`)
	b := build(t, body, nil)
	boxes := find(b.root, func(n *layout.Node) bool { return n.Style.Display == css.InlineBlock && n.Kind == layout.Element })
	if len(boxes) != 3 {
		t.Fatalf("%d text boxes, want 3", len(boxes))
	}
	for i, want := range []struct {
		chain string
		index int
		kids  bool
		text  string
	}{{"3", 0, true, "chained"}, {"3", 1, false, ""}, {"", 0, true, "alone"}} {
		st := boxes[i].Style
		if st.Chain != want.chain || st.ChainIndex != want.index || (len(boxes[i].Children) > 0) != want.kids || textOf(boxes[i]) != want.text {
			t.Errorf("box %d: chain %q index %d text %q, want %q %d %q", i, st.Chain, st.ChainIndex, textOf(boxes[i]), want.chain, want.index, want.text)
		}
		if !st.StrokeBorders {
			t.Errorf("box %d: borders not stroked", i)
		}
		if want.chain != "" && (st.Height.Kind != css.Points || st.Height.Value != 50) {
			t.Errorf("box %d: height %v, want 50pt", i, st.Height)
		}
		if want.chain != "" && (!st.ClipOnly() || st.OverflowClipMargin.Box != css.ClipContentTopBottom || st.WordRules == 0) {
			t.Errorf("box %d: clip %v at %v, Word rules %d, want a clip at the content box and set", i, st.ClipOnly(), st.OverflowClipMargin, st.WordRules)
		}
	}
}

// TestChain_ReadOnce locks that a reader hears the story of a chain of
// linked text boxes once: each link is a Div holding the share of the
// text it shows, and no alt repeats the story.
func TestChain_ReadOnce(t *testing.T) {
	t.Parallel()
	box := func(txbx string) string {
		return `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="4" name="t"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:wsp><wps:spPr><a:prstGeom prst="rect"/></wps:spPr>` + txbx + `<wps:bodyPr/></wps:wsp>` +
			`</a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	}
	var paras strings.Builder
	for i := range 4 {
		fmt.Fprintf(&paras, `<w:p><w:r><w:t>line%d</w:t></w:r></w:p>`, i)
	}
	d := convertBytes(t, docx(t, box(`<wps:txbx id="3"><w:txbxContent>`+paras.String()+`</w:txbxContent></wps:txbx>`)+box(`<wps:linkedTxbx id="3" seq="1"/>`), nil), office.Options{})
	parent := map[*typeset.StructElem]*typeset.StructElem{}
	var walk func(*typeset.StructElem)
	walk = func(e *typeset.StructElem) {
		if e.Alt != "" {
			t.Errorf("%s says %q", e.Role, e.Alt)
		}
		for _, k := range e.Kids {
			parent[k] = e
			walk(k)
		}
	}
	walk(d.Structure)
	divs := map[*typeset.StructElem]string{}
	var order []*typeset.StructElem
	var frags func([]typeset.Fragment)
	frags = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Group:
				frags(v.Content)
			case *typeset.Text:
				e := v.Parent
				for e != nil && e.Role != "Div" {
					e = parent[e]
				}
				if e == nil {
					t.Errorf("text %q outside a Div", v.GlyphText(0))
					continue
				}
				if _, ok := divs[e]; !ok {
					order = append(order, e)
				}
				for i := range v.Glyphs {
					divs[e] += v.GlyphText(i)
				}
			}
		}
	}
	for _, pg := range d.Pages {
		frags(pg.Content)
	}
	var got []string
	for _, e := range order {
		got = append(got, strings.ReplaceAll(divs[e], " ", ""))
	}
	if len(got) != 2 || got[0]+got[1] != "line0line1line2line3" || got[0] == "" || got[1] == "" {
		t.Errorf("links read %q, want the story once across two", got)
	}
}

// TestCutText_Warned reports the text the last link of a chain of linked
// text boxes, or a text box of a fixed height, has no room for, and
// nothing for boxes whose text fits.
func TestCutText_Warned(t *testing.T) {
	t.Parallel()
	box := func(txbx string) string {
		return `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="4" name="t"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:wsp><wps:spPr><a:prstGeom prst="rect"/></wps:spPr>` + txbx + `<wps:bodyPr/></wps:wsp>` +
			`</a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	}
	// anchored is a text box 200 points tall whose top lies y EMUs below
	// the page's top edge.
	anchored := func(y int, content string) string {
		return `<w:p><w:r><w:drawing><wp:anchor distT="0" distB="0" distL="0" distR="0" simplePos="0" relativeHeight="1" behindDoc="0" locked="0" layoutInCell="1" allowOverlap="1">` +
			`<wp:simplePos x="0" y="0"/><wp:positionH relativeFrom="page"><wp:posOffset>914400</wp:posOffset></wp:positionH>` +
			`<wp:positionV relativeFrom="page"><wp:posOffset>` + strconv.Itoa(y) + `</wp:posOffset></wp:positionV>` +
			`<wp:extent cx="2540000" cy="2540000"/><wp:wrapNone/><wp:docPr id="5" name="a"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
			`<wps:wsp><wps:spPr><a:prstGeom prst="rect"/></wps:spPr><wps:txbx><w:txbxContent>` + content + `</w:txbxContent></wps:txbx><wps:bodyPr/></wps:wsp>` +
			`</a:graphicData></a:graphic></wp:anchor></w:drawing></w:r></w:p>`
	}
	paras := func(n int) string {
		return strings.Repeat(`<w:p><w:r><w:t>line</w:t></w:r></w:p>`, n)
	}
	const (
		chained = "the last box of a chain of linked text boxes leaves out the text it has no room for"
		fixed   = "a text box of a fixed height leaves out the text it has no room for"
	)
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"chain cut", box(`<wps:txbx id="3"><w:txbxContent>`+paras(12)+`</w:txbxContent></wps:txbx>`) + box(`<wps:linkedTxbx id="3" seq="1"/>`), []string{chained}},
		{"chain fits", box(`<wps:txbx id="3"><w:txbxContent>`+paras(3)+`</w:txbxContent></wps:txbx>`) + box(`<wps:linkedTxbx id="3" seq="1"/>`), nil},
		{"box cut", box(`<wps:txbx><w:txbxContent>` + paras(6) + `</w:txbxContent></wps:txbx>`), []string{fixed}},
		{"box fits", box(`<wps:txbx><w:txbxContent>` + paras(1) + `</w:txbxContent></wps:txbx>`), nil},
		{"box past the page", anchored(10160000, paras(6)), []string{fixed}},
		{"box on the page", anchored(1270000, paras(6)), nil},
	} {
		d := convertBytes(t, docx(t, tc.body, nil), office.Options{})
		var got []string
		for _, w := range d.Warnings {
			if w.Code == warn.TextNotLaidOut {
				if w.Effect != warn.Omitted {
					t.Errorf("%s: %q is %v, want omitted", tc.name, w.Message, w.Effect)
				}
				got = append(got, w.Message)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: warnings %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestStrokeBorders_ParagraphsAndCells(t *testing.T) {
	t.Parallel()
	bdr := `<w:top w:val="single" w:sz="2" w:space="0" w:color="000000"/>`
	body := `<w:p><w:pPr><w:pBdr>` + bdr + `</w:pBdr></w:pPr><w:r><w:t>boxed</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblBorders>` + bdr + `</w:tblBorders></w:tblPr><w:tr><w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	b := build(t, body, nil)
	for _, n := range append(role(b.root, "P")[:1], role(b.root, "TD")...) {
		if !n.Style.StrokeBorders {
			t.Errorf("%q: borders not stroked", textOf(n))
		}
	}
}

func TestSetExactHeight_Rows(t *testing.T) {
	t.Parallel()
	row := func(rule string) string {
		return `<w:tr><w:trPr><w:trHeight w:val="340"` + rule + `/></w:trPr><w:tc><w:p><w:r><w:t>x</w:t></w:r></w:p></w:tc></w:tr>`
	}
	b := build(t, `<w:tbl><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid>`+row(` w:hRule="exact"`)+row(` w:hRule="atLeast"`)+row(``)+`</w:tbl>`, nil)
	rows := find(b.root, func(n *layout.Node) bool { return n.Style.Display == css.TableRow })
	if len(rows) != 3 {
		t.Fatalf("%d rows", len(rows))
	}
	for i, want := range []bool{true, false, false} {
		if st := rows[i].Style; st.ExactHeight != want || st.Height.Value != 17 {
			t.Errorf("row %d: exact %v height %v, want %v 17pt", i, st.ExactHeight, st.Height, want)
		}
	}
}
