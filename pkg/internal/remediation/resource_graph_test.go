package remediation

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// graphPDF writes the objects of a file whose first is the catalog and second
// the page tree root. A string opening with "stream " is a stream whose
// dictionary entries and data a "|" parts.
func graphPDF(objs []string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		if rest, ok := strings.CutPrefix(obj, "stream "); ok {
			dict, data, _ := strings.Cut(rest, "|")
			obj = fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
		}
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n\r\n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, start)
	return []byte(b.String())
}

// sharedFormsPDF is pages pages naming the same forms forms, each a stream
// with resources of its own. With alone, every page states a graphics state
// of its own beside them, and otherwise the pages share one /Resources and
// the first form applies the only one.
func sharedFormsPDF(pages, forms int, alone bool) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	var names strings.Builder
	for i := range forms {
		entries, data := "", "0 0 5 5 re f"
		if i == 0 && !alone {
			entries, data = "/ExtGState << /H << /ca 0.5 >> >>", "/H gs 0 0 5 5 re f"
		}
		objs = append(objs, fmt.Sprintf("stream /Subtype /Form /BBox [0 0 9 9] /Resources << %s >>|%s", entries, data))
		fmt.Fprintf(&names, "/F%d %d 0 R ", i, len(objs))
	}
	objs = append(objs, "<< "+names.String()+">>")
	xobjects := len(objs)
	objs = append(objs, fmt.Sprintf("<< /XObject %d 0 R >>", xobjects))
	shared := len(objs)
	var kids strings.Builder
	for range pages {
		res, data := fmt.Sprintf("%d 0 R", shared), "/F0 Do"
		if alone {
			res, data = fmt.Sprintf("<< /XObject %d 0 R /ExtGState << /P << /ca 0.5 >> >> >>", xobjects), "/P gs 0 0 9 9 re f"
		}
		objs = append(objs, "stream |"+data,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Contents %d 0 R /Resources %s >>", len(objs)+1, res))
		fmt.Fprintf(&kids, "%d 0 R ", len(objs))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
	return graphPDF(objs)
}

// changesOf returns what [changeOpaque] does of the pages of data.
func changesOf(t *testing.T, data []byte) ([][]int, *resourceGraph) {
	t.Helper()
	doc, _ := newTestDoc(t, data)
	pages, err := pagesOf(context.Background(), doc)
	if err != nil {
		t.Fatal(err)
	}
	change, err := changeOpaque(context.Background(), doc, len(pages), 1<<20, nil)
	if err != nil {
		t.Fatal(err)
	}
	return change.sets, change.graph
}

// TestResourceGraphReadsSharedObjectsOnce pins that what pages share costs its
// size once and not once a page: of 40 pages naming the same 30 forms, each
// content is read once, and each object is one node, whether the pages change
// together or each on its own.
func TestResourceGraphReadsSharedObjectsOnce(t *testing.T) {
	t.Parallel()
	const pages, forms = 40, 30
	for _, alone := range []bool{false, true} {
		sets, graph := changesOf(t, sharedFormsPDF(pages, forms, alone))
		want := 1
		if alone {
			want = pages
		}
		if len(sets) != want {
			t.Fatalf("alone %v: %d sets of pages, want %d", alone, len(sets), want)
		}
		for _, set := range sets {
			graph.applied(context.Background(), set)
		}
		if graph.reads != pages+forms {
			t.Errorf("alone %v: %d contents read, want %d", alone, graph.reads, pages+forms)
		}
		links := 0
		for _, n := range graph.nodes {
			links += len(n.next)
		}
		if most := 4 * (pages + forms); len(graph.nodes) > most || links > most {
			t.Errorf("alone %v: %d nodes and %d links, want at most %d", alone, len(graph.nodes), links, most)
		}
	}
}

// TestOpaqueWalkVisitsSharedDictionariesOnce pins that a walk leaves a
// resource dictionary it has been through, unless it comes back to it nearer
// the page, where [maxTransparencyResourceDepth] lets it go further.
func TestOpaqueWalkVisitsSharedDictionariesOnce(t *testing.T) {
	t.Parallel()
	walk := &opaqueWalk{}
	dict := ast.PdfIndirectRef{ObjectNum: 7}
	for _, step := range []struct {
		kind  resourceKind
		obj   ast.PdfObject
		depth int
		done  bool
	}{
		{xobjectsNode, dict, 3, false},
		{xobjectsNode, dict, 3, true},
		{xobjectsNode, dict, 5, true},
		{xobjectsNode, dict, 1, false},
		{xobjectsNode, dict, 2, true},
		{fontsNode, dict, 2, false},
		{xobjectsNode, ast.PdfDict{}, 2, false},
		{xobjectsNode, ast.PdfDict{}, 2, false},
	} {
		if got := walk.done(step.kind, step.obj, step.depth); got != step.done {
			t.Errorf("%v at depth %d: done %v, want %v", step.obj, step.depth, got, step.done)
		}
	}
}

// TestResourceGraphSets pins which pages change together. Pages 1 and 3 name
// the form 5, whose graphics state is replaced with it, page 1 through the
// form 4. Pages 2 and 4 inherit /Resources the page tree root states
// directly, replaced with the root. Page 5 names the form 6, which nothing
// replaces, as page 1 does.
func TestResourceGraphSets(t *testing.T) {
	t.Parallel()
	page := func(res string) string {
		return "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] " + res + " >>"
	}
	sets, _ := changesOf(t, graphPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [7 0 R 8 0 R 9 0 R 10 0 R 11 0 R] /Count 5 /Resources << /ExtGState << /G << /CA 0.5 >> >> >> >>",
		"null",
		"stream /Subtype /Form /BBox [0 0 9 9] /Resources << /XObject << /X 5 0 R >> >>|/X Do",
		"stream /Subtype /Form /BBox [0 0 9 9] /Resources << /ExtGState << /G << /ca 0.5 >> >> >>|/G gs",
		"stream /Subtype /Form /BBox [0 0 9 9] /Resources << >>|0 0 9 9 re f",
		page("/Resources << /XObject << /A 4 0 R /B 6 0 R >> >>"),
		page(""),
		page("/Resources << /XObject << /C 5 0 R >> >>"),
		page(""),
		page("/Resources << /XObject << /B 6 0 R >> >>"),
	}))
	if want := [][]int{{0, 2}, {1, 3}}; !slices.EqualFunc(sets, want, slices.Equal) {
		t.Errorf("sets %v, want %v", sets, want)
	}
}

// TestResourceGraphReadsAGlyphProcedureInEachFont pins that a glyph procedure
// stating no resources applies the graphics state each font naming it gives
// it (ISO 32000-1, 9.6.5): the two fonts name the objects 7 and 8 /G, and
// both are applied, while a form stating none, painted wherever its name is
// known, may apply any.
func TestResourceGraphReadsAGlyphProcedureInEachFont(t *testing.T) {
	t.Parallel()
	font := func(state int) string {
		return fmt.Sprintf("<< /Type /Font /Subtype /Type3 /CharProcs << /a 6 0 R >> /Resources << /ExtGState << /G %d 0 R >> >> >>", state)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Resources << /Font << /A 4 0 R /B 5 0 R >> >> >>",
		font(7), font(8),
		"stream |9 0 d0 /G gs 0 0 9 9 re f",
		"<< /ca 0.5 >>", "<< /ca 0.25 >>",
	}
	sets, graph := changesOf(t, graphPDF(objs))
	if len(sets) != 1 {
		t.Fatalf("sets %v, want one", sets)
	}
	s := graph.applied(context.Background(), sets[0])
	if s.all || !s.names["G"] || !s.objects[7] || !s.objects[8] {
		t.Errorf("applied %+v, want /G, 7 and 8", s)
	}
	if graph.reads != 2 {
		t.Errorf("%d contents read, want the page's and the procedure's", graph.reads)
	}

	objs[2] = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Resources << /ExtGState << /S 7 0 R >> /XObject << /F 6 0 R >> >> >>"
	objs[5] = "stream /Subtype /Form /BBox [0 0 9 9]|/G gs 0 0 9 9 re f"
	sets, graph = changesOf(t, graphPDF(objs))
	if len(sets) != 1 || !graph.applied(context.Background(), sets[0]).all {
		t.Errorf("sets %v: a form without resources does not apply any state", sets)
	}
}

// TestOpaqueEntriesReachesInheritedResources pins that a walk told which
// objects to reach repairs what a page inherits through a page tree node
// that is not itself replaced.
func TestOpaqueEntriesReachesInheritedResources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	doc, _ := newTestDoc(t, graphPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /Resources << /XObject << /X 4 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>",
		"stream /Subtype /Form /BBox [0 0 9 9] /Resources << /ExtGState << /G << /ca 0.5 >> >> >>|",
	}))
	pages, err := pagesOf(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	change, err := changeOpaque(ctx, doc, len(pages), 1<<20, nil)
	if err != nil || len(change.sets) != 1 {
		t.Fatalf("sets %v, err %v", change.sets, err)
	}
	alloc := writer.NewObjAllocator(0)
	entries := pageTreeEntries(ctx, alloc, doc, pages)
	n, err := opaqueEntries(ctx, alloc, doc, entries, &opaqueWalk{only: change.graph.changing()})
	if err != nil || n != 1 || alloc.Pending()[4] == nil {
		t.Errorf("%d properties set, object 4 replaced %v, err %v", n, alloc.Pending()[4] != nil, err)
	}
}
