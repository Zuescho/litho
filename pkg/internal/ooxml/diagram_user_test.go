package ooxml

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// TestDiagramUserVariables states the user-defined variables a layout
// node sets for its descendants (21.4.7.21 userA to userZ): a factor of a
// length of the first shape laid out under a name, or of a spacing set
// the same way; one whose shape is not laid out yet does not resolve and
// asks for a second layout.
func TestDiagramUserVariables(t *testing.T) {
	e := &engine{root: &DiagramShape{Kids: []*DiagramShape{{Group: true, Kids: []*DiagramShape{{Name: "box", W: 1000, H: 500}}}}}}
	cons := []DiagramConstraint{
		{Type: "sp", For: "des", RefFor: "des", RefForName: "box", RefType: "w", Factor: 0.4},
		{Type: "userA", For: "des", RefFor: "des", RefForName: "box", RefType: "w", Factor: 1},
		{Type: "userB", For: "des", RefFor: "des", RefType: "sp", Factor: 1},
		{Type: "userC", For: "des", RefFor: "des", RefForName: "box", RefType: "h", Factor: 2},
		{Type: "userD", For: "des", RefFor: "des", RefForName: "later", RefType: "w", Factor: 1},
	}
	got := e.userVars(cons)
	want := map[string]int64{"userA": 1000, "userB": 400, "userC": 1000}
	if len(got) != len(want) {
		t.Fatalf("variables %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d, want %d", k, got[k], v)
		}
	}
	if !e.pending {
		t.Error("a variable of a shape not laid out yet asks for no second layout")
	}
	e.known = map[string][2]int64{"later": {300, 100}}
	if v := e.userVars(cons)["userD"]; v != 300 {
		t.Errorf("userD = %d from the earlier layout's sizes, want 300", v)
	}
}

// TestDiagramLinearTakesACompositesExtent states that a linear layout
// spaces a composite kid whose own constraints size its kids without
// reference to its box by those kids' far edge, not by the length its own
// constraints give the composite.
// TestDiagramUserVariablesAtTheCaps resolves the user variables of a
// layout node holding the most constraints a definition may, each
// referring to another that names a shape, among the most shapes a drawing
// may hold: the constraint and the shape a reference names are found once,
// so the node costs its constraints and the drawing's shapes, not their
// product. Finding them for each reference took 0.84 s a node, and a
// for-each repeats a node for each of up to 10,000 points.
func TestDiagramUserVariablesAtTheCaps(t *testing.T) {
	root := &DiagramShape{Group: true}
	for i := range maxDiagramShapes {
		root.Kids = append(root.Kids, &DiagramShape{Name: "s" + strconv.Itoa(i), W: 10})
	}
	cons := make([]DiagramConstraint, maxDiagramAtoms)
	for i := range cons {
		cons[i] = DiagramConstraint{Type: "userA", For: "des", RefFor: "des", RefType: "userB", Factor: 2}
	}
	cons[0] = DiagramConstraint{Type: "userB", For: "des", RefFor: "des", RefType: "w", RefForName: "s19999", Factor: 1}
	e := &engine{root: root}
	start := time.Now()
	vars := e.userVars(cons)
	if took := time.Since(start); took > testlimit.Duration(time.Second/4) {
		t.Errorf("the user variables took %v to resolve, want under a quarter of a second", took)
	}
	if vars["userA"] != 20 || vars["userB"] != 10 {
		t.Errorf("vars = %v, want userA 20 and userB 10", vars)
	}
}

func TestDiagramLinearTakesACompositesExtent(t *testing.T) {
	layout := `<dgm:alg type="lin"><dgm:param type="horzAlign" val="l"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="comp" refType="w"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="comp"><dgm:alg type="composite"/><dgm:shape/>` +
		`<dgm:constrLst><dgm:constr type="l" for="ch" forName="lvl"/><dgm:constr type="w" for="ch" forName="lvl" val="1"/></dgm:constrLst>` +
		`<dgm:layoutNode name="lvl"><dgm:alg type="tx"/><dgm:shape type="rect"/><dgm:presOf axis="self"/></dgm:layoutNode></dgm:layoutNode></dgm:forEach>`
	d := ParseDiagram(mustParse(t, pyramidData("a", "b")), mustParse(t, diagramLayout(layout)), nil, nil)
	d.keepPlace = true
	var got []int64
	var walk func(s *DiagramShape, x int64)
	walk = func(s *DiagramShape, x int64) {
		x += s.X
		if s.Name == "lvl" {
			got = append(got, x, s.W)
		}
		for _, k := range s.Kids {
			walk(k, x)
		}
	}
	walk(d.LayOut(1000000, 100000, nil), 0)
	if len(got) != 4 || got[0] != 0 || got[1] != 36000 || got[2] != 36000 || got[3] != 36000 {
		t.Errorf("levels at x, width %v, want 0 36000 36000 36000: the composites side by side at their kids' width", got)
	}
}

// TestDiagramCentresTheDrawing states that the box around the laid out
// shapes is centred in the frame on each axis where it fits, whatever side
// the algorithms put it on.
func TestDiagramCentresTheDrawing(t *testing.T) {
	layout := `<dgm:alg type="lin"><dgm:param type="horzAlign" val="l"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="node" refType="w" fact="0.1"/><dgm:constr type="h" for="ch" forName="node" refType="h" fact="0.5"/></dgm:constrLst>` + nodeList("rect", "")
	for _, keep := range []bool{true, false} {
		d := ParseDiagram(mustParse(t, diagramData("a", "b")), mustParse(t, diagramLayout(layout)), nil, nil)
		d.keepPlace = keep
		got := boxes(d.LayOut(1000, 400, nil))
		want := []string{"background rect 0,0 1000x400", "node rect 400,100 100x200", "node rect 500,100 100x200"}
		if keep {
			want = []string{"background rect 0,0 1000x400", "node rect 0,100 100x200", "node rect 100,100 100x200"}
		}
		if len(got) != len(want) || got[1] != want[1] || got[2] != want[2] {
			t.Errorf("keepPlace %v: boxes %q, want %q", keep, got, want)
		}
	}
}

// TestDiagramSinkShapes states that a shape whose negative z-order offset
// reaches past the first of its siblings moves under every shape of the
// diagram, its box made relative to the diagram's.
func TestDiagramSinkShapes(t *testing.T) {
	lane := &DiagramShape{Name: "lane", X: 5, Y: 6, W: 10, H: 10, zoff: -999}
	label := &DiagramShape{Name: "label", X: 1, Y: 1, W: 4, H: 4}
	root := &DiagramShape{Group: true, Kids: []*DiagramShape{
		{Name: "tree", Group: true, Kids: []*DiagramShape{{Name: "box", W: 3, H: 3}}},
		{Name: "lanes", Group: true, X: 100, Y: 200, Kids: []*DiagramShape{label, lane}},
	}}
	sortByZOrder(root, 0)
	sinkShapes(root)
	if root.Kids[0] != lane || lane.X != 105 || lane.Y != 206 {
		t.Fatalf("first kid %q at %d,%d, want the lane at 105,206", root.Kids[0].Name, root.Kids[0].X, root.Kids[0].Y)
	}
	if lanes := root.Kids[2]; len(lanes.Kids) != 1 || lanes.Kids[0] != label {
		t.Errorf("the lanes group holds %d kids, want the label alone", len(lanes.Kids))
	}
}

// TestDiagramHierarchyColumnSide states that a hierarchy whose top
// container is a column (hierChild linDir fromT) sits on the side of its
// box its chAlign names, before the drawing is centred.
func TestDiagramHierarchyColumnSide(t *testing.T) {
	for _, c := range []struct {
		align string
		want  string
	}{{"l", "M 0,0 2000x1000"}, {"r", "M 12400,0 2000x1000"}, {"", "M 6200,0 2000x1000"}} {
		param := ""
		if c.align != "" {
			param = `<dgm:param type="chAlign" val="` + c.align + `"/>`
		}
		layout := strings.Replace(hierLayout(`<dgm:alg type="hierRoot"/>`, `<dgm:alg type="hierChild"/>`, ""),
			`<dgm:alg type="hierChild"/><dgm:shape/><dgm:constrLst>`,
			`<dgm:alg type="hierChild"><dgm:param type="linDir" val="fromT"/>`+param+`</dgm:alg><dgm:shape/><dgm:constrLst>`, 1)
		d := ParseDiagram(mustParse(t, hierData([]hierNode{{"M", -1, false}}, false)), mustParse(t, layout), nil, nil)
		d.keepPlace = true
		var got []string
		compBoxes(d.LayOut(14400, 1000, nil), 0, 0, &got)
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("chAlign %q: %q, want %q", c.align, got, c.want)
		}
	}
}

// TestDiagramSnakeOverhang states how a snake lays out composite nodes
// whose kids reach past their box: the scale fits the nodes at the length
// their kids reach to and the spacing the constraints give, and the nodes
// then stand the spacing taken again from their scaled length apart,
// counted from where their kids end.
func TestDiagramSnakeOverhang(t *testing.T) {
	layout := `<dgm:alg type="snake"><dgm:param type="off" val="ctr"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="comp" refType="w"/><dgm:constr type="h" for="ch" forName="comp" refType="h"/>` +
		`<dgm:constr type="sp" refType="h" refFor="ch" refForName="comp" op="equ" fact="0.1"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="comp"><dgm:alg type="composite"><dgm:param type="ar" val="3"/></dgm:alg><dgm:shape/>` +
		`<dgm:constrLst><dgm:constr type="t" for="ch" forName="lvl" refType="h" fact="0.13"/><dgm:constr type="h" for="ch" forName="lvl" refType="h" fact="0.9"/>` +
		`<dgm:constr type="w" for="ch" forName="lvl" refType="w"/></dgm:constrLst>` +
		`<dgm:layoutNode name="lvl"><dgm:alg type="tx"/><dgm:shape type="rect"/><dgm:presOf axis="self"/></dgm:layoutNode></dgm:layoutNode></dgm:forEach>`
	d := ParseDiagram(mustParse(t, pyramidData("a", "b", "c")), mustParse(t, diagramLayout(layout)), nil, nil)
	d.keepPlace = true
	var comps []*DiagramShape
	for _, k := range d.LayOut(6096000, 5418000, nil).Kids {
		if k.Name == "comp" {
			comps = append(comps, k)
		}
	}
	if len(comps) != 3 {
		t.Fatalf("%d composites, want 3", len(comps))
	}
	h := float64(comps[0].H)
	// Nodes of the frame's width and a third of it tall (ar 3), 1.03 of
	// that to their kids' foot, and two gaps of 0.1 of the frame's height
	// fill the frame at the scale sc.
	sc := 5418000 / (3*1.03*2032000 + 2*541800)
	if want := 2032000 * sc; math.Abs(h-want) > 2000 {
		t.Errorf("node height %v, want %v", h, want)
	}
	if pitch, want := float64(comps[1].Y-comps[0].Y), 1.13*h; math.Abs(pitch-want) > 2000 {
		t.Errorf("pitch %v, want %v (1.03 h and 0.1 h)", pitch, want)
	}
}

// targetRow is target3's first row: a circle twice a user-defined
// variable the composite sets for itself wide, as tall as wide, in the
// middle of the box's height, and a bar from the circle's centre, past a
// spacer that lays no shape out, to the box's right edge.
const targetRow = `<dgm:alg type="composite"/><dgm:shape/><dgm:constrLst>` +
	`<dgm:constr type="userA" refType="w" fact="0.3"/>` +
	`<dgm:constr type="w" for="ch" forName="circle" refType="userA" fact="2"/>` +
	`<dgm:constr type="h" for="ch" forName="circle" refType="w" refFor="ch" refForName="circle" op="equ"/>` +
	`<dgm:constr type="l" for="ch" forName="circle"/><dgm:constr type="ctrY" for="ch" forName="circle" refType="h" fact="0.5"/>` +
	`<dgm:constr type="l" for="ch" forName="space" refType="ctrX" refFor="ch" refForName="circle"/><dgm:constr type="w" for="ch" forName="space"/>` +
	`<dgm:constr type="l" for="ch" forName="bar" refType="r" refFor="ch" refForName="space"/><dgm:constr type="r" for="ch" forName="bar" refType="w"/>` +
	`<dgm:constr type="h" for="ch" forName="bar" refType="h" refFor="ch" refForName="circle"/><dgm:constr type="t" for="ch" forName="bar"/></dgm:constrLst>` +
	`<dgm:layoutNode name="circle"><dgm:shape type="ellipse"/></dgm:layoutNode><dgm:layoutNode name="space"><dgm:alg type="sp"/><dgm:shape/></dgm:layoutNode>` +
	`<dgm:layoutNode name="bar"><dgm:shape type="rect"/></dgm:layoutNode>`

// TestDiagramCompositeSetsItsOwnUserVariable states a user-defined
// variable a composite sets for itself (21.4.7.21 userA refType w): a
// length its kids refer to, here 0.3 of the 1000-wide box: a circle 600
// wide.
func TestDiagramCompositeSetsItsOwnUserVariable(t *testing.T) {
	d := ParseDiagram(mustParse(t, withPresNames(diagramData("a"), 1, "circle", "space", "bar")), mustParse(t, diagramLayout(targetRow)), nil, nil)
	d.keepPlace = true
	got := strings.Join(boxes(d.LayOut(1000, 1000, nil)), "; ")
	if want := "circle ellipse 0,300 600x600"; !strings.Contains(got, want) {
		t.Errorf("boxes %q, want %q among them", got, want)
	}
}

// TestDiagramCompositeKeepsATiedKidRound states a composite kid whose
// height its constraints set equal to its width: when the box cuts the
// height, the width follows (target3's circles stay round), and what
// refers to the kid, through a spacer that lays no shape out, reads the
// box it takes. PowerPoint saves bnc862510_5's circle 160 points square in
// a 160-point row, the bar from its centre.
func TestDiagramCompositeKeepsATiedKidRound(t *testing.T) {
	d := ParseDiagram(mustParse(t, withPresNames(diagramData("a"), 1, "circle", "space", "bar")), mustParse(t, diagramLayout(targetRow)), nil, nil)
	d.keepPlace = true
	got := strings.Join(boxes(d.LayOut(1000, 300, nil)), "; ")
	if want := "background rect 0,0 1000x300; circle ellipse 0,0 300x300; bar rect 150,0 850x300"; got != want {
		t.Errorf("boxes\n got %q\nwant %q", got, want)
	}
}
