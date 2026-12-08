package ooxml

import (
	"strings"
	"testing"
)

// TestDiagramShapeAdjustValues states that a layout shape's adjust values
// reach its preset (21.4.3.1 adj): an angle in degrees as 60000ths of a
// degree, a share of the size as 100000ths, an index the preset lacks
// left out.
func TestDiagramShapeAdjustValues(t *testing.T) {
	cases := []struct {
		preset, adj string
		want        []string
	}{
		{"pie", `<dgm:adj idx="1" val="270"/><dgm:adj idx="2" val="342"/>`, []string{"adj1=val 16200000", "adj2=val 20520000"}},
		{"roundRect", `<dgm:adj idx="1" val="0.1"/><dgm:adj idx="2" val="0.5"/>`, []string{"adj=val 10000"}},
	}
	for _, c := range cases {
		t.Run(c.preset, func(t *testing.T) {
			layout := `<dgm:alg type="lin"/><dgm:shape/><dgm:forEach name="each" axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:alg type="tx"/>` +
				`<dgm:shape type="` + c.preset + `"><dgm:adjLst>` + c.adj + `</dgm:adjLst></dgm:shape></dgm:layoutNode></dgm:forEach>`
			d := ParseDiagram(mustParse(t, diagramData("a")), mustParse(t, diagramLayout(layout)), nil, nil)
			node := d.LayOut(1000, 1000, nil).Kids[1]
			av := node.Element(NSDgm, node.Preset(), true).Find(NSA, "avLst")
			var got []string
			for _, g := range av.Kids() {
				got = append(got, attrOr(g, "name")+"="+attrOr(g, "fmla"))
			}
			if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
				t.Errorf("avLst %q, want %q", got, c.want)
			}
		})
	}
}

// TestDiagramColourByStyleIndex states that a shape takes the colour of
// its presentation point's index among its style label's points (prSet
// presStyleIdx; 21.4.4.? colour lists), not its place in a for-each: two
// nodes whose points swap their indices swap their colours.
func TestDiagramColourByStyleIndex(t *testing.T) {
	data := strings.NewReplacer(`presStyleIdx="0"`, `presStyleIdx="1"`, `presStyleIdx="1"`, `presStyleIdx="0"`).Replace(diagramData("a", "b"))
	colors := `<dgm:colorsDef ` + dgmNS + `><dgm:styleLbl name="node1"><dgm:fillClrLst meth="repeat">` +
		`<a:srgbClr val="FF0000"/><a:srgbClr val="0000FF"/></dgm:fillClrLst></dgm:styleLbl></dgm:colorsDef>`
	layout := `<dgm:alg type="lin"/><dgm:shape/>` + nodeList("rect", "")
	d := ParseDiagram(mustParse(t, data), mustParse(t, diagramLayout(layout)), nil, mustParse(t, colors))
	var got []string
	for _, k := range d.LayOut(1000, 1000, nil).Kids[1:] {
		got = append(got, attrOr(k.StyleColor.Fill, "val"))
	}
	if want := []string{"0000FF", "FF0000"}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("fills %q, want %q", got, want)
	}
}

// TestDiagramShapeTakesItsThreeD states that a laid-out shape takes its
// data point's 3-D scene and shape, else its style label's when the label
// gives it a bevel, a depth or a camera other than the front one; a
// label's front camera over a flat shape is left out.
func TestDiagramShapeTakesItsThreeD(t *testing.T) {
	scene := func(cam string) *Element {
		return mustParse(t, `<dgm:scene3d xmlns:dgm="`+NSDgm+`" xmlns:a="`+NSA+`"><a:camera prst="`+cam+`"/><a:lightRig rig="threePt" dir="t"/></dgm:scene3d>`)
	}
	flat := mustParse(t, `<dgm:sp3d xmlns:dgm="`+NSDgm+`"/>`)
	bevel := mustParse(t, `<dgm:sp3d xmlns:dgm="`+NSDgm+`" xmlns:a="`+NSA+`"><a:bevelT w="63500" h="25400"/></dgm:sp3d>`)
	point := mustParse(t, `<dgm:spPr xmlns:dgm="`+NSDgm+`" xmlns:a="`+NSA+`"><a:sp3d><a:bevelT prst="cross"/></a:sp3d></dgm:spPr>`)
	for _, tc := range []struct {
		name  string
		s     DiagramShape
		want  int
		bevel string
	}{
		{"front label over a flat shape", DiagramShape{Style: DiagramStyle{Scene: scene("orthographicFront"), Shape3D: flat}}, 0, ""},
		{"label bevel", DiagramShape{Style: DiagramStyle{Scene: scene("orthographicFront"), Shape3D: bevel}}, 2, "circle"},
		{"label camera", DiagramShape{Style: DiagramStyle{Scene: scene("isometricOffAxis1Right"), Shape3D: flat}}, 2, ""},
		{"point over label", DiagramShape{FillSpPr: point, Style: DiagramStyle{Scene: scene("orthographicFront"), Shape3D: bevel}}, 1, "cross"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := tc.s.Element(NSDgm, "rect", true).Child(NSDgm, "spPr")
			var n int
			for _, k := range pr.Kids() {
				if k.Is(NSA, "scene3d") || k.Is(NSA, "sp3d") {
					n++
				}
			}
			if n != tc.want {
				t.Fatalf("%d 3-D elements, want %d", n, tc.want)
			}
			if b := pr.Child(NSA, "sp3d").Child(NSA, "bevelT"); tc.bevel != "" && (b == nil || (tc.bevel == "cross") != (attrOr(b, "prst") == "cross")) {
				t.Errorf("bevel %v, want %s", b, tc.bevel)
			}
		})
	}
}

// TestDiagramShapeTakesItsEffects states that a laid-out shape that draws
// carries its data point's effect list, after its fill and line and
// before its 3-D properties, as spPr orders them (20.1.2.2.35), and that
// a shape that does not draw carries none.
func TestDiagramShapeTakesItsEffects(t *testing.T) {
	point := mustParse(t, `<dgm:spPr xmlns:dgm="`+NSDgm+`" xmlns:a="`+NSA+`"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill>`+
		`<a:effectLst><a:outerShdw blurRad="50800" dist="38100" dir="2700000"><a:prstClr val="black"/></a:outerShdw></a:effectLst>`+
		`<a:sp3d><a:bevelT/></a:sp3d></dgm:spPr>`)
	s := DiagramShape{FillSpPr: point}
	var got []string
	for _, k := range s.Element(NSDgm, "rect", true).Child(NSDgm, "spPr").Kids() {
		got = append(got, k.Local)
	}
	if want := "solidFill effectLst sp3d"; strings.Join(got, " ") != want {
		t.Errorf("spPr holds %q, want %q", strings.Join(got, " "), want)
	}
	if fx := s.Element(NSDgm, "rect", false).Find(NSA, "effectLst"); fx != nil {
		t.Error("a shape that does not draw carries its point's effects")
	}
}

// TestDiagramShapeTakesItsPointsGeometry states that a laid-out shape
// draws the geometry its presentation point states, else the one its data
// point states, in place of the layout shape's preset, and the preset when
// neither states one.
func TestDiagramShapeTakesItsPointsGeometry(t *testing.T) {
	data := diagramData("a", "b", "c")
	data = strings.Replace(data, `presName="node" presStyleLbl="node1" presStyleIdx="0"/><dgm:spPr/>`,
		`presName="node" presStyleLbl="node1" presStyleIdx="0"/><dgm:spPr><a:prstGeom prst="smileyFace"><a:avLst/></a:prstGeom></dgm:spPr>`, 1)
	data = strings.Replace(data, `<dgm:pt modelId="n1"><dgm:prSet/><dgm:spPr/>`,
		`<dgm:pt modelId="n1"><dgm:prSet/><dgm:spPr><a:custGeom><a:pathLst><a:path w="2" h="1"><a:moveTo><a:pt x="0" y="1"/></a:moveTo><a:lnTo><a:pt x="2" y="1"/></a:lnTo><a:lnTo><a:pt x="1" y="0"/></a:lnTo><a:close/></a:path></a:pathLst></a:custGeom></dgm:spPr>`, 1)
	d := ParseDiagram(mustParse(t, data), mustParse(t, diagramLayout(`<dgm:alg type="lin"/><dgm:shape/>`+nodeList("roundRect", ""))), nil, nil)
	var got []string
	for _, k := range d.LayOut(3000, 1000, nil).Kids {
		if k.Name != "node" {
			continue
		}
		pr := k.Element(NSDgm, k.Preset(), true).Child(NSDgm, "spPr")
		g := pr.Child(NSA, "prstGeom")
		switch {
		case g != nil:
			got = append(got, attrOr(g, "prst"))
		case pr.Child(NSA, "custGeom") != nil:
			got = append(got, "custom")
		}
	}
	if want := "smileyFace custom roundRect"; strings.Join(got, " ") != want {
		t.Errorf("geometries %q, want %q", strings.Join(got, " "), want)
	}
}
