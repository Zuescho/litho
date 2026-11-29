package ooxml

import (
	"strings"
	"testing"
)

// TestDiagramIfReadsThePosition states the position functions of an if
// (21.4.7.33 ST_FunctionType pos, revPos, posOdd, posEven): the place of
// the node among its siblings, from 1.
func TestDiagramIfReadsThePosition(t *testing.T) {
	cases := []struct {
		fn, op, val string
		want        []string
	}{
		{"pos", "equ", "1", []string{"ellipse", "rect", "rect"}},
		{"revPos", "equ", "1", []string{"rect", "rect", "ellipse"}},
		{"pos", "gte", "2", []string{"rect", "ellipse", "ellipse"}},
		{"posEven", "equ", "1", []string{"rect", "ellipse", "rect"}},
		{"posOdd", "equ", "1", []string{"ellipse", "rect", "ellipse"}},
	}
	for _, c := range cases {
		t.Run(c.fn+" "+c.op+" "+c.val, func(t *testing.T) {
			layout := `<dgm:alg type="lin"/><dgm:shape/><dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:choose>` +
				`<dgm:if axis="self" ptType="node" func="` + c.fn + `" op="` + c.op + `" val="` + c.val + `"><dgm:shape type="ellipse"/></dgm:if>` +
				`<dgm:else><dgm:shape type="rect"/></dgm:else></dgm:choose></dgm:layoutNode></dgm:forEach>`
			d := ParseDiagram(mustParse(t, diagramData("a", "b", "c")), mustParse(t, diagramLayout(layout)), nil, nil)
			var got []string
			for _, k := range d.LayOut(900, 300, nil).Kids {
				if k.Name == "node" {
					got = append(got, k.Preset())
				}
			}
			if strings.Join(got, " ") != strings.Join(c.want, " ") {
				t.Errorf("presets %q, want %q", got, c.want)
			}
		})
	}
}
