package ooxml

import (
	"fmt"
	"strings"
	"testing"
)

// pyramidData returns a data model of a list of nodes with texts under
// the document point, presented by a composite comp holding a level lvl.
func pyramidData(texts ...string) string {
	var pts, cxns strings.Builder
	pts.WriteString(`<dgm:pt modelId="0" type="doc"/>`)
	pts.WriteString(`<dgm:pt modelId="p0" type="pres"><dgm:prSet presAssocID="0" presName="root"/><dgm:spPr/></dgm:pt>`)
	cxns.WriteString(`<dgm:cxn modelId="c0" type="presOf" srcId="0" destId="p0"/>`)
	for i, t := range texts {
		fmt.Fprintf(&pts, `<dgm:pt modelId="n%d"><dgm:prSet/><dgm:spPr/><dgm:t><a:bodyPr/><a:p><a:r><a:t>%s</a:t></a:r></a:p></dgm:t></dgm:pt>`, i, t)
		fmt.Fprintf(&pts, `<dgm:pt modelId="t%d" type="parTrans" cxnId="x%d"/><dgm:pt modelId="s%d" type="sibTrans" cxnId="x%d"/>`, i, i, i, i)
		fmt.Fprintf(&pts, `<dgm:pt modelId="pc%d" type="pres"><dgm:prSet presAssocID="n%d" presName="comp"/><dgm:spPr/></dgm:pt>`, i, i)
		fmt.Fprintf(&pts, `<dgm:pt modelId="pl%d" type="pres"><dgm:prSet presAssocID="n%d" presName="lvl" presStyleLbl="node1" presStyleIdx="%d"/><dgm:spPr/></dgm:pt>`, i, i, i)
		fmt.Fprintf(&cxns, `<dgm:cxn modelId="x%d" srcId="0" destId="n%d" srcOrd="%d" destOrd="0" parTransId="t%d" sibTransId="s%d"/>`, i, i, i, i, i)
		fmt.Fprintf(&cxns, `<dgm:cxn modelId="o%d" type="presOf" srcId="n%d" destId="pl%d"/>`, i, i, i)
		fmt.Fprintf(&cxns, `<dgm:cxn modelId="r%d" type="presParOf" srcId="p0" destId="pc%d" srcOrd="%d"/><dgm:cxn modelId="u%d" type="presParOf" srcId="pc%d" destId="pl%d"/>`, i, i, i, i, i, i)
	}
	return `<dgm:dataModel ` + dgmNS + `><dgm:ptLst>` + pts.String() + `</dgm:ptLst><dgm:cxnLst>` + cxns.String() + `</dgm:cxnLst></dgm:dataModel>`
}

// TestDiagramPyramid states Office's pyramid (21.4.2.1 pyra): n levels
// H/n tall forming one triangle that fills the box, the first at the top,
// each level's trapezoid continuing the slopes of the one above; the
// level node takes its composite's box whatever its own constraints say;
// under linDir fromT the triangle stands on its apex.
func TestDiagramPyramid(t *testing.T) {
	layout := func(dir string) string {
		return `<dgm:alg type="pyra"><dgm:param type="linDir" val="` + dir + `"/><dgm:param type="pyraLvlNode" val="lvl"/></dgm:alg><dgm:shape/>` +
			`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="comp"><dgm:alg type="composite"/><dgm:shape/>` +
			`<dgm:constrLst><dgm:constr type="w" for="ch" forName="lvl" val="1"/><dgm:constr type="h" for="ch" forName="lvl" val="500"/></dgm:constrLst>` +
			`<dgm:layoutNode name="lvl"><dgm:alg type="tx"/><dgm:shape type="trapezoid"/><dgm:presOf axis="self"/></dgm:layoutNode></dgm:layoutNode></dgm:forEach>`
	}
	cases := []struct {
		name, dir string
		h         int64
		texts     []string
		want      []string
	}{
		{"one level is a triangle filling the box", "fromB", 3000, []string{"a"},
			[]string{"a 0,0 6000x3000 rot 0 adj 100000"}},
		{"three levels share the height, the first at the top", "fromB", 3000, []string{"a", "b", "c"},
			[]string{"a 2000,0 2000x1000 rot 0 adj 100000", "b 1000,1000 4000x1000 rot 0 adj 100000", "c 0,2000 6000x1000 rot 0 adj 100000"}},
		{"a level's corners stand in by W/(2n) of its shorter side", "fromB", 6000, []string{"a", "b"},
			[]string{"a 1500,0 3000x3000 rot 0 adj 50000", "b 0,3000 6000x3000 rot 0 adj 50000"}},
		{"fromT stands the triangle on its apex", "fromT", 3000, []string{"a", "b"},
			[]string{"a 0,0 6000x1500 rot 10800000 adj 100000", "b 1500,1500 3000x1500 rot 10800000 adj 100000"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := ParseDiagram(mustParse(t, pyramidData(c.texts...)), mustParse(t, diagramLayout(layout(c.dir))), nil, nil)
			var got []string
			var walk func(s *DiagramShape, x, y int64)
			walk = func(s *DiagramShape, x, y int64) {
				x, y = x+s.X, y+s.Y
				if s.Name == "lvl" {
					txt := ""
					for _, p := range s.Paragraphs {
						for _, r := range p.Source.childrenOf(NSA, "r") {
							txt += r.Child(NSA, "t").Text
						}
					}
					adj := ""
					for _, g := range s.avLst("trapezoid").Kids() {
						adj += strings.TrimPrefix(attrOr(g, "fmla"), "val ")
					}
					got = append(got, fmt.Sprintf("%s %d,%d %dx%d rot %d adj %s", txt, x, y, s.W, s.H, s.Rot, adj))
				}
				for _, k := range s.Kids {
					walk(k, x, y)
				}
			}
			walk(d.LayOut(6000, c.h, nil), 0, 0)
			if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
				t.Errorf("levels\n got %q\nwant %q", got, c.want)
			}
		})
	}
}
