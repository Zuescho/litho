package ooxml

import (
	"fmt"
	"strings"
	"testing"
)

// presData returns a data model of the nodes texts under the document
// point, each presented by the layout node names nodeTree gives (a name,
// then the names of its kids under it), and each transition but the last
// by the names transTree gives, in the order of the list: the points a
// row of composites and transition boxes lays out.
func presData(texts []string, nodeTree, transTree [][]string) string {
	var pts, cxns strings.Builder
	pts.WriteString(`<dgm:pt modelId="0" type="doc"/><dgm:pt modelId="p0" type="pres"><dgm:prSet presAssocID="0" presName="root"/><dgm:spPr/></dgm:pt>`)
	cxns.WriteString(`<dgm:cxn modelId="c0" type="presOf" srcId="0" destId="p0"/>`)
	ord, id := 0, 0
	pres := func(assoc string, tree [][]string) {
		for _, branch := range tree {
			id++
			top := fmt.Sprintf("q%d", id)
			fmt.Fprintf(&pts, `<dgm:pt modelId="%s" type="pres"><dgm:prSet presAssocID="%s" presName="%s"/><dgm:spPr/></dgm:pt>`, top, assoc, branch[0])
			fmt.Fprintf(&cxns, `<dgm:cxn modelId="e%d" type="presParOf" srcId="p0" destId="%s" srcOrd="%d"/>`, id, top, ord)
			ord++
			for j, name := range branch[1:] {
				id++
				fmt.Fprintf(&pts, `<dgm:pt modelId="q%d" type="pres"><dgm:prSet presAssocID="%s" presName="%s"/><dgm:spPr/></dgm:pt>`, id, assoc, name)
				fmt.Fprintf(&cxns, `<dgm:cxn modelId="e%d" type="presParOf" srcId="%s" destId="q%d" srcOrd="%d"/>`, id, top, id, j)
			}
		}
	}
	for i, t := range texts {
		fmt.Fprintf(&pts, `<dgm:pt modelId="n%d"><dgm:prSet/><dgm:spPr/><dgm:t><a:bodyPr/><a:p><a:r><a:t>%s</a:t></a:r></a:p></dgm:t></dgm:pt>`, i, t)
		fmt.Fprintf(&pts, `<dgm:pt modelId="t%d" type="parTrans" cxnId="x%d"/><dgm:pt modelId="s%d" type="sibTrans" cxnId="x%d"><dgm:spPr/></dgm:pt>`, i, i, i, i)
		fmt.Fprintf(&cxns, `<dgm:cxn modelId="x%d" srcId="0" destId="n%d" srcOrd="%d" destOrd="0" parTransId="t%d" sibTransId="s%d"/>`, i, i, i, i, i)
		pres(fmt.Sprintf("n%d", i), nodeTree)
		if i < len(texts)-1 {
			pres(fmt.Sprintf("s%d", i), transTree)
		}
	}
	return `<dgm:dataModel ` + dgmNS + `><dgm:ptLst>` + pts.String() + `</dgm:ptLst><dgm:cxnLst>` + cxns.String() + `</dgm:cxnLst></dgm:dataModel>`
}

// drawn lists the shapes under s that are not groups as "name preset
// x,y wxh", their boxes in the root's coordinates.
func drawn(s *DiagramShape) []string {
	var out []string
	var walk func(s *DiagramShape, x, y int64, depth int)
	walk = func(s *DiagramShape, x, y int64, depth int) {
		for _, k := range s.Kids {
			kx, ky := x+k.X, y+k.Y
			if !k.Group && k.Name != "background" {
				out = append(out, fmt.Sprintf("%s %s %d,%d %dx%d", k.Name, k.Preset(), kx, ky, k.W, k.H))
			}
			if depth < 8 {
				walk(k, kx, ky, depth+1)
			}
		}
	}
	walk(s, 0, 0, 0)
	return out
}

// compositeRow is a row of composites from the left, top aligned, each
// as wide as the row before it scales, holding a tile half its width and
// its full height; bound, when not "", is the composite's own constraint
// on its height.
func compositeRow(bound string) string {
	return `<dgm:alg type="lin"><dgm:param type="nodeVertAlign" val="t"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="compositeNode" refType="w"/><dgm:constr type="h" for="ch" forName="compositeNode" refType="h"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="compositeNode"><dgm:alg type="composite"/><dgm:constrLst>` + bound +
		`<dgm:constr type="w" for="ch" forName="tile" refType="w" fact="0.5"/><dgm:constr type="h" for="ch" forName="tile" refType="h"/></dgm:constrLst>` +
		`<dgm:layoutNode name="tile"><dgm:shape type="rect"/></dgm:layoutNode></dgm:layoutNode></dgm:forEach>`
}

// TestDiagramNodeWithoutShapeIsAGroup states that a layout node that
// states no shape lays its kids out in its own box (21.4.2.19
// layoutNode): each tile half its composite's width, not a share of the
// row.
func TestDiagramNodeWithoutShapeIsAGroup(t *testing.T) {
	data := presData([]string{"a", "b"}, [][]string{{"compositeNode", "tile"}}, nil)
	d := ParseDiagram(mustParse(t, data), mustParse(t, diagramLayout(compositeRow(""))), nil, nil)
	d.keepPlace = true
	got := strings.Join(drawn(d.LayOut(2000, 1000, nil)), "; ")
	want := "tile rect 0,0 500x1000; tile rect 1000,0 500x1000"
	if got != want {
		t.Errorf("shapes\n got %q\nwant %q", got, want)
	}
}

// TestDiagramLinearHoldsOwnBound states that a linear kid's own lte
// constraint between its height and its width bounds the box the row
// gives it (21.4.2.6 constr op lte): composites 1000 wide and at most
// half as tall.
func TestDiagramLinearHoldsOwnBound(t *testing.T) {
	data := presData([]string{"a", "b"}, [][]string{{"compositeNode", "tile"}}, nil)
	layout := compositeRow(`<dgm:constr type="h" refType="w" op="lte" fact="0.5"/>`)
	d := ParseDiagram(mustParse(t, data), mustParse(t, diagramLayout(layout)), nil, nil)
	d.keepPlace = true
	got := strings.Join(drawn(d.LayOut(2000, 1000, nil)), "; ")
	want := "tile rect 0,0 500x500; tile rect 1000,0 500x500"
	if got != want {
		t.Errorf("shapes\n got %q\nwant %q", got, want)
	}
}

// TestDiagramLinearSpacerNodeStandsInLine states that a spacer layout
// node named sibTrans, which the row's constraint sizes, takes its
// length where it stands (21.4.2.6 constr forName sibTrans): after each
// transition box, not as a gap between every two kids. Three nodes, two
// boxes 0.2 of a node and two spacers -0.1 of one fill 3.2 nodes.
func TestDiagramLinearSpacerNodeStandsInLine(t *testing.T) {
	data := presData([]string{"a", "b", "c"}, [][]string{{"node"}}, [][]string{{"box"}, {"sibTrans"}})
	layout := `<dgm:alg type="lin"/><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="node" refType="w"/>` +
		`<dgm:constr type="w" for="ch" forName="box" refType="w" refFor="ch" refForName="node" fact="0.2"/>` +
		`<dgm:constr type="w" for="ch" forName="sibTrans" refType="w" refFor="ch" refForName="node" fact="-0.1"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:shape type="rect"/></dgm:layoutNode>` +
		`<dgm:forEach axis="followSib" ptType="sibTrans" cnt="1"><dgm:layoutNode name="box"><dgm:shape type="ellipse"/></dgm:layoutNode>` +
		`<dgm:layoutNode name="sibTrans"><dgm:alg type="sp"/><dgm:shape/></dgm:layoutNode></dgm:forEach></dgm:forEach>`
	d := ParseDiagram(mustParse(t, data), mustParse(t, diagramLayout(layout)), nil, nil)
	d.keepPlace = true
	got := strings.Join(drawn(d.LayOut(3200, 1000, nil)), "; ")
	want := "node rect 0,0 1000x1000; box ellipse 1000,0 200x1000; node rect 1100,0 1000x1000; box ellipse 2100,0 200x1000; node rect 2200,0 1000x1000"
	if got != want {
		t.Errorf("shapes\n got %q\nwant %q", got, want)
	}
}

// TestDiagramLinearLengthsByOtherNodes states hProcess7's transition
// column (21.4.2.6 constr refFor ch and des, refForName): the row sets,
// for its descendants, a connector 0.2 of a composite wide and as tall as
// wide and a spacer half a composite tall; the column is as wide as the
// connector. The composites, 2000 wide before the row scales, end 1000
// wide; the column is 200 wide, its connector 200 square, half a
// composite down.
func TestDiagramLinearLengthsByOtherNodes(t *testing.T) {
	data := presData([]string{"a", "b"}, [][]string{{"compositeNode", "tile"}}, [][]string{{"procSp", "vSp1", "conn"}})
	layout := `<dgm:alg type="lin"><dgm:param type="nodeVertAlign" val="t"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="compositeNode" refType="w"/><dgm:constr type="h" for="ch" forName="compositeNode" refType="h"/>` +
		`<dgm:constr type="w" for="des" forName="conn" refType="w" refFor="ch" refForName="compositeNode" fact="0.2"/>` +
		`<dgm:constr type="h" for="des" forName="conn" refType="w" refFor="des" refForName="conn"/>` +
		`<dgm:constr type="h" for="des" forName="vSp1" refType="w" refFor="ch" refForName="compositeNode" fact="0.5"/>` +
		`<dgm:constr type="w" for="ch" forName="procSp" refType="w" refFor="des" refForName="conn" op="equ"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="compositeNode"><dgm:alg type="composite"/><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="tile" refType="w"/><dgm:constr type="h" for="ch" forName="tile" refType="w"/></dgm:constrLst>` +
		`<dgm:layoutNode name="tile"><dgm:shape type="rect"/></dgm:layoutNode></dgm:layoutNode>` +
		`<dgm:forEach axis="followSib" ptType="sibTrans" cnt="1"><dgm:layoutNode name="procSp"><dgm:alg type="lin"><dgm:param type="linDir" val="fromT"/></dgm:alg><dgm:shape/>` +
		`<dgm:constrLst><dgm:constr type="w" for="ch" forName="conn" refType="w"/><dgm:constr type="w" for="ch" forName="vSp1" refType="w"/></dgm:constrLst>` +
		`<dgm:layoutNode name="vSp1"><dgm:alg type="sp"/><dgm:shape/></dgm:layoutNode><dgm:layoutNode name="conn"><dgm:shape type="triangle"/></dgm:layoutNode>` +
		`</dgm:layoutNode></dgm:forEach></dgm:forEach>`
	d := ParseDiagram(mustParse(t, data), mustParse(t, diagramLayout(layout)), nil, nil)
	d.keepPlace = true
	got := strings.Join(drawn(d.LayOut(2200, 1000, nil)), "; ")
	want := "tile rect 0,0 1000x1000; conn triangle 1000,500 200x200; tile rect 1200,0 1000x1000"
	if got != want {
		t.Errorf("shapes\n got %q\nwant %q", got, want)
	}
}

// TestDiagramLinearValueLengths states a linear layout's length of a
// value (21.4.2.6 constr val): millimetres, a negative spacer overlapping
// the kids it parts, scaled with them, as chevron2 sets its rows -14.88
// millimetres apart. Three nodes of the column's height with two spacers
// of -5 millimetres fill 3 heights less 360000 EMU.
func TestDiagramLinearValueLengths(t *testing.T) {
	data := presData([]string{"a", "b", "c"}, [][]string{{"node"}}, [][]string{{"sp"}})
	layout := `<dgm:alg type="lin"><dgm:param type="linDir" val="fromT"/></dgm:alg><dgm:shape/><dgm:constrLst>` +
		`<dgm:constr type="h" for="ch" forName="node" refType="h"/><dgm:constr type="h" for="ch" forName="sp" val="-5"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:shape type="rect"/></dgm:layoutNode>` +
		`<dgm:forEach axis="followSib" ptType="sibTrans" cnt="1"><dgm:layoutNode name="sp"><dgm:alg type="sp"/><dgm:shape/></dgm:layoutNode></dgm:forEach></dgm:forEach>`
	d := ParseDiagram(mustParse(t, data), mustParse(t, diagramLayout(layout)), nil, nil)
	d.keepPlace = true
	got := strings.Join(drawn(d.LayOut(500000, 1000000, nil)), "; ")
	want := "node rect 0,0 500000x378787; node rect 0,310606 500000x378787; node rect 0,621212 500000x378787"
	if got != want {
		t.Errorf("shapes\n got %q\nwant %q", got, want)
	}
}

// TestDiagramCopiesKeepTheirOwnLine states that each copy of one layout
// shape takes the line of its own data point (21.4.3.7 pt spPr): of three
// nodes laid out by one layout node, the second states a line and the two
// others none, as PowerPoint outlines that node alone.
func TestDiagramCopiesKeepTheirOwnLine(t *testing.T) {
	data := presData([]string{"a", "b", "c"}, [][]string{{"node"}}, nil)
	data = strings.Replace(data, `<dgm:pt modelId="n1"><dgm:prSet/><dgm:spPr/>`,
		`<dgm:pt modelId="n1"><dgm:prSet/><dgm:spPr><a:ln><a:solidFill><a:srgbClr val="1F3864"/></a:solidFill></a:ln></dgm:spPr>`, 1)
	// Each node presents its point (presOf), q1 to q3 in order.
	data = strings.Replace(data, `</dgm:cxnLst>`, `<dgm:cxn modelId="o0" type="presOf" srcId="n0" destId="q1"/>`+
		`<dgm:cxn modelId="o1" type="presOf" srcId="n1" destId="q2"/><dgm:cxn modelId="o2" type="presOf" srcId="n2" destId="q3"/></dgm:cxnLst>`, 1)
	layout := `<dgm:alg type="lin"/><dgm:shape/><dgm:constrLst><dgm:constr type="w" for="ch" forName="node" refType="w"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:shape type="rect"/></dgm:layoutNode></dgm:forEach>`
	d := ParseDiagram(mustParse(t, data), mustParse(t, diagramLayout(layout)), nil, nil)
	d.keepPlace = true
	var got []bool
	var walk func(s *DiagramShape, depth int)
	walk = func(s *DiagramShape, depth int) {
		for _, k := range s.Kids {
			if k.Name == "node" {
				got = append(got, k.LineSpPr.Child(NSA, "ln") != nil)
			}
			if depth < 8 {
				walk(k, depth+1)
			}
		}
	}
	walk(d.LayOut(3000, 1000, nil), 0)
	if want := []bool{false, true, false}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("nodes with a line %v, want %v", got, want)
	}
}
