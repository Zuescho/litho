package tagging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/plugins"
)

// streamPagesPDF is a document of a page for each of pages, which lists the
// streams of its content, 0-based indices into streams. The pages are objects
// 3.., the font follows them, then the streams.
func streamPagesPDF(streams []string, pages [][]int) []byte {
	n := len(pages)
	font := 3 + n
	kids := make([]string, n)
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	for i, page := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 3+i)
		refs := make([]string, len(page))
		for k, s := range page {
			refs[k] = fmt.Sprintf("%d 0 R", font+1+s)
		}
		contents := "[" + strings.Join(refs, " ") + "]"
		if len(refs) == 1 {
			contents = refs[0]
		}
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "+
			"/Resources << /Font << /F1 %d 0 R >> >> /Contents %s >>", font, contents))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n)
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for _, s := range streams {
		objs = append(objs, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s))
	}
	return assemblePDF(objs)
}

func openTestDoc(t *testing.T, data []byte) *document.Document {
	t.Helper()
	doc, err := document.NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// markedStreams returns, per page, the object numbers of the marked streams
// the page names and their content.
func markedStreams(t *testing.T, alloc *writer.ObjAllocator, pages int) (nums [][]int, contents [][]string) {
	t.Helper()
	for i := range pages {
		page := mustDict(t, alloc.Pending()[3+i], "page")
		refs, ok := page["Contents"].(ast.PdfArray)
		if !ok {
			refs = ast.PdfArray{page["Contents"]}
		}
		var pageNums []int
		var pageContents []string
		for _, r := range refs {
			num := mustRef(t, r, "/Contents").ObjectNum
			s, ok := alloc.Pending()[num].(ast.PdfStream)
			if !ok {
				t.Fatalf("page %d names %d, which is not a queued stream", i+1, num)
			}
			data, err := filter.DecodeStream(t.Context(), s)
			if err != nil {
				t.Fatal(err)
			}
			pageNums, pageContents = append(pageNums, num), append(pageContents, string(data))
		}
		nums, contents = append(nums, pageNums), append(contents, pageContents)
	}
	return nums, contents
}

const (
	letterhead = "0 0 1 rg 60 770 100 10 re f\nBT /F1 9 Tf 200 770 Td (Example Company) Tj ET\n0 0 1 rg 60 15 400 2 re f"
	letterBody = "0.5 w 60 700 m 200 700 l S\nBT /F1 12 Tf 60 650 Td (Dear customer %d) Tj ET\n60 100 m 200 100 l S\n"
)

// TestAutoTag_PagesShareTheMarkedLetterhead pins that a stream several pages
// name beside their own is marked once for all of them, wherever it sits among
// the page's streams, that each stream holds whole marked-content sequences
// (ISO 32000-1, 14.6), and that the page still draws what it drew.
func TestAutoTag_PagesShareTheMarkedLetterhead(t *testing.T) {
	t.Parallel()
	const pages = 6
	streams := []string{letterhead}
	for i := range pages {
		streams = append(streams, fmt.Sprintf(letterBody, i+1), "BT /F1 12 Tf 60 400 Td (Kind regards) Tj ET\n")
	}
	for _, tc := range []struct {
		name string
		page func(own int) []int
		// at is the place of the letterhead among the marked streams, which
		// are count.
		at, count int
	}{
		{"first", func(own int) []int { return []int{0, own} }, 0, 2},
		{"last", func(own int) []int { return []int{own, 0} }, 1, 2},
		{"between", func(own int) []int { return []int{own, 0, own + 1} }, 1, 3},
		{"before two of the page's own", func(own int) []int { return []int{0, own, own + 1} }, 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var lists [][]int
			for i := range pages {
				lists = append(lists, tc.page(1+2*i))
			}
			doc := openTestDoc(t, streamPagesPDF(streams, lists))
			alloc := writer.NewDocumentAllocator(t.Context(), doc)
			res, err := AutoTag(t.Context(), alloc, doc)
			if err != nil || res.Skipped != nil {
				t.Fatalf("AutoTag: %v, skipped %v", err, res.Skipped)
			}
			nums, contents := markedStreams(t, alloc, pages)
			for i := range pages {
				if len(nums[i]) != tc.count {
					t.Fatalf("page %d names %d streams, want %d", i+1, len(nums[i]), tc.count)
				}
				for k, num := range nums[i] {
					if same := num == nums[0][k]; i > 0 && same != (k == tc.at) {
						t.Errorf("page %d, stream %d: shared with page 1 = %v", i+1, k+1, same)
					}
					if msg := nestingError(t, contents[i][k]); msg != "" {
						t.Errorf("page %d, stream %d: %s:\n%s", i+1, k+1, msg, contents[i][k])
					}
				}
				var drawn strings.Builder
				for _, s := range lists[i] {
					drawn.WriteString(streams[s] + "\n")
				}
				if got, want := unmarked(strings.Join(contents[i], "\n")), unmarked(drawn.String()); got != want {
					t.Errorf("page %d draws\n%s\nwant\n%s", i+1, got, want)
				}
			}
		})
	}
}

// unmarked returns content without its marked-content operators, its tokens a
// space apart.
func unmarked(content string) string {
	var out []string
	for line := range strings.Lines(content) {
		line = strings.TrimSpace(line)
		if line == "EMC" || strings.HasSuffix(line, "BDC") || strings.HasSuffix(line, "BMC") {
			continue
		}
		out = append(out, strings.Fields(line)...)
	}
	return strings.Join(out, " ")
}

// TestAutoTag_SharedStreamLeftOpen pins that a shared stream whose text object
// ends in the stream after it is marked with it: no marked-content sequence is
// cut in two.
func TestAutoTag_SharedStreamLeftOpen(t *testing.T) {
	t.Parallel()
	streams := []string{
		"BT /F1 12 Tf 60 500 Td (Shared start) Tj",
		"0 -14 Td (first end) Tj ET\n",
		"0 -14 Td (second end) Tj ET\n",
	}
	doc := openTestDoc(t, streamPagesPDF(streams, [][]int{{0, 1}, {0, 2}}))
	alloc := writer.NewDocumentAllocator(t.Context(), doc)
	if res, err := AutoTag(t.Context(), alloc, doc); err != nil || res.Skipped != nil {
		t.Fatalf("AutoTag: %v, skipped %v", err, res.Skipped)
	}
	nums, contents := markedStreams(t, alloc, 2)
	for i := range nums {
		if len(nums[i]) != 1 {
			t.Fatalf("page %d names %d streams, want 1", i+1, len(nums[i]))
		}
		if msg := nestingError(t, contents[i][0]); msg != "" {
			t.Errorf("page %d: %s", i+1, msg)
		}
	}
}

// TestAutoTag_PagesAlikeShareWhateverTheFirstDoes pins that pages that mark a
// shared stream alike share its marked copy when the first page marks it
// otherwise: the number the stream draws is the page number of page 1 alone.
func TestAutoTag_PagesAlikeShareWhateverTheFirstDoes(t *testing.T) {
	t.Parallel()
	const first, second = "BT /F1 12 Tf 60 500 Td (The same text) Tj ET\n", "BT /F1 9 Tf 300 30 Td (1) Tj ET\n"
	doc := openTestDoc(t, streamPagesPDF([]string{first + second}, [][]int{{0}, {0}, {0}}))
	alloc := writer.NewDocumentAllocator(t.Context(), doc)
	m := newMarker(t.Context(), alloc, doc, mustPages(t, alloc, doc))
	text := markSpan{start: 0, end: len(first), tag: RoleP}
	number := markSpan{start: len(first), end: len(first + second), tag: RoleP, mcid: 1}
	footer := markSpan{start: number.start, end: number.end, artifact: true, pagination: PaginationFooter}
	for i, marks := range [][]markSpan{{text, footer}, {text, number}, {text, number}} {
		reading, err := readPage(t.Context(), alloc, doc, m.pages[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.shared.mark(reading, marks, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.shared.streams) != 2 {
		t.Errorf("%d marked copies, want one for page 1 and one for the pages after it", len(m.shared.streams))
	}
}

func mustPages(t *testing.T, alloc *writer.ObjAllocator, doc *document.Document) []*document.Page {
	t.Helper()
	pages, err := stagedPages(t.Context(), alloc, doc)
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// TestAutoTag_FurnitureAloneIsContent pins that the line a document repeats at
// the foot of its pages is tagged when the document shows nothing else, and
// stays furniture beside text only a form draws, which leaves nothing to tag.
func TestAutoTag_FurnitureAloneIsContent(t *testing.T) {
	t.Parallel()
	const foot = "BT /F1 9 Tf 60 20 Td (Confidential draft) Tj ET\n"
	marked, roles := autoTagPages(t, []string{foot, foot, foot})
	if fmt.Sprint(roles) != "[/P /P /P]" {
		t.Errorf("roles %v, want a paragraph a page", roles)
	}
	for i, m := range marked {
		if !markedAs(m, "/P <</MCID 0>> BDC", strings.TrimSpace(foot)) {
			t.Errorf("page %d: the line is not marked as a paragraph:\n%s", i+1, m)
		}
	}

	const form = "BT /F1 12 Tf 60 500 Td (Text of the form) Tj ET"
	page := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 5 0 R " +
		"/Resources << /Font << /F1 6 0 R >> /XObject << /X1 7 0 R >> >> >>"
	doc := openTestDoc(t, assemblePDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		page, page,
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(foot)+6, foot+"/X1 Do"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 612 792] /Length %d >>\nstream\n%s\nendstream", len(form), form),
	}))
	res, err := AutoTag(t.Context(), writer.NewDocumentAllocator(t.Context(), doc), doc)
	if err != nil || !errors.Is(res.Skipped, ErrNothingToTag) {
		t.Errorf("beside a form: %v, skipped %v, want %v", err, res.Skipped, ErrNothingToTag)
	}
}

// TestAutoTag_LeavesADocumentOfTooManyElements pins that a document past the
// bound is left as it is, with the reason and no object queued, and that one at
// the bound is tagged.
func TestAutoTag_LeavesADocumentOfTooManyElements(t *testing.T) {
	t.Parallel()
	contents := []string{furniturePage("Report", 1), furniturePage("Report", 2), furniturePage("Report", 3)}
	run := func(limit int) (Result, int) {
		doc := openTestDoc(t, pagesPDF(contents))
		alloc := writer.NewDocumentAllocator(t.Context(), doc)
		res, err := autoTag(t.Context(), alloc, doc, limit)
		if err != nil {
			t.Fatal(err)
		}
		return res, len(alloc.Pending())
	}
	// A page holds two paragraphs, a header and a page number.
	if res, _ := run(12); res.Skipped != nil {
		t.Errorf("at the bound: skipped %v", res.Skipped)
	}
	res, queued := run(11)
	if !errors.Is(res.Skipped, ErrTooManyElements) || res.Skipped.Error() != "the document takes too many structure elements: more than 11" {
		t.Errorf("past the bound: skipped %v", res.Skipped)
	}
	if queued != 0 {
		t.Errorf("past the bound: %d objects queued, want none", queued)
	}
}

// TestAutoTag_CountsItsElements pins that the elements AutoTag queues count in
// the pool of the operation, which holds them until it ends.
func TestAutoTag_CountsItsElements(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	var page strings.Builder
	for i := range 1500 {
		fmt.Fprintf(&page, "BT /F1 2 Tf %d %d Td (item %d) Tj ET\n", 20+i%30*18, 700-i/30*10, i)
	}
	doc := openTestDoc(t, streamPagesPDF([]string{page.String()}, [][]int{{0}, {0}, {0}, {0}}))
	pool := limits.NewPool(100*mib, 1, nil)
	ctx, release, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), pool), mib)
	if err != nil {
		t.Fatal(err)
	}
	before := pool.Stats().Held
	res, err := AutoTag(ctx, writer.NewDocumentAllocator(ctx, doc), doc)
	if err != nil || res.Skipped != nil {
		t.Fatalf("AutoTag: %v, skipped %v", err, res.Skipped)
	}
	if held := pool.Stats().Held - before; held < 6000*elementCost {
		t.Errorf("held %d bytes more, want at least %d for 6,000 elements", held, 6000*elementCost)
	}
	release()
	if held := pool.Stats().Held; held != 0 {
		t.Errorf("held %d bytes once it ended", held)
	}
}

// TestFurnitureScan_KeepsAMarginLineOnce pins what the scan holds of a page: a
// line it sets many times over in one place once, and none of a page that sets
// more lines in its margins than any running head takes.
func TestFurnitureScan_KeepsAMarginLineOnce(t *testing.T) {
	t.Parallel()
	doc := openTestDoc(t, pagesPDF([]string{""}))
	page := mustPages(t, nil, doc)[0]
	blocks := func(n int, text func(i int) string) []textBlock {
		out := make([]textBlock, n)
		for i := range out {
			out[i] = textBlock{startByte: 10 * i, endByte: 10*i + 9, fontSize: 9, minUY: 20, maxUY: 20, upright: true, shown: text(i)}
		}
		return out
	}
	for _, tc := range []struct {
		name string
		n    int
		text func(i int) string
		want int
	}{
		{"one line drawn 5,000 times", 5000, func(int) string { return "Draft" }, 1},
		{"as many lines as are weighed", maxPageMarginLines, func(i int) string { return fmt.Sprint(i) }, maxPageMarginLines},
		{"more lines", maxPageMarginLines + 1, func(i int) string { return fmt.Sprint(i) }, 0},
	} {
		s := newFurnitureScan()
		if err := s.add(t.Context(), 0, page, blocks(tc.n, tc.text)); err != nil {
			t.Fatal(err)
		}
		if len(s.lines) != tc.want {
			t.Errorf("%s: %d lines kept, want %d", tc.name, len(s.lines), tc.want)
		}
	}
}

// TestAutoTag_ReadsAFormOnce pins that a form all pages list in their resources
// is decoded once, not once a page.
func TestAutoTag_ReadsAFormOnce(t *testing.T) {
	t.Parallel()
	const form = "0 0 10 10 re f"
	var kids strings.Builder
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>", "",
		"<< /Font << /F1 4 0 R >> /XObject << /X1 5 0 R >> >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 612 792] /Filter /CountDecode /Length %d >>\nstream\n%s\nendstream", len(form), form),
		"<< /Length 53 >>\nstream\nBT /F1 12 Tf 60 500 Td (Some text) Tj ET\nq /X1 Do Q \nendstream",
	}
	const pages = 5
	for range pages {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources 3 0 R /Contents 6 0 R >>")
		fmt.Fprintf(&kids, "%d 0 R ", len(objs))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
	doc := openTestDoc(t, assemblePDF(objs))
	counter := &countingFilter{reads: make(map[string]int)}
	doc.Filters = filter.NewDecoder([]plugins.FilterDecoder{counter}, doc.Limits())
	res, err := AutoTag(context.Background(), writer.NewDocumentAllocator(t.Context(), doc), doc)
	if err != nil || res.Skipped != nil {
		t.Fatalf("AutoTag: %v, skipped %v", err, res.Skipped)
	}
	if got := counter.reads[form]; got != 1 {
		t.Errorf("the form was decoded %d times, want once", got)
	}
}
