package mutations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// splitFixture builds the objects of a random tagged form, numbered from 1.
type splitFixture struct {
	rng   *rand.Rand
	objs  []string
	pages []int
	// annots holds the annotations each page lists.
	annots [][]int
	// elems holds the structure elements, and listed those the /ParentTree
	// lists beside the /K entries.
	elems, listed []int
	ids           []string
	// arrays maps each /K array that is an object of its own to its element, 0
	// for one written directly in another's /K.
	arrays map[int]int
}

// splitFixturePages is how many pages a [splitFixture] has.
const splitFixturePages = 7

// add numbers obj.
func (f *splitFixture) add(obj string) int {
	f.objs = append(f.objs, obj)
	return len(f.objs)
}

// one reports true once in n times.
func (f *splitFixture) one(n int) bool { return f.rng.IntN(n) == 0 }

// page returns the object number of one of the pages.
func (f *splitFixture) page() int { return f.pages[f.rng.IntN(len(f.pages))] }

// widget adds a widget of the field at parent to one page, sometimes to two
// and sometimes to none.
func (f *splitFixture) widget(parent int) int {
	num := f.add(fmt.Sprintf("<< /Type /Annot /Subtype /Widget /Rect [0 0 9 9] /Parent %d 0 R >>", parent))
	for range []int{1, 1, 1, 1, 2, 0}[f.rng.IntN(6)] {
		at := f.rng.IntN(len(f.pages))
		f.annots[at] = append(f.annots[at], num)
	}
	return num
}

// field adds a field and the ones below it.
func (f *splitFixture) field(parent string, depth int) int {
	num := f.add("")
	kids := make([]string, 0, 4)
	for range f.rng.IntN(5) {
		kid := 0
		if depth < 3 && f.one(3) {
			kid = f.field(fmt.Sprintf("/Parent %d 0 R", num), depth+1)
		} else {
			kid = f.widget(num)
		}
		kids = append(kids, fmt.Sprintf("%d 0 R", kid))
	}
	if f.one(4) {
		// A field that is a widget as well.
		at := f.rng.IntN(len(f.pages))
		f.annots[at] = append(f.annots[at], num)
	}
	array := "[" + strings.Join(kids, " ") + "]"
	if f.one(3) {
		array = fmt.Sprintf("%d 0 R", f.add(array))
	}
	f.objs[num-1] = fmt.Sprintf("<< /FT /Tx /T (f%d) %s /Kids %s >>", num, parent, array)
	return num
}

// kid returns one entry of the /K of the element parent, whose /Pg is own, 0
// for none.
func (f *splitFixture) kid(parent, own, depth int) string {
	switch f.rng.IntN(12) {
	case 0:
		return fmt.Sprintf("<< /Type /MCR /Pg %d 0 R /MCID 1 >>", f.page())
	case 1:
		return "<< /Type /MCR /MCID 2 >>"
	case 2, 3:
		at := f.rng.IntN(len(f.pages))
		annot := f.add("<< /Type /Annot /Subtype /Text /Rect [0 0 9 9] >>")
		if !f.one(4) {
			f.annots[at] = append(f.annots[at], annot)
		}
		if f.one(2) {
			return fmt.Sprintf("<< /Type /OBJR /Pg %d 0 R /Obj %d 0 R >>", f.pages[at], annot)
		}
		return fmt.Sprintf("<< /Type /OBJR /Obj %d 0 R >>", annot)
	case 4, 5:
		if own != 0 {
			return "3"
		}
	case 6:
		if depth < 5 {
			return f.elem(parent, depth+1, true)
		}
	}
	if depth < 5 {
		return f.elem(parent, depth+1, false)
	}
	return "null"
}

// elem adds an element below parent and returns what lists it: a reference, or
// the element itself when direct is set.
func (f *splitFixture) elem(parent, depth int, direct bool) string {
	num := parent
	if !direct {
		num = f.add("")
		f.elems = append(f.elems, num)
	}
	own := 0
	var b strings.Builder
	b.WriteString("<< /Type /StructElem /S /" + []string{"P", "Sect", "TD", "Span"}[f.rng.IntN(4)])
	switch {
	case f.one(12) && len(f.elems) > 1:
		// A parent that does not list the element.
		fmt.Fprintf(&b, " /P %d 0 R", f.elems[f.rng.IntN(len(f.elems))])
	case !f.one(12):
		fmt.Fprintf(&b, " /P %d 0 R", parent)
	}
	if f.one(3) {
		own = f.page()
		fmt.Fprintf(&b, " /Pg %d 0 R", own)
	}
	if f.one(10) {
		id := fmt.Sprintf("id%d", len(f.ids))
		f.ids = append(f.ids, fmt.Sprintf("(%s) %d 0 R", id, num))
		fmt.Fprintf(&b, " /ID (%s)", id)
	}
	if f.one(12) && len(f.elems) > 1 {
		fmt.Fprintf(&b, " /Ref [%d 0 R %d 0 R]", f.elems[f.rng.IntN(len(f.elems))], f.elems[f.rng.IntN(len(f.elems))])
	}
	if !direct && f.one(6) {
		f.listed = append(f.listed, num)
	}
	count := f.rng.IntN(4)
	if depth < 2 {
		count = 1 + f.rng.IntN(2*structIndexedKids)
	}
	if depth > 2 && f.one(2) {
		count = 0
	}
	kids := make([]string, 0, count)
	for range count {
		kids = append(kids, f.kid(num, own, depth))
	}
	switch {
	case count == 1 && f.one(2):
		fmt.Fprintf(&b, " /K %s", kids[0])
	case count > 0 && f.one(3):
		array := f.add("[" + strings.Join(kids, " ") + "]")
		f.arrays[array] = 0
		if !direct {
			f.arrays[array] = num
		}
		fmt.Fprintf(&b, " /K %d 0 R", array)
	case count > 0:
		fmt.Fprintf(&b, " /K [%s]", strings.Join(kids, " "))
	}
	b.WriteString(" >>")
	if direct {
		return b.String()
	}
	f.objs[num-1] = b.String()
	return fmt.Sprintf("%d 0 R", num)
}

// newSplitFixture builds the document of seed.
func newSplitFixture(seed uint64) ([]byte, *splitFixture) {
	f := &splitFixture{rng: rand.New(rand.NewPCG(seed, 7)), annots: make([][]int, splitFixturePages), arrays: make(map[int]int)} //nolint:gosec // A repeatable sequence, not a secret.
	catalog, tree := f.add(""), f.add("")
	for range splitFixturePages {
		f.pages = append(f.pages, f.add(""))
	}
	root := f.add("")

	top := []string{f.elem(root, 0, false)}
	for range f.rng.IntN(3) {
		top = append(top, f.elem(root, 1, false))
	}
	// Elements the /ParentTree or the /IDTree alone reaches.
	for range f.rng.IntN(4) {
		first := len(f.objs) + 1
		f.elem(root, 3, false)
		f.listed = append(f.listed, first)
	}
	fields := make([]string, 0, 8)
	for range f.rng.IntN(8) {
		if f.one(3) {
			// A field that is its only widget.
			num := f.add(fmt.Sprintf("<< /FT /Tx /T (w%d) /Type /Annot /Subtype /Widget /Rect [0 0 9 9] >>", len(f.objs)))
			at := f.rng.IntN(len(f.pages))
			f.annots[at] = append(f.annots[at], num)
			fields = append(fields, fmt.Sprintf("%d 0 R", num))
			continue
		}
		fields = append(fields, fmt.Sprintf("%d 0 R", f.field("", 0)))
	}
	form := f.add(fmt.Sprintf("<< /Fields [%s] /DA (/F 9 Tf) >>", strings.Join(fields, " ")))

	kids := make([]string, len(f.pages))
	for i, page := range f.pages {
		kids[i] = fmt.Sprintf("%d 0 R", page)
		annots := make([]string, len(f.annots[i]))
		for j, annot := range f.annots[i] {
			annots[j] = fmt.Sprintf("%d 0 R", annot)
		}
		f.objs[page-1] = fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 9 9] /StructParents %d /Annots [%s] >>", tree, i, strings.Join(annots, " "))
	}
	nums := make([]string, 0, len(f.listed))
	for i, elem := range f.listed {
		nums = append(nums, fmt.Sprintf("%d [%d 0 R null]", i, elem))
	}
	f.objs[root-1] = fmt.Sprintf("<< /Type /StructTreeRoot /K [%s] /ParentTree << /Nums [%s] >> /IDTree << /Names [%s] >> >>",
		strings.Join(top, " "), strings.Join(nums, " "), strings.Join(f.ids, " "))
	f.objs[tree-1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(kids), strings.Join(kids, " "))
	f.objs[catalog-1] = fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R /StructTreeRoot %d 0 R /AcroForm %d 0 R >>", tree, root, form)
	return objsPDF(f.objs...), f
}

// openSplitSource opens a document and returns it as a source of splits.
func openSplitSource(t *testing.T, data []byte) (*document.Document, *SplitSource) {
	t.Helper()
	ctx := context.Background()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		t.Fatalf("ResolvePages: %v", err)
	}
	return doc, NewSplitSource(doc, pages)
}

// TestSplitSource_PlansWhatTheWholeDocumentGives pins that a split planned from
// the index of a document copies, for every structure element, every form field
// and every entry of the tree root, what a walk of the whole document gives,
// whatever pages it takes.
func TestSplitSource_PlansWhatTheWholeDocumentGives(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	long, dropped, repointed, fields := 0, 0, 0, 0
	for seed := range uint64(40) {
		data, fixture := newSplitFixture(seed)
		doc, src := openSplitSource(t, data)
		index, err := src.structIndex(ctx)
		if err != nil {
			t.Fatalf("seed %d: structIndex: %v", seed, err)
		}
		form, err := src.formIndex(ctx)
		if err != nil {
			t.Fatalf("seed %d: formIndex: %v", seed, err)
		}
		if !index.regular || !form.regular {
			t.Fatalf("seed %d: structure regular %t, form regular %t, want both", seed, index.regular, form.regular)
		}
		long += len(index.lists)

		for range 6 {
			var pages []*document.Page
			for _, page := range src.pages {
				if fixture.one(3) {
					pages = append(pages, page)
				}
			}
			if len(pages) == 0 {
				pages = src.pages[:1]
			}
			kept := pageObjectNums(pages)
			_, late, got, err := src.copyPlan(ctx, doc.Fork(), pages, kept)
			if err != nil {
				t.Fatalf("seed %d: copyPlan: %v", seed, err)
			}
			whole, want, err := pageCopyPlan(ctx, doc.Fork(), src.pages, pages, src.leftOut(kept), bakeTagged)
			if err != nil {
				t.Fatalf("seed %d: pageCopyPlan: %v", seed, err)
			}

			for num := 1; num <= len(fixture.objs); num++ {
				gotObj, gotPatched := got.view.Pending()[num]
				if !gotPatched {
					gotObj, gotPatched = late(num)
				}
				wantObj, wantPatched := whole[num]
				isElem := slices.Contains(fixture.elems, num)
				if owner, isArray := fixture.arrays[num]; isArray && !want.prune.kept(owner) {
					// The array of an element that goes is never copied.
					continue
				}
				if gotPatched != wantPatched || !reflect.DeepEqual(gotObj, wantObj) {
					t.Fatalf("seed %d, pages %v: object %d is copied as %v (patched %t), want %v (patched %t)",
						seed, slices.Sorted(maps.Keys(kept)), num, gotObj, gotPatched, wantObj, wantPatched)
				}
				if isElem && got.prune.kept(num) != want.prune.kept(num) {
					t.Fatalf("seed %d: element %d kept %t, want %t", seed, num, got.prune.kept(num), want.prune.kept(num))
				}
				_, walked := got.prune.memo[num]
				switch {
				case !gotPatched:
				case isElem && !walked && wantObj == ast.PdfNull{}:
					dropped++
				case isElem && !walked:
					repointed++
				case !isElem:
					fields++
				}
			}
			if !reflect.DeepEqual(got.top, want.top) || !reflect.DeepEqual(got.ids, want.ids) || got.nextKey != want.nextKey {
				t.Fatalf("seed %d: top %v, ids %v, next key %d, want %v, %v, %d", seed, got.top, got.ids, got.nextKey, want.top, want.ids, want.nextKey)
			}
			for key, value := range want.parentTree {
				if g, w := got.carriedValue(ctx, value), want.carriedValue(ctx, value); !reflect.DeepEqual(g, w) {
					t.Fatalf("seed %d: /ParentTree entry %d carried as %v, want %v", seed, key, g, w)
				}
			}
		}
	}
	if long == 0 || dropped == 0 || repointed == 0 || fields == 0 {
		t.Errorf("the fixtures hold %d long /K arrays, %d elements dropped and %d given another parent unwalked, %d fields patched: want some of each", long, dropped, repointed, fields)
	}
}

// TestSplitSource_IrregularTreesAreWalkedWhole pins that a tree or a form
// naming one object twice is not answered from the index.
func TestSplitSource_IrregularTreesAreWalkedWhole(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, shared := openSplitSource(t, sharedKArrayPDF())
	structure, err := shared.structIndex(ctx)
	if err != nil {
		t.Fatalf("structIndex: %v", err)
	}
	if structure.regular {
		t.Error("a /K array named three times reads as regular")
	}

	_, repeated := openSplitSource(t, objsPDF(
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 4 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< /FT /Tx /T (twice) >>",
	))
	form, err := repeated.formIndex(ctx)
	if err != nil {
		t.Fatalf("formIndex: %v", err)
	}
	if form.regular {
		t.Error("a field named twice reads as regular")
	}
}

// TestSplitSource_CancelledReadLeavesNothing pins that a split whose context is
// done leaves no half-read index to the next one.
func TestSplitSource_CancelledReadLeavesNothing(t *testing.T) {
	t.Parallel()

	data, _ := newSplitFixture(1)
	doc, src := openSplitSource(t, data)
	done, cancel := context.WithCancel(context.Background())
	cancel()
	write := func(ctx context.Context, src *SplitSource) ([]byte, error) {
		var out bytes.Buffer
		err := Split(ctx, doc.Fork(), src, []int{2, 4}, &out, "", false, CompactOptions{}, DefaultSplitBookmarkConfig(), nil, nil)
		return out.Bytes(), err
	}
	if _, err := write(done, src); !errors.Is(err, context.Canceled) {
		t.Fatalf("a split under a done context returned %v, want context.Canceled", err)
	}
	got, err := write(context.Background(), src)
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	_, fresh := openSplitSource(t, data)
	want, err := write(context.Background(), fresh)
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Error("the split after a cancelled one differs from a first split")
	}
}
