package docx

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// near reports whether a length is in points and within a hundredth of
// a point of want.
func near(d css.Dimension, want float64) bool {
	return d.Kind == css.Points && math.Abs(d.Value-want) < 0.01
}

func TestVML_Shapes(t *testing.T) {
	t.Parallel()
	pict := func(s string) string {
		return `<w:p><w:r><w:pict>` + s + `</w:pict></w:r><w:r><w:t>text</w:t></w:r></w:p>`
	}
	group := `<v:group style="width:200pt;height:100pt" coordorigin="100,0" coordsize="2000,1000">` +
		`<v:rect style="position:absolute;left:600;top:500;width:1000;height:500" fillcolor="#396" stroked="f"><v:fill opacity="32768f"/></v:rect>` +
		`<v:shape style="position:absolute;left:100;top:0;width:500;height:500" type="#_x0000_t202" filled="f"><v:textbox inset="0,0,0,0"><w:txbxContent><w:p><w:r><w:t>grouped</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape>` +
		`</v:group>`
	shapetype := `<v:shapetype id="_x0000_t202" coordsize="21600,21600" o:spt="202" path="m,l,21600r21600,l21600,xe"/>`
	floating := `<v:oval style="position:absolute;margin-left:10pt;margin-top:20pt;width:30pt;height:40pt;z-index:-1"/>`
	square := `<v:roundrect style="position:absolute;margin-left:0;margin-top:0;width:30pt;height:40pt;mso-position-horizontal:right"><w10:wrap type="square"/></v:roundrect>`
	hidden := `<v:rect style="width:30pt;height:40pt;visibility:hidden"><v:textbox><w:txbxContent><w:p><w:r><w:t>HIDDEN</w:t></w:r></w:p></w:txbxContent></v:textbox></v:rect>`
	custom := `<v:shape style="position:absolute;margin-left:0;margin-top:300pt;width:30pt;height:40pt" path="m,l,21600r21600,l21600,xe"/>` +
		`<v:shape style="width:30pt;height:40pt" path="m,l,21600r21600,l21600,xe"/>`
	b := build(t, pict(shapetype+group)+pict(floating)+pict(square)+pict(hidden)+pict(custom), nil)
	paras := b.root.Children[0].Children
	g := paras[0].Children[0]
	if !near(g.Style.Width, 200) || !near(g.Style.Height, 100) || len(g.Children) != 2 {
		t.Fatalf("group %v x %v with %d shapes", g.Style.Width, g.Style.Height, len(g.Children))
	}
	rect, box := g.Children[0], g.Children[1]
	if rect.Kind != layout.Replaced || !near(rect.Style.Left, 50) || !near(rect.Style.Top, 50) || !near(rect.Style.Width, 100) || !near(rect.Style.Height, 50) || rect.Style.Position != css.Absolute {
		t.Errorf("rectangle at %v, %v, %v x %v", rect.Style.Left, rect.Style.Top, rect.Style.Width, rect.Style.Height)
	}
	if frags := rect.Picture.Vector(t.Context(), typeset.Rect{Width: 100, Height: 50}); len(frags) != 1 {
		t.Errorf("rectangle paints %d fragments", len(frags))
	}
	if !near(box.Style.Left, 0) || !near(box.Style.Width, 50) || box.Style.Display != css.Block || textOf(box) != "grouped" || box.Style.Padding[css.Left] != css.Pts(0) {
		t.Errorf("text box at %v, %v wide, display %v, text %q", box.Style.Left, box.Style.Width, box.Style.Display, textOf(box))
	}
	oval := paras[1].Children[0]
	if oval.Style.Position != css.Absolute || !near(oval.Style.Left, 10) || !near(oval.Style.Top, 20) || oval.Style.ZIndex.Level != -1 || paras[1].Style.Position != css.Relative {
		t.Errorf("oval position %v at %v, %v z %v", oval.Style.Position, oval.Style.Left, oval.Style.Top, oval.Style.ZIndex)
	}
	if rr := paras[2].Children[0].Style; rr.Float == css.FloatNone || !rr.WordAnchor.Set || !near(css.Pts(rr.WordAnchor.X), 468-30) {
		t.Errorf("square-wrapped shape floats %v at %+v", rr.Float, rr.WordAnchor)
	}
	// Both shapes of their own path (ECMA-376 Part 4, 14.1.2.19 path) are
	// drawn: the floating one placed, the other in the line.
	if kids := paras[4].Children; len(kids) != 3 || kids[0].Style.Position != css.Absolute || kids[1].Kind != layout.Replaced || !near(kids[1].Style.Height, 40) {
		t.Errorf("custom shapes: %d boxes", len(kids)-1)
	} else if frags := kids[1].Picture.Vector(t.Context(), typeset.Rect{Width: 30, Height: 40}); len(frags) == 0 {
		t.Error("a shape of its own path paints nothing")
	}
	if len(b.d.warnings) > 0 {
		t.Errorf("warnings %+v", b.d.warnings)
	}
	if contains(textOf(b.root), "HIDDEN") {
		t.Error("a hidden shape is drawn")
	}
}

// TestVMLShapeStyle locks the fill and stroke of a VML shape, which takes
// what it leaves unsaid from its shape type (ECMA-376 Part 4, 14.1.2.20).
func TestVMLShapeStyle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		xml, typ     string
		fill, stroke bool
		width        float64
	}{
		{"defaults", `<v:rect/>`, "", true, true, 0.75},
		{"none", `<v:rect filled="f" stroked="false"/>`, "", false, false, 0},
		{"children off", `<v:rect><v:fill on="f"/><v:stroke on="f"/></v:rect>`, "", false, false, 0.75},
		{"weight", `<v:rect strokeweight="2pt" strokecolor="red"/>`, "", true, true, 2},
		{"type off", `<v:shape/>`, `<v:shapetype filled="f" stroked="f"/>`, false, false, 0},
		{"shape over type", `<v:shape filled="t"/>`, `<v:shapetype filled="f" strokeweight="3pt"/>`, true, true, 3},
		{"type child", `<v:shape/>`, `<v:shapetype><v:stroke on="f"/></v:shapetype>`, true, false, 0},
	} {
		root, err := ooxml.Parse(t.Context(), []byte(`<w:pict `+nsDecl+`>`+tc.xml+tc.typ+`</w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		var typ *ooxml.Element
		if tc.typ != "" {
			typ = root.Kids()[1]
		}
		ss := vmlShapeStyle(root.Kids()[0], typ)
		if (ss.Fill != nil) != tc.fill || (ss.Line != nil) != tc.stroke || (tc.stroke && ss.LineWidth != tc.width) {
			t.Errorf("%s: fill %v stroke %v width %v", tc.name, ss.Fill, ss.Line, ss.LineWidth)
		}
	}
}

func TestVMLFlow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ style, want string }{
		{"", ""},
		{"layout-flow:vertical", "tbRl"},
		{"layout-flow:vertical;mso-layout-flow-alt:bottom-to-top", "btLr"},
		{"layout-flow:vertical-ideographic", "tbRl"},
	} {
		if got := vmlFlow(ooxml.ParseVMLStyle(tc.style)); got != tc.want {
			t.Errorf("vmlFlow(%q) = %q, want %q", tc.style, got, tc.want)
		}
	}
}

// TestVML_PictureAlt locks what a reader hears of a VML picture: its
// shape's alt, else its image's o:title.
//
// # Corpus evidence
//
//   - litho/docx: shapes-vml's picture titled "vml picture" in o:title was
//     a Figure without a description.
func TestVML_PictureAlt(t *testing.T) {
	t.Parallel()
	pic := func(shapeAttrs, title string) string {
		return `<w:p><w:r><w:pict><v:shape style="width:30pt;height:20pt"` + shapeAttrs + `><v:imagedata r:id="rIda" o:title="` + title + `"/></v:shape></w:pict></w:r></w:p>`
	}
	b := build(t, pic(` alt="The alt"`, "The title")+pic("", "The title"), map[string]string{"word/media/a.png": pngData(t, 4, 4)})
	var got []string
	for _, n := range find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced }) {
		got = append(got, n.Role+":"+n.Alt)
	}
	if len(got) != 2 || got[0] != "Figure:The alt" || got[1] != "Figure:The title" {
		t.Errorf("pictures %q", got)
	}
}

// TestVML_RotatedTextBox locks that a turned VML text box turns with its
// text, laid out left to right whatever its layout-flow, and that an
// unturned one keeps its flow.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/TextFrameRotation.docx prints the text
//     of its text box turned by rotation:-90 and of layout-flow vertical
//     bottom-to-top reading from the bottom up, as a left-to-right line
//     turned a quarter counter-clockwise.
func TestVML_RotatedTextBox(t *testing.T) {
	t.Parallel()
	box := func(rot string) string {
		return `<w:p><w:r><w:pict><v:rect style="position:absolute;margin-left:0;margin-top:0;width:200pt;height:40pt` + rot + `">` +
			`<v:textbox style="layout-flow:vertical;mso-layout-flow-alt:bottom-to-top"><w:txbxContent><w:p><w:r><w:t>turned</w:t></w:r></w:p></w:txbxContent></v:textbox></v:rect></w:pict></w:r></w:p>`
	}
	b := build(t, box(";rotation:-90")+box(""), nil)
	paras := b.root.Children[0].Children
	turned, flat := paras[0].Children[0], paras[1].Children[0]
	if tr := turned.Style.Transform; len(tr) != 1 || tr[0].Kind != css.TransformRotate || !near(css.Pts(tr[0].V[0]*180/math.Pi), -90) {
		t.Errorf("turned box transform %+v, want one rotation of -90 degrees", tr)
	}
	if turned.Style.WritingMode != (css.Style{}).WritingMode {
		t.Errorf("turned box writing mode %v, want horizontal", turned.Style.WritingMode)
	}
	if flat.Style.WritingMode == (css.Style{}).WritingMode || len(flat.Style.Transform) != 0 {
		t.Errorf("unturned box writing mode %v, transform %+v, want its vertical flow and no turn", flat.Style.WritingMode, flat.Style.Transform)
	}
}

// TestVML_LineFromItsEndPoints places a line positioned in the text at
// the nearer of its end points (ECMA-376 Part 4, 14.1.2.12 from and to),
// its box as large as the distance between them.
func TestVML_LineFromItsEndPoints(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:pict><v:line style="position:absolute;margin-left:10pt" from="330pt,56pt" to="420pt,6pt" strokecolor="red"/></w:pict></w:r><w:r><w:t>x</w:t></w:r></w:p>`
	lines := find(build(t, body, nil).root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(lines) != 1 {
		t.Fatalf("%d lines", len(lines))
	}
	st := lines[0].Style
	if !near(st.Left, 340) || !near(st.Top, 6) || !near(st.Width, 90) || !near(st.Height, 50) {
		t.Errorf("line at %v, %v, %v by %v; want 340, 6, 90 by 50", st.Left, st.Top, st.Width, st.Height)
	}
}

// TestVMLGeometry_OwnPathOverType draws a v:shape of a path of its own by
// that path whatever preset its o:spt maps to, and one of no path of its
// own by its type's preset.
func TestVMLGeometry_OwnPathOverType(t *testing.T) {
	t.Parallel()
	d := &document{vmlTypes: map[string]int{}}
	for _, tc := range []struct{ xml, want string }{
		{`<v:shape o:spt="100" path="ar,0,10,10,0,0,10,10e"/>`, ""},
		{`<v:shape o:spt="100"><v:path v="m,l10,10e"/></v:shape>`, ""},
		{`<v:shape o:spt="100"/>`, "pie"},
	} {
		root, err := ooxml.Parse(t.Context(), []byte(`<w:pict `+nsDecl+`>`+tc.xml+`</w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.vmlGeometry(root.Kids()[0]); got != tc.want {
			t.Errorf("%s: geometry %q, want %q", tc.xml, got, tc.want)
		}
	}
}

// TestVML_ArcSize rounds a v:roundrect's corners by its arcsize, a
// fraction of its shorter side (Part 4, 14.1.2.17), 0.2 when absent, as
// the roundRect preset's adj in 1/100,000 of that side.
func TestVML_ArcSize(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		attr string
		want float64
	}{{``, 20000}, {` arcsize="2637f"`, 2637.0 / 65536 * 100000}, {` arcsize="10%"`, 10000}, {` arcsize="0.1"`, 10000}, {` arcsize="50%"`, 50000}, {` arcsize="16384f"`, 25000}, {` arcsize="0.9"`, 50000}} {
		root, err := ooxml.Parse(t.Context(), []byte(`<w:pict `+nsDecl+`><v:roundrect`+tc.attr+`/></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := arcSize(root.Kids()[0]); math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("%q: adj %v, want %v", tc.attr, got, tc.want)
		}
	}
}

// TestVML_RelativeSize sizes a VML shape whose style gives a percentage of
// an area, in tenths of a percent, as that share of the area: the page
// when it names none (MS-OI29500, 2.1.1394), in a header as in the body.
func TestVML_RelativeSize(t *testing.T) {
	t.Parallel()
	rect := `<w:p><w:r><w:pict><v:rect style="position:absolute;width:100pt;height:50pt;mso-width-percent:500;mso-height-percent:250;mso-height-relative:margin"/></w:pict></w:r></w:p>`
	// The default page is Letter, 612 by 792 points, with 72-point margins.
	b := build(t, rect, nil)
	shapes := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(shapes) != 1 || !near(shapes[0].Style.Width, 306) || !near(shapes[0].Style.Height, 162) {
		t.Fatalf("body shape %d, want 306 by 162 points", len(shapes))
	}
	b = build(t, `<w:p/><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/></w:sectPr>`, map[string]string{
		"word/header1.xml": `<w:hdr ` + nsDecl + `>` + rect + `</w:hdr>`,
	})
	p := b.d.newPages(b.secs)
	n, _ := p.content(b.secs[0], b.secs[0].headers["default"], &fieldValues{})
	shapes = find(n, func(n *layout.Node) bool { return n.Kind == layout.Replaced })
	if len(shapes) != 1 || !near(shapes[0].Style.Width, 306) || !near(shapes[0].Style.Height, 162) {
		t.Errorf("header shape %d, want 306 by 162 points", len(shapes))
	}
}

// TestVML_TurnedGroup turns a group by its rotation and flips, and aligns
// a shape turned by a quarter by its turned box: a 100 by 200 point group
// of rotation 90 aligned right on the page sits with its centre 100
// points left of the page's right edge (see alignTurned).
func TestVML_TurnedGroup(t *testing.T) {
	t.Parallel()
	group := `<w:p><w:r><w:pict><v:group style="position:absolute;margin-left:0;margin-top:0;width:100pt;height:200pt;rotation:90;flip:x y;mso-position-horizontal:right;mso-position-horizontal-relative:page;mso-position-vertical:top;mso-position-vertical-relative:page" coordsize="1000,2000">` +
		`<v:rect style="position:absolute;left:0;top:0;width:1000;height:1000" fillcolor="red" stroked="f"/></v:group></w:pict></w:r></w:p>`
	b := build(t, group, nil)
	gs := find(b.root, func(n *layout.Node) bool {
		return n.Style != nil && near(n.Style.Width, 100) && near(n.Style.Height, 200)
	})
	if len(gs) != 1 {
		t.Fatalf("%d groups", len(gs))
	}
	st := gs[0].Style
	if len(st.Transform) != 2 || st.Transform[0].Kind != css.TransformRotate || st.Transform[1].Kind != css.TransformScale || st.Transform[1].V[0] != -1 || st.Transform[1].V[1] != -1 {
		t.Errorf("transform %+v, want a quarter turn and both flips", st.Transform)
	}
	if !near(st.Margin[css.Left], 50) || !near(st.Margin[css.Top], -50) {
		t.Errorf("margins %v, %v, want 50 and -50: the turned box is 200 wide and 100 tall", st.Margin[css.Left], st.Margin[css.Top])
	}
}

// TestVML_TextBoxShapes draws an oval text box's oval behind its text,
// and keeps the height of a box of vertical text that fits its text,
// along which its lines run.
func TestVML_TextBoxShapes(t *testing.T) {
	t.Parallel()
	oval := `<w:p><w:r><w:pict><v:oval style="width:100pt;height:60pt" fillcolor="blue"><v:textbox><w:txbxContent><w:p><w:r><w:t>round</w:t></w:r></w:p></w:txbxContent></v:textbox></v:oval></w:pict></w:r></w:p>`
	vertical := `<w:p><w:r><w:pict><v:rect style="width:40pt;height:300pt"><v:textbox style="layout-flow:vertical;mso-layout-flow-alt:bottom-to-top;mso-fit-shape-to-text:t"><w:txbxContent><w:p><w:r><w:t>date</w:t></w:r></w:p></w:txbxContent></v:textbox></v:rect></w:pict></w:r></w:p>`
	b := build(t, oval+vertical, nil)
	figs := role(b.root, "Figure")
	if len(figs) != 2 {
		t.Fatalf("%d text boxes", len(figs))
	}
	shapes := find(figs[0], func(n *layout.Node) bool { return n.Kind == layout.Replaced && n.Picture != nil })
	if len(shapes) != 1 {
		t.Errorf("the oval text box draws %d shapes behind its text, want its oval", len(shapes))
	}
	if st := figs[1].Style; !near(st.Height, 300) || st.WritingMode != css.SidewaysLR {
		t.Errorf("vertical fitted box height %v, writing mode %v, want 300 points, sideways", st.Height, st.WritingMode)
	}
}

// TestVMLStroke reads a v:stroke's dash style, named or custom, its
// arrowheads and their sizes, its cap and join (ECMA-376 Part 4,
// 19.1.2.21) as the DrawingML line properties they stand for.
func TestVMLStroke(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, xml  string
		dash       string
		cust       []float64
		head, tail shape.Arrowhead
		cap        typeset.LineCap
		join       typeset.LineJoin
	}{
		{name: "plain", xml: `<v:stroke/>`},
		{name: "solid", xml: `<v:stroke dashstyle="solid"/>`},
		{name: "named", xml: `<v:stroke dashstyle="longDashDot"/>`, dash: "lgDashDot"},
		{name: "short", xml: `<v:stroke dashstyle="shortdot"/>`, dash: "sysDot"},
		{name: "custom", xml: `<v:stroke dashstyle="3 1"/>`, cust: []float64{3, 1}},
		{name: "odd custom", xml: `<v:stroke dashstyle="2"/>`, cust: []float64{2, 2}},
		{name: "arrows", xml: `<v:stroke startarrow="oval" endarrow="block" endarrowwidth="narrow" endarrowlength="long"/>`,
			head: shape.Arrowhead{Kind: shape.ArrowOval}, tail: shape.Arrowhead{Kind: shape.ArrowTriangle, Width: shape.ArrowSmall, Length: shape.ArrowLarge}},
		{name: "classic open", xml: `<v:stroke startarrow="classic" startarrowwidth="wide" endarrow="open"/>`,
			head: shape.Arrowhead{Kind: shape.ArrowStealth, Width: shape.ArrowLarge}, tail: shape.Arrowhead{Kind: shape.ArrowOpen}},
		{name: "cap join", xml: `<v:stroke endcap="round" joinstyle="bevel"/>`, cap: typeset.RoundCap, join: typeset.BevelJoin},
	} {
		root, err := ooxml.Parse(t.Context(), []byte(`<w:pict `+nsDecl+`><v:line>`+tc.xml+`</v:line></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		ss := vmlShapeStyle(root.Kids()[0], nil)
		if ss.Dash != tc.dash || fmt.Sprint(ss.CustDash) != fmt.Sprint(tc.cust) || ss.Head != tc.head || ss.Tail != tc.tail || ss.Cap != tc.cap || ss.Join != tc.join {
			t.Errorf("%s: dash %q %v head %+v tail %+v cap %v join %v", tc.name, ss.Dash, ss.CustDash, ss.Head, ss.Tail, ss.Cap, ss.Join)
		}
	}
}

// TestVMLGradient_Colors checks that a VML gradient's colors list replaces
// its two ends, each stop at one less its position, stops that share a
// position kept in their order along the gradient, entries that do not
// read left out, that a list of fewer than two stops leaves the ends, and
// that a focus puts color2 at its place between the fill colour's ends.
func TestVMLGradient_Colors(t *testing.T) {
	t.Parallel()
	purple := typeset.Color{R: 0x94 / 255.0, B: 0xed / 255.0, A: 0.5}
	for _, tc := range []struct {
		name, attrs string
		want        []typeset.ColorStop
	}{
		{"ends", `color2="red"`, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
		{"list", `colors="0 #0000ff;32768f yellow;1 red"`, []typeset.ColorStop{
			{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 0.5, Color: typeset.Color{R: 1, G: 1, A: 0.5}}, {Offset: 1, Color: typeset.Color{B: 1, A: 0.5}},
		}},
		{"hard edge", `colors="0 red;.5 red;.5 #0000ff;1 #0000ff"`, []typeset.ColorStop{
			{Offset: 0, Color: typeset.Color{B: 1, A: 0.5}}, {Offset: 0.5, Color: typeset.Color{B: 1, A: 0.5}}, {Offset: 0.5, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: typeset.Color{R: 1, A: 0.5}},
		}},
		{"unreadable entries", `color2="red" colors="x red;0 nocolor;1"`, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
		{"focus 100%", `color2="red" focus="100%"`, []typeset.ColorStop{{Offset: 0, Color: purple}, {Offset: 1, Color: typeset.Color{R: 1, A: 0.5}}}},
		{"focus 50%", `color2="red" focus="50%"`, []typeset.ColorStop{{Offset: 0, Color: purple}, {Offset: 0.5, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
		{"negative focus", `color2="red" focus="-50%"`, []typeset.ColorStop{{Offset: 0, Color: typeset.Color{R: 1, A: 0.5}}, {Offset: 1, Color: purple}}},
	} {
		root, err := ooxml.Parse(t.Context(), []byte(`<w:pict `+nsDecl+`><v:fill type="gradient" `+tc.attrs+`/></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		g := vmlGradient(root.Kids()[0], css.Color{R: 0x94 / 255.0, B: 0xed / 255.0, A: 0.5})
		if g == nil || !slices.Equal(g.Stops, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, g, tc.want)
		}
	}
}

// vmlPaths returns the filled and stroked paths of the first page of doc,
// with the box of their points.
func vmlPaths(doc *typeset.Document) (paths []*typeset.Path, boxes [][4]float64) {
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				if x0, y0, x1, y1, ok := opsBounds(v.Ops); ok {
					paths, boxes = append(paths, v), append(boxes, [4]float64{x0, y0, x1, y1})
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(doc.Pages[0].Content)
	return paths, boxes
}

// TestVMLPictureFill reads a frame or tile fill naming a picture as a
// picture fill faded to the fill's opacity, and no other fill as one.
func TestVMLPictureFill(t *testing.T) {
	t.Parallel()
	red := css.Color{R: 1, A: 0.5}
	for _, tc := range []struct {
		attrs string
		want  *ooxml.BlipFill
	}{
		{`type="frame" r:id="rIda"`, &ooxml.BlipFill{Embed: "rIda", ScaleX: 1, ScaleY: 1, Fade: 0.5, Under: red}},
		{`type="tile" o:relid="rIdb"`, &ooxml.BlipFill{Embed: "rIdb", Tile: true, ScaleX: 1, ScaleY: 1, Fade: 0.5, Under: red}},
		{`type="frame"`, nil},
		{`type="gradient" r:id="rIda"`, nil},
	} {
		root, err := ooxml.Parse(t.Context(), []byte(`<w:pict `+nsDecl+`><v:fill `+tc.attrs+`/></w:pict>`), nil)
		if err != nil {
			t.Fatal(err)
		}
		got := vmlPictureFill(root.Kids()[0], red)
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: %+v, want %+v", tc.attrs, got, tc.want)
		}
	}
}

// TestVMLPictureFill_OverColour fills a shape with its fill colour at
// the fill's opacity, then with the picture at that opacity over it.
func TestVMLPictureFill_OverColour(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:pict><v:rect style="width:120pt;height:80pt" fillcolor="#ff0000" stroked="f"><v:fill r:id="rIda" opacity="32768f" type="frame"/></v:rect></w:pict></w:r></w:p>`
	doc := convertBytes(t, docx(t, body, map[string]string{"word/media/a.png": pngData(t, 4, 4)}), office.Options{})
	var order []string
	var walk func([]typeset.Fragment, float64)
	walk = func(frags []typeset.Fragment, opacity float64) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				if c := v.Fill; c != nil && c.Color.R == 1 && c.Color.G == 0 && c.Color.B == 0 {
					if math.Abs(c.Color.A-0.5) > 1e-4 {
						t.Errorf("the colour under the picture has alpha %v, want 0.5", c.Color.A)
					}
					order = append(order, "colour")
				}
			case *typeset.Image:
				if math.Abs(opacity-0.5) > 1e-4 {
					t.Errorf("the picture is drawn at opacity %v, want 0.5", opacity)
				}
				order = append(order, "picture")
			case *typeset.Group:
				o := opacity
				if v.Opacity != 0 {
					o = v.Opacity
				}
				walk(v.Content, o)
			}
		}
	}
	walk(doc.Pages[0].Content, 1)
	if len(order) != 2 || order[0] != "colour" || order[1] != "picture" {
		t.Fatalf("drawn %v, want the colour then the picture", order)
	}
}

// TestVMLPolyline draws a v:polyline through its points, over the box
// from its anchor to its farthest point.
func TestVMLPolyline(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:pict><v:polyline points="0,0,40pt,40pt,80pt,0" filled="f" strokecolor="#7030a0" strokeweight="2pt"/></w:pict></w:r></w:p>`
	paths, boxes := vmlPaths(convertBytes(t, docx(t, body, nil), office.Options{}))
	lines := 0
	for i, p := range paths {
		if p.Stroke == nil || math.Abs(p.Stroke.Width-2) > 0.01 {
			continue
		}
		lines++
		if b := boxes[i]; math.Abs(b[2]-b[0]-80) > 0.5 || math.Abs(b[3]-b[1]-40) > 0.5 {
			t.Errorf("the polyline spans %v, want 80 by 40 points", b)
		}
	}
	if lines != 1 {
		t.Fatalf("%d polylines drawn, want 1", lines)
	}
}

// TestVMLShadow draws a shape's single shadow as a copy of its outline in
// the shadow's colour and opacity, moved by its offset, under the shape;
// a perspective shadow is left out.
func TestVMLShadow(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:pict><v:rect style="width:100pt;height:50pt" fillcolor="#ff0000" stroked="f"><v:shadow on="t" color="#7f7f7f" opacity=".5" offset="3pt,4pt"/></v:rect></w:pict></w:r></w:p>` +
		`<w:p><w:r><w:pict><v:rect style="width:100pt;height:50pt" fillcolor="#0000ff" stroked="f"><v:shadow on="t" type="perspective" color="#7f7f7f" offset="3pt,4pt"/></v:rect></w:pict></w:r></w:p>`
	paths, boxes := vmlPaths(convertBytes(t, docx(t, body, nil), office.Options{}))
	grey := func(p *typeset.Path) bool { return p.Fill != nil && math.Abs(p.Fill.Color.R-0x7f/255.0) < 0.01 }
	var red, shadow [][4]float64
	for i, p := range paths {
		switch {
		case p.Fill != nil && p.Fill.Color.R == 1 && p.Fill.Color.B == 0:
			if len(shadow) == 0 {
				t.Error("the shadow is not drawn under its shape")
			}
			red = append(red, boxes[i])
		case grey(p):
			shadow = append(shadow, boxes[i])
			if p.Fill.Color.A != 0.5 {
				t.Errorf("the shadow's alpha is %v, want 0.5", p.Fill.Color.A)
			}
		}
	}
	if len(red) != 1 || len(shadow) != 1 {
		t.Fatalf("%d red rectangles and %d shadows, want one each", len(red), len(shadow))
	}
	r, s := red[0], shadow[0]
	if math.Abs(s[0]-r[0]-3) > 0.01 || math.Abs(s[1]-r[1]-4) > 0.01 || math.Abs(s[2]-s[0]-100) > 0.01 {
		t.Errorf("shadow %v, shape %v: want the shape's box moved 3 right and 4 down", s, r)
	}
}

// TestVMLTextBoxShadow gives a VML text box the shadow its shape casts,
// a copy of its box offset under it, and none without one.
func TestVMLTextBoxShadow(t *testing.T) {
	t.Parallel()
	box := func(shadow string) string {
		return `<w:p><w:r><w:pict><v:rect style="position:absolute;width:200pt;height:50pt" fillcolor="#fff2cc">` + shadow +
			`<v:textbox><w:txbxContent><w:p><w:r><w:t>a</w:t></w:r></w:p></w:txbxContent></v:textbox></v:rect></w:pict></w:r></w:p>`
	}
	var shadows []css.Shadow
	var walk func(*layout.Node)
	walk = func(n *layout.Node) {
		if n.Style != nil && len(n.Style.BoxShadow) > 0 {
			shadows = append(shadows, n.Style.BoxShadow...)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(build(t, box(`<v:shadow on="t" color="#7f7f7f" offset="4pt,4pt"/>`)+box(""), nil).root)
	if len(shadows) != 1 {
		t.Fatalf("%d shadows, want 1", len(shadows))
	}
	if sh := shadows[0]; sh.X != 4 || sh.Y != 4 || sh.Blur != 0 || math.Abs(sh.Color.R-0x7f/255.0) > 0.01 || sh.Color.A != 1 {
		t.Errorf("shadow %+v, want #7f7f7f moved 4 right and 4 down", sh)
	}
}

// TestVMLPictureFill_Upright stands the frame fill of a turned shape
// upright when the fill states no rotate, and turns it with the shape
// under rotate="t".
func TestVMLPictureFill_Upright(t *testing.T) {
	t.Parallel()
	rect := func(rotate string) string {
		return `<w:p><w:r><w:pict><v:rect style="width:120pt;height:80pt;rotation:30" stroked="f"><v:fill r:id="rIda" type="frame"` + rotate + `/></v:rect></w:pict></w:r></w:p>`
	}
	for _, tc := range []struct {
		rotate string
		turned bool
	}{{"", true}, {` rotate="t"`, false}} {
		doc := convertBytes(t, docx(t, rect(tc.rotate), map[string]string{"word/media/a.png": pngData(t, 4, 4)}), office.Options{})
		var back, images int
		var walk func([]typeset.Fragment, bool)
		walk = func(frags []typeset.Fragment, inBack bool) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Image:
					images++
					if inBack {
						back++
						if math.Abs(v.Rect.Width-143.92) > 0.01 || math.Abs(v.Rect.Height-129.28) > 0.01 {
							t.Errorf("rotate %q: the upright picture is %v by %v, want the turned box's 143.92 by 129.28", tc.rotate, v.Rect.Width, v.Rect.Height)
						}
					}
				case *typeset.Group:
					// The turn back of 30 degrees: B is -sin 30.
					walk(v.Content, inBack || math.Abs(v.Transform.B+0.5) < 1e-9)
				}
			}
		}
		walk(doc.Pages[0].Content, false)
		if images != 1 || (back == 1) != tc.turned {
			t.Errorf("rotate %q: %d pictures, %d turned back, want 1 and %v", tc.rotate, images, back, tc.turned)
		}
	}
}

// TestVML_FramedGroupLiftedUnderWord2010 raises the inline groups of a
// placed frame by the page's top margin under compatibility modes up to
// 14, whatever the frame's vertical anchor: a VML group to its
// paragraph's top-left corner, a box of its size keeping its room in the
// line, a DrawingML group from its place. Under mode 15 and outside a
// frame they stay in place (see document.liftFramedGroups).
func TestVML_FramedGroupLiftedUnderWord2010(t *testing.T) {
	t.Parallel()
	vmlGroup := `<w:r><w:pict><v:group style="width:136pt;height:88pt" coordsize="1000,1000"><v:rect style="position:absolute;left:0;top:0;width:1000;height:1000"/></v:group></w:pict></w:r>`
	wpgGroup := `<w:r><w:drawing><wp:inline><wp:extent cx="1727200" cy="1117600"/><wp:docPr id="1" name="g"/><a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingGroup">` +
		`<wpg:wgp xmlns:wpg="http://schemas.microsoft.com/office/word/2010/wordprocessingGroup"><wpg:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1727200" cy="1117600"/><a:chOff x="0" y="0"/><a:chExt cx="1727200" cy="1117600"/></a:xfrm></wpg:grpSpPr>` +
		`<wps:wsp><wps:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="1727200" cy="1117600"/></a:xfrm><a:prstGeom prst="rect"/></wps:spPr><wps:bodyPr/></wps:wsp></wpg:wgp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`
	page := `<w:framePr w:w="9851" w:h="1669" w:hRule="exact" w:wrap="notBeside" w:vAnchor="page" w:hAnchor="page" w:x="1418" w:y="996"/>`
	// The default page is Letter with 72-point margins.
	for _, tc := range []struct {
		name, mode, framePr, group string
		lifted, vml                bool
	}{
		{"mode 12 from the page", "12", page, vmlGroup, true, true},
		{"mode 14 from the margins", "14", `<w:framePr w:w="9851" w:wrap="notBeside" w:vAnchor="margin" w:hAnchor="page" w:x="1418" w:y="996"/>`, vmlGroup, true, true},
		{"mode 11 from the text", "11", `<w:framePr w:w="9851" w:wrap="notBeside" w:vAnchor="text" w:hAnchor="page" w:x="1418" w:y="996"/>`, vmlGroup, true, true},
		{"mode 15", "15", page, vmlGroup, false, true},
		{"mode 12 outside a frame", "12", ``, vmlGroup, false, true},
		{"drawingml, mode 12", "12", page, wpgGroup, true, false},
		{"drawingml, mode 15", "15", page, wpgGroup, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			settings := `<w:settings ` + nsDecl + `><w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="` + tc.mode + `"/></w:compat></w:settings>`
			body := `<w:p><w:pPr>` + tc.framePr + `</w:pPr><w:r><w:t xml:space="preserve">Frame text </w:t></w:r>` + tc.group + `</w:p><w:p/>`
			b := build(t, body, map[string]string{"word/settings.xml": settings})
			boxes := find(b.root, func(n *layout.Node) bool {
				return n.Kind != layout.Replaced && n.Style != nil && near(n.Style.Width, 136) && near(n.Style.Height, 88)
			})
			var group *layout.Node
			for _, n := range boxes {
				if len(n.Children) > 0 {
					group = n
				}
			}
			if group == nil {
				t.Fatalf("no group among %d boxes", len(boxes))
			}
			st := group.Style
			var lifted bool
			switch {
			case tc.vml:
				lifted = st.Position == css.Absolute && near(st.Left, 0) && near(st.Top, -72) && len(boxes) == 2
			default:
				lifted = st.Position == css.Relative && near(st.Top, -72)
			}
			if lifted != tc.lifted {
				t.Errorf("position %v left %v top %v, %d boxes: lifted %v, want %v", st.Position, st.Left, st.Top, len(boxes), lifted, tc.lifted)
			}
			if texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text && n.Text == "Frame text " }); len(texts) != 1 || texts[0].Style.Position != css.Static {
				t.Errorf("the frame's text moves with its group")
			}
		})
	}
}

// TestVMLWrapDistance checks that the text keeps 9 points from the sides
// of a VML shape that wraps it and states no distance, and the distances
// a shape states (see vmlWrapDistance).
func TestVMLWrapDistance(t *testing.T) {
	t.Parallel()
	shape := func(style string) string {
		return `<w:p><w:r><w:pict><v:shape type="#_x0000_t202" style="position:absolute;margin-left:10pt;width:200pt;height:100pt;` + style + `"><v:textbox><w:txbxContent><w:p><w:r><w:t>Boxed</w:t></w:r></w:p></w:txbxContent></v:textbox><w10:wrap type="square"/></v:shape></w:pict></w:r><w:r><w:t>text</w:t></w:r></w:p>`
	}
	for _, tc := range []struct {
		name, style string
		want        [4]float64
	}{
		{"default", "", [4]float64{0, 9, 0, 9}},
		{"stated", "mso-wrap-distance-left:2pt;mso-wrap-distance-right:0;mso-wrap-distance-top:3pt", [4]float64{3, 0, 0, 2}},
	} {
		figs := role(build(t, shape(tc.style), nil).root, "Figure")
		if len(figs) != 1 {
			t.Fatalf("%s: %d text boxes", tc.name, len(figs))
		}
		if got := figs[0].Style.WrapGap; got != tc.want {
			t.Errorf("%s: wrap gap %v, want %v", tc.name, got, tc.want)
		}
	}
}
