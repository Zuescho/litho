package odp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/odf"
)

// TestReader_StopsInALongParagraph checks that the reader checks its
// context as it reads the spans of a paragraph, not only between
// paragraphs: a paragraph of 20,000 spans read under an ended context
// stops with the context's error.
//
// # Corpus evidence
//
//   - litho/stress odp-spans-alike: a cancel came back after up to
//     363 ms before, 1.2 ms at most after.
func TestReader_StopsInALongParagraph(t *testing.T) {
	f := flat{body: page(`<draw:frame svg:width="20cm" svg:height="10cm"><draw:text-box><text:p>` +
		strings.Repeat(`<text:span>a</text:span>`, 20_000) + `</text:p></draw:text-box></draw:frame>`)}
	pkg, err := odf.Open(t.Context(), f.bytes(), odf.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := newReader(ctx, pkg, nil)
	r.document(odf.Section(pkg.Content, "body").Child(odf.NSOffice, "presentation"))
	if !errors.Is(r.err, context.Canceled) {
		t.Errorf("reader error %v, want context.Canceled", r.err)
	}
}
