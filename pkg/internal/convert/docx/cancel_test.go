package docx

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// TestFillTOCs_StopsWhenCancelled checks that updating the tables of
// contents checks the context before each entry: an entry may copy a long
// heading, and a document may hold many tables.
//
// # Corpus evidence
//
//   - litho/stress docx-toc-run-texts: under WithUpdatedIndexes, a cancel
//     came back after up to 121 ms while the 32 tables copied a heading of
//     200,000 texts.
func TestFillTOCs_StopsWhenCancelled(t *testing.T) {
	data := docx(t, staleTOC(`TOC \o "1-2" \h`)+tocBody(), map[string]string{"word/styles.xml": tocStyles})
	pkg, err := ooxml.Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(t.Context(), pkg, testFonts(t), office.Options{UpdateIndexes: true})
	if err != nil {
		t.Fatal(err)
	}
	d.scanTOCs(d.root.Child(w, "body"))
	secs := d.body(d.root)
	if d.toc == nil || len(d.toc.fields) == 0 || len(d.toc.fields[0].built) == 0 {
		t.Fatal("no table of contents updated")
	}
	// The tables fill again, on a context that ended after the body was
	// built.
	for _, f := range d.toc.fields {
		f.built = nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d.ctx = ctx
	d.fillTOCs(secs)
	if !errors.Is(d.err, context.Canceled) {
		t.Errorf("document error %v, want context.Canceled", d.err)
	}
	for _, f := range d.toc.fields {
		if len(f.built) > 0 {
			t.Errorf("%d entries built after the cancel, want none", len(f.built))
		}
	}
}
