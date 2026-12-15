package odt

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestDocument_StopsWhenTheBuilderStops checks that a document whose
// builder stops, here on an ended context, returns without the passes that
// walk every block built and without its first page's geometry: a cancel
// comes back at once however much of the document was read.
//
// # Corpus evidence
//
//   - litho/stress odt-paragraph-styles: a cancel came back after up to
//     178 ms, growing with the paragraphs read, while the passes ran;
//     2.5 ms at most once they are skipped.
func TestDocument_StopsWhenTheBuilderStops(t *testing.T) {
	b := newTestBuilder(t, doc{body: strings.Repeat(`<text:p>a</text:p>`, 5000)})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b.ctx = ctx
	_, first := b.document(odfBody(b))
	if !errors.Is(b.err, context.Canceled) {
		t.Fatalf("builder error %v, want context.Canceled", b.err)
	}
	if first != (layout.PageBox{}) {
		t.Errorf("first page %+v after the builder stopped, want none", first)
	}
}
