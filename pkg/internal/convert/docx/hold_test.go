package docx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_ChargesSharedStylesAsTheyAreBuilt refuses a document of a
// distinct style a run while its tree is built, each style the document's
// table adopts charged as it is adopted, not once the layout holds it.
func TestConvert_ChargesSharedStylesAsTheyAreBuilt(t *testing.T) {
	var body strings.Builder
	for i := range 1_000 {
		body.WriteString(`<w:p>`)
		for j := range 20 {
			k := i*20 + j
			fmt.Fprintf(&body, `<w:r><w:rPr><w:color w:val="%06X"/></w:rPr><w:t xml:space="preserve">s%d </w:t></w:r>`, k, k)
		}
		body.WriteString(`</w:p>`)
	}
	data := docx(t, body.String(), nil)
	const budget = 64 << 20
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
	defer done()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Convert(ctx, bytes.NewReader(data), testFonts(t), office.Options{})
	runtime.ReadMemStats(&after)
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Fatalf("Convert: %v, want the budget's refusal", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 2*budget {
		t.Errorf("allocated %d MiB before the refusal", got>>20)
	}
}

// treeShapes returns the bodies of documents whose trees the converter
// holds until they are laid out: plain runs, twenty a paragraph, empty
// paragraphs, a table of two cells a row, each a paragraph of one run,
// legacy check boxes, VML pictures of the package's a.png, bookmarks and
// plain text content controls, twenty a paragraph. Each holds n runs,
// paragraphs, cells, boxes, pictures, bookmarks or controls.
func treeShapes(n int) map[string]string {
	var runs, empty, cells, boxes, pictures, marks, controls strings.Builder
	for i := range n / 20 {
		runs.WriteString(`<w:p>`)
		for j := range 20 {
			fmt.Fprintf(&runs, `<w:r><w:t xml:space="preserve">s%d </w:t></w:r>`, i*20+j)
		}
		runs.WriteString(`</w:p>`)
	}
	for range n {
		empty.WriteString(`<w:p/>`)
	}
	cells.WriteString(`<w:tbl><w:tblGrid><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/></w:tblGrid>`)
	for i := range n / 2 {
		fmt.Fprintf(&cells, `<w:tr><w:tc><w:p><w:r><w:t>a%d</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>b</w:t></w:r></w:p></w:tc></w:tr>`, i)
	}
	cells.WriteString(`</w:tbl>`)
	const box = `<w:r><w:fldChar w:fldCharType="begin"><w:ffData><w:name w:val=""/><w:enabled/><w:checkBox><w:size w:val="6"/><w:default w:val="0"/></w:checkBox></w:ffData></w:fldChar></w:r>` +
		`<w:r><w:instrText xml:space="preserve"> FORMCHECKBOX </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	for range n / 20 {
		boxes.WriteString(`<w:p>` + strings.Repeat(box, 20) + `</w:p>`)
	}
	const picture = `<w:r><w:pict><v:shape style="width:6pt;height:6pt"><v:imagedata r:id="rIda"/></v:shape></w:pict></w:r>`
	for range n / 20 {
		pictures.WriteString(`<w:p>` + strings.Repeat(picture, 20) + `</w:p>`)
	}
	for i := range n / 20 {
		marks.WriteString(`<w:p>`)
		for j := range 20 {
			fmt.Fprintf(&marks, `<w:bookmarkStart w:id="%d" w:name="b%d"/><w:bookmarkEnd w:id="%d"/>`, i*20+j, i*20+j, i*20+j)
		}
		marks.WriteString(`</w:p>`)
	}
	const control = `<w:sdt><w:sdtPr><w:text/></w:sdtPr><w:sdtContent><w:r><w:t>a</w:t></w:r></w:sdtContent></w:sdt>`
	for range n / 20 {
		controls.WriteString(`<w:p>` + strings.Repeat(control, 20) + `</w:p>`)
	}
	return map[string]string{
		"runs": runs.String(), "empty paragraphs": empty.String(), "table cells": cells.String(), "check boxes": boxes.String(),
		"pictures": pictures.String(), "bookmarks": marks.String(), "text controls": controls.String(),
	}
}

// liveHeap returns the bytes the live objects hold after a collection.
func liveHeap() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc) // fits int64: a heap is far below 2^63 bytes
}

// TestTreeHold_CoversTheTree holds [paraNodeCost] and [runNodeCost] to
// what the tree holds: the live heap the converter adds while it builds
// each document's tree stays within what it charged, and the release
// gives the whole charge back.
func TestTreeHold_CoversTheTree(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's shadow memory is no measure of the heap")
	}
	const heapNoise = 1 << 20
	png := pngData(t, 4, 4)
	for name, body := range treeShapes(20_000) {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		pkg, err := ooxml.Open(ctx, docx(t, body, map[string]string{"word/media/a.png": png}))
		if err != nil {
			t.Fatal(err)
		}
		d, err := load(ctx, pkg, testFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		before, start := liveHeap(), mem.Held()
		secs := d.body(d.root)
		held, charged := liveHeap()-before, mem.Held()-start
		if d.err != nil {
			t.Fatal(d.err)
		}
		if held > charged+heapNoise {
			t.Errorf("%s: the tree holds %d bytes past the %d charged", name, held, charged)
		}
		runtime.KeepAlive(secs)
		d.releaseTree()
		// The pictures' file stays charged once, read for the layout.
		if kept := mem.Held() - start; kept != 0 && (name != "pictures" || kept > int64(len(png))) {
			t.Errorf("%s: %d bytes still held after the tree's release", name, kept)
		}
		done()
	}
}
