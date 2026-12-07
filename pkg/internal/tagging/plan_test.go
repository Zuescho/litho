package tagging

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/plugins"
)

// countingFilter is a filter plugin that hands its data back as it is and
// counts, by the data, how many times each stream was decoded.
type countingFilter struct {
	mu    sync.Mutex
	reads map[string]int
}

func (*countingFilter) FilterName() string { return "CountDecode" }

func (c *countingFilter) Decode(data []byte, _ map[string]any) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads[string(data)]++
	return slices.Clone(data), nil
}

// countedPagesDoc returns pagesPDF(contents) with every content stream
// filtered through a [countingFilter], which it returns, and the pages
// listed in the order kids names them, 0-based indices into contents; nil
// kids lists each page once in order.
func countedPagesDoc(t *testing.T, contents []string, kids []int) (*document.Document, *countingFilter) {
	t.Helper()
	ctx := context.Background()
	n := len(contents)
	fontObj := 3 + n
	if kids == nil {
		for i := range contents {
			kids = append(kids, i)
		}
	}
	refs := make([]string, len(kids))
	for i, k := range kids {
		refs[i] = fmt.Sprintf("%d 0 R", 3+k)
	}
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(refs, " "), len(kids))}
	for i := range contents {
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "+
			"/Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>", fontObj, fontObj+1+i))
	}
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for _, c := range contents {
		objs = append(objs, fmt.Sprintf("<< /Length %d /Filter /CountDecode >>\nstream\n%s\nendstream", len(c), c))
	}
	data := assemblePDF(objs)
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	counter := &countingFilter{reads: make(map[string]int)}
	doc.Filters = filter.NewDecoder([]plugins.FilterDecoder{counter}, doc.Limits())
	return doc, counter
}

// pathsPage draws rules alone: no text and no image.
const pathsPage = "0 0 m 100 0 l S\n10 10 m 200 10 l S\n"

// planCases are documents whose tagging reads every way a page's marks can be
// planned: furniture, a text object cut at its furniture, a page with nothing
// to classify, content left open at its end, a structure that begins late.
var planCases = []struct {
	name     string
	contents []string
	kids     []int
}{
	{name: "furniture", contents: []string{
		furniturePage("Quarterly Report", 1), furniturePage("Quarterly Report", 2), furniturePage("Quarterly Report", 3),
	}},
	{name: "cut text objects", contents: []string{
		sharedObjectPage("Annual Survey", "1"), sharedObjectPage("Annual Survey", "2"), sharedObjectPage("Annual Survey", "3"),
	}},
	{name: "page with nothing to classify", contents: []string{
		furniturePage("Minutes", 1), pathsPage, furniturePage("Minutes", 3),
	}},
	{name: "content left open", contents: []string{
		sharedObjectPage("Field Notes", "1") + "(unclosed", sharedObjectPage("Field Notes", "2") + "(unclosed",
	}},
	{name: "structure begins late", contents: []string{
		pathsPage, "BT /F1 9 Tf 300 30 Td (2) Tj ET\n", furniturePage("Late", 3), pathsPage,
	}},
	{name: "pages alike", contents: []string{
		furniturePage("Alike", 1), furniturePage("Alike", 1),
	}},
}

// TestAutoTag_ReadsAPageOnceAPass pins that auto-tagging decodes a page's
// content once for each of its three passes, the check that no page is
// marked, the furniture pass and the pass that classifies and marks the page
// from one reading, and twice only when the document holds nothing to tag,
// whose pages the third pass has nothing to read for. The classification and
// the marking each decoded the page before.
func TestAutoTag_ReadsAPageOnceAPass(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range planCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, counter := countedPagesDoc(t, tc.contents, tc.kids)
			res, err := AutoTag(ctx, writer.NewObjAllocator(3+2*len(tc.contents)), doc)
			if err != nil || res.Skipped != nil {
				t.Fatalf("AutoTag: %v, skipped %v", err, res.Skipped)
			}
			// A page before the first that holds a structure element is
			// read again when it is marked: the page number alone, page 2,
			// four times, the rules of page 1, which the classification
			// does not read, three times.
			late := 0
			if tc.name == "structure begins late" {
				late = 2
			}
			want := make(map[string]int)
			for i, c := range tc.contents {
				if i < late && c != pathsPage {
					want[c] += 4
				} else {
					want[c] += 3
				}
			}
			for i, c := range tc.contents {
				if got := counter.reads[c]; got != want[c] {
					t.Errorf("page %d decoded %d times, want %d", i+1, got, want[c])
				}
			}
		})
	}
	t.Run("nothing to tag", func(t *testing.T) {
		t.Parallel()
		contents := []string{pathsPage, pathsPage + "0 0 m 5 5 l S\n"}
		doc, counter := countedPagesDoc(t, contents, nil)
		res, err := AutoTag(ctx, writer.NewObjAllocator(7), doc)
		if err != nil || res.Skipped != ErrNothingToTag {
			t.Fatalf("AutoTag: %v, skipped %v, want %v", err, res.Skipped, ErrNothingToTag)
		}
		for i, c := range contents {
			if got := counter.reads[c]; got != 2 {
				t.Errorf("page %d decoded %d times, want 2", i+1, got)
			}
		}
	})
}

// TestAutoTag_PlannedMarksAreTheMarksReadWhenEmitted pins that the marks
// auto-tagging writes from the reading its classification made are, object
// for object, the ones [Emit] writes reading every page as it marks it.
func TestAutoTag_PlannedMarksAreTheMarksReadWhenEmitted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range planCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc, _ := countedPagesDoc(t, tc.contents, tc.kids)
			planned := writer.NewObjAllocator(3 + 2*len(tc.contents))
			res, err := AutoTag(ctx, planned, doc)
			if err != nil || res.Skipped != nil {
				t.Fatalf("AutoTag: %v, skipped %v", err, res.Skipped)
			}

			doc2, _ := countedPagesDoc(t, tc.contents, tc.kids)
			read := writer.NewObjAllocator(3 + 2*len(tc.contents))
			root, err := Classify(ctx, read, doc2)
			if err != nil {
				t.Fatalf("Classify: %v", err)
			}
			if _, err := Emit(ctx, read, doc2, root); err != nil {
				t.Fatalf("Emit: %v", err)
			}
			if got, want := serializedPending(t, planned), serializedPending(t, read); got != want {
				t.Errorf("planned marks differ from marks read when emitted:\nplanned:\n%s\nread:\n%s", got, want)
			}
		})
	}
}

// serializedPending returns the objects alloc queued, serialized in object
// number order.
func serializedPending(t *testing.T, alloc *writer.ObjAllocator) string {
	t.Helper()
	pending := alloc.Pending()
	nums := make([]int, 0, len(pending))
	for n := range pending {
		nums = append(nums, n)
	}
	slices.Sort(nums)
	var b bytes.Buffer
	for _, n := range nums {
		if _, err := writer.SerializeIndirect(context.Background(), &b, n, 0, pending[n]); err != nil {
			t.Fatalf("serializing object %d: %v", n, err)
		}
	}
	return b.String()
}
