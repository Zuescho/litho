package typeset

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestFinish_MakesTheStructureElementsAsTheFileIsWritten checks that a
// tagged document's end queues none of its structure elements nor its
// parent tree: the file makes each when it reaches its number, so the
// dictionaries of a large tree are never held together.
func TestFinish_MakesTheStructureElementsAsTheFileIsWritten(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const n = 200
	root := &StructElem{Role: "Document"}
	w := newDocWriter(ctx, Options{}, Version17, true)
	w.heights = []float64{100}
	w.st.addPage()
	for i := range n {
		p := &StructElem{Role: "P"}
		root.Kids = append(root.Kids, p)
		w.st.addMCID(0, p, i)
	}
	trailer, err := w.finish(ctx, &Document{Structure: root}, "litho", func(d Dest) Dest { return d })
	if err != nil {
		t.Fatal(err)
	}
	alloc, _, err := w.final(ctx, trailer)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(alloc.Pending()); got >= n {
		t.Errorf("the file holds %d objects before it is written, want fewer than the %d elements", got, n)
	}
	made := 0
	for _, r := range w.made {
		made += r.Count
	}
	if made != n+2 {
		t.Fatalf("%d objects made as the file is written, want the %d elements and the parent tree", made, n+2)
	}
	// The element after the root is the first paragraph: its parent is the
	// root, numbered right after the page tree, the page and the
	// StructTreeRoot.
	obj, err := w.made[0].Object(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := obj.(ast.PdfDict)
	if d["S"] != ast.PdfName("P") || d["P"] != (ast.PdfIndirectRef{ObjectNum: 4}) || d["K"] == nil {
		t.Errorf("element 1 = %v, want a P under object 4 with its MCID", obj)
	}
}
