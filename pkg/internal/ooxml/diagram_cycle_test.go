package ooxml

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// TestDiagramCycle states Office's cycle (ECMA-376 Part 1, 21.4.2.1 alg
// cycle): nodes of the size the constraints set, neighbours sibSp apart
// between their outlines along the line of their centres, a centre node's ring at the centre's
// half width, sp and the node's half width when that is farther, the block
// scaled to the box and centred.
func TestDiagramCycle(t *testing.T) {
	circle := `<dgm:constrLst><dgm:constr type="h" refType="w"/></dgm:constrLst>`
	cases := []struct {
		name   string
		layout string
		texts  []string
		w, h   int64
		want   []string
	}{
		{
			// Four nodes of the box's width, 1.5 widths apart centre to
			// centre: a radius of 1.0607 widths, the block 3.1213 widths
			// across, so a node is 1000 wide in a 3122-tall box, the
			// 3121-wide block 1439 from the left of the 6000-wide box.
			name: "neighbours a width and sibSp apart, the block scaled to the box",
			layout: `<dgm:alg type="cycle"/><dgm:shape/><dgm:constrLst>` +
				`<dgm:constr type="w" for="ch" ptType="node" refType="w"/>` +
				`<dgm:constr type="sibSp" refType="w" refFor="ch" refPtType="node" fact="0.5"/></dgm:constrLst>` +
				nodeList("ellipse", circle),
			texts: []string{"a", "b", "c", "d"},
			w:     6000, h: 3122,
			want: []string{"background rect 0,0 6000x3122", "node ellipse 2499,0 1000x1000", "node ellipse 3560,1060 1000x1000", "node ellipse 2499,2121 1000x1000", "node ellipse 1439,1060 1000x1000"},
		},
		{
			// Four nodes of one width w, sp and sibSp -0.2 w: the ring stands
			// w - 0.2 w = 0.8 w from the centre node, farther than the chord
			// rule's 0.8 w / (2 sin 60 degrees) = 0.46 w. The block, 2.39 w
			// tall, fills the box: w is 1676.
			name: "a centre node keeps its ring at its half width and sp",
			layout: `<dgm:alg type="cycle"><dgm:param type="ctrShpMap" val="fNode"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
				`<dgm:constr type="w" for="ch" forName="node" refType="w" fact="0.5"/>` +
				`<dgm:constr type="sp" refType="w" refFor="ch" refForName="node" fact="-0.2"/>` +
				`<dgm:constr type="sibSp" refType="w" refFor="ch" refForName="node" fact="-0.2"/></dgm:constrLst>` +
				nodeList("ellipse", circle),
			texts: []string{"ctr", "a", "b", "c"},
			w:     4000, h: 4000,
			want: []string{"background rect 0,0 4000x4000", "node ellipse 1161,1496 1676x1676", "node ellipse 1161,155 1676x1676", "node ellipse 2323,2167 1676x1676", "node ellipse 0,2167 1676x1676"},
		},
		{
			// Three squares of the box's width at sibSp -0.35: the chord
			// rule's 0.375 widths would draw each over the next, so they
			// stand 2/3 of a width out, where neighbours' boxes touch. The
			// block, 2 widths tall, fills the box: a node is 1599 wide, its
			// neighbours 924 to either side and a width down.
			name: "neighbours never overlap",
			layout: `<dgm:alg type="cycle"/><dgm:shape/><dgm:constrLst>` +
				`<dgm:constr type="w" for="ch" ptType="node" refType="w"/>` +
				`<dgm:constr type="sibSp" refType="w" refFor="ch" refPtType="node" fact="-0.35"/></dgm:constrLst>` +
				nodeList("rect", circle),
			texts: []string{"a", "b", "c"},
			w:     4800, h: 3200,
			want: []string{"background rect 0,0 4800x3200", "node rect 1600,0 1599x1599", "node rect 2523,1599 1599x1599", "node rect 676,1600 1599x1599"},
		},
		{
			// Three squares at sibSp 0.5: along the line of centres, 30
			// degrees off the level, a box reaches 0.5774 widths, so the
			// centres stand 1.6547 widths apart, 0.9553 widths from the
			// centre (the chord rule's 0.866 would measure the gap between
			// circles). The block, 2.433 widths tall, fills the box: a node is
			// 1315 wide, its neighbours 1884 down, 1088 to either side.
			name: "the gap between boxes measured along the line of centres",
			layout: `<dgm:alg type="cycle"/><dgm:shape/><dgm:constrLst>` +
				`<dgm:constr type="w" for="ch" ptType="node" refType="w"/>` +
				`<dgm:constr type="sibSp" refType="w" refFor="ch" refPtType="node" fact="0.5"/></dgm:constrLst>` +
				nodeList("rect", circle),
			texts: []string{"a", "b", "c"},
			w:     4800, h: 3200,
			want: []string{"background rect 0,0 4800x3200", "node rect 1742,0 1315x1315", "node rect 2830,1884 1315x1315", "node rect 654,1884 1315x1315"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := ParseDiagram(mustParse(t, diagramData(c.texts...)), mustParse(t, diagramLayout(c.layout)), nil, nil)
			d.keepPlace = true
			got := boxes(d.LayOut(c.w, c.h, nil))
			if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
				t.Errorf("boxes\n got %q\nwant %q", got, c.want)
			}
		})
	}
}

// TestDiagramCycleTurned states that nodes turned along the path stand
// where their boxes, upright, just touch, whatever sibSp, and turn by their
// angle on the circle: four square nodes one width from the centre, the
// block three widths across.
func TestDiagramCycleTurned(t *testing.T) {
	layout := `<dgm:alg type="cycle"><dgm:param type="rotPath" val="alongPath"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" ptType="node" refType="w"/>` +
		`<dgm:constr type="sibSp" refType="w" refFor="ch" refPtType="node" fact="0.5"/></dgm:constrLst>` +
		nodeList("rect", `<dgm:constrLst><dgm:constr type="h" refType="w"/></dgm:constrLst>`)
	d := ParseDiagram(mustParse(t, diagramData("a", "b", "c", "d")), mustParse(t, diagramLayout(layout)), nil, nil)
	root := d.LayOut(3000, 3000, nil)
	want := []string{"background rect 0,0 3000x3000", "node rect 1000,0 1000x1000", "node rect 2000,1000 1000x1000", "node rect 1000,2000 1000x1000", "node rect 0,1000 1000x1000"}
	if got := boxes(root); strings.Join(got, "; ") != strings.Join(want, "; ") {
		t.Errorf("boxes\n got %q\nwant %q", got, want)
	}
	var rots []int64
	for _, k := range root.Kids[1:] {
		rots = append(rots, k.Rot)
	}
	if want := []int64{0, 90 * 60000, 180 * 60000, 270 * 60000}; fmt.Sprint(rots) != fmt.Sprint(want) {
		t.Errorf("turns %v, want %v", rots, want)
	}
}

// TestDiagramCompositeRatioPlacesAnUnplacedKid states that a composite's
// kid no constraint places takes the composite's box as its aspect ratio
// narrows it (21.4.7.49 ar): a square in the middle of a wide box.
func TestDiagramCompositeRatioPlacesAnUnplacedKid(t *testing.T) {
	layout := `<dgm:alg type="composite"><dgm:param type="ar" val="1"/></dgm:alg><dgm:shape/>` + nodeList("ellipse", "")
	d := ParseDiagram(mustParse(t, diagramData("a")), mustParse(t, diagramLayout(layout)), nil, nil)
	got := boxes(d.LayOut(3000, 1000, nil))
	want := []string{"background rect 0,0 3000x1000", "node ellipse 1000,0 1000x1000"}
	if strings.Join(got, "; ") != strings.Join(want, "; ") {
		t.Errorf("boxes\n got %q\nwant %q", got, want)
	}
}

// TestDiagramCompositeRatioSizesItsKids states that a composite of any
// aspect ratio lays its kids out in the largest box of that ratio in the
// middle of its own (21.4.7.49 ar), as funnel1's 1.25: a kid 0.7 of the
// box wide and tall is 0.7 of 500 wide in a 1000 by 400 box, 0.7 of 320
// tall in a 400 by 1000 one, centred in the height it leaves free.
func TestDiagramCompositeRatioSizesItsKids(t *testing.T) {
	layout := `<dgm:alg type="composite"><dgm:param type="ar" val="1.25"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="node" refType="w" fact="0.7"/><dgm:constr type="h" for="ch" forName="node" refType="h" fact="0.7"/>` +
		`<dgm:constr type="t" for="ch" forName="node"/><dgm:constr type="l" for="ch" forName="node"/></dgm:constrLst>` + nodeList("ellipse", "")
	for _, c := range []struct {
		w, h int64
		want string
	}{
		{1000, 400, "node ellipse 250,60 350x280"},
		{400, 1000, "node ellipse 0,388 280x224"},
	} {
		d := ParseDiagram(mustParse(t, diagramData("a")), mustParse(t, diagramLayout(layout)), nil, nil)
		d.keepPlace = true
		if got := boxes(d.LayOut(c.w, c.h, nil)); got[len(got)-1] != c.want {
			t.Errorf("%dx%d: boxes %q, want %s", c.w, c.h, got, c.want)
		}
	}
}

// TestConnAlg_CurvesBetweenTwoNodes checks that a connector routed as a
// curve between two nodes of its composite is a circular arrow on the
// circle of its diameter through both points, its centre on the right of
// the way between them for a positive diameter, and that one without a
// diameter stays a straight arrow.
//
// # Corpus evidence
//
//   - probe, pptx: openxmlsdk/pptx CycleDiagram_TP10174326's cycle8 in a
//     720 by 270 point frame prints each arrow on the circle of its
//     wedges, the head at the end.
func TestConnAlg_CurvesBetweenTwoNodes(t *testing.T) {
	t.Parallel()
	const w = 1000000
	parent := &DiagramShape{named: map[string]namedBox{
		"a":   {x: 500000, y: 0},
		"b":   {x: 1000000, y: 500000},
		"arc": {diam: w, hasDiam: true},
	}}
	a := &DiagramAtom{Alg: "conn", Params: map[string]string{"connRout": "curve", "srcNode": "a", "dstNode": "b", "begPts": "tL", "endPts": "tL", "endSty": "arr"}}
	s := &DiagramShape{Name: "arc", sub: "conn", H: 80000, parent: parent}
	connAlg(a, s)
	if s.Preset() != "circularArrow" {
		t.Fatalf("preset %q, want circularArrow", s.Preset())
	}
	// The circle of diameter w through (0.5w, 0) and (w, 0.5w) whose centre
	// lies right of the way from the first to the second is centred at
	// (0.5w, 0.5w); the box reaches a quarter of the height past it.
	half := int64(w/2 + 80000/4)
	if s.X != w/2-half || s.Y != w/2-half || s.W != 2*half || s.H != 2*half {
		t.Errorf("box %d %d %d %d, want the circle's, centred on (%d, %d)", s.X, s.Y, s.W, s.H, w/2, w/2)
	}
	if len(s.adjust) != 5 || math.Abs(s.adjust[3].Val-270) > 1e-6 {
		t.Errorf("adjust %+v, want the arc to start at 270 degrees", s.adjust)
	}
	straight := &DiagramShape{Name: "other", sub: "conn", H: 80000, W: 200000, parent: parent}
	connAlg(&DiagramAtom{Alg: "conn", Node: &DiagramAtom{}, Params: map[string]string{"connRout": "curve", "srcNode": "a", "dstNode": "b"}}, straight)
	if straight.sub != "rightArrow" {
		t.Errorf("a curve without a diameter is %q, want the straight arrow", straight.sub)
	}
}
