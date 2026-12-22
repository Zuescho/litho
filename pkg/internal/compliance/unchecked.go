package compliance

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/schematron"
	"github.com/gotenberg/litho/pkg/models"
)

// uncheckedLedger gathers the [models.Unchecked] parts of the validation runs whose
// context carries it. It is safe for concurrent use: the check groups run
// on goroutines of their own.
type uncheckedLedger struct {
	mu   sync.Mutex
	seen map[string]int
}

type uncheckedLedgerKey struct{}

// WithUncheckedLedger returns ctx carrying a ledger of the parts the
// validation runs under it do not check, and the function that returns them,
// sorted by What. A run nested in another, the validation of an embedded
// PDF, notes into the same ledger.
func WithUncheckedLedger(ctx context.Context) (context.Context, func() []models.Unchecked) {
	l := &uncheckedLedger{seen: make(map[string]int)}
	return context.WithValue(ctx, uncheckedLedgerKey{}, l), l.entries
}

// noteUnchecked records in the ledger ctx carries, if any, that the run did
// not check what.
func noteUnchecked(ctx context.Context, what string) {
	l, ok := ctx.Value(uncheckedLedgerKey{}).(*uncheckedLedger)
	if !ok {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen[what]++
}

func (l *uncheckedLedger) entries() []models.Unchecked {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]models.Unchecked, 0, len(l.seen))
	for _, what := range slices.Sorted(maps.Keys(l.seen)) {
		out = append(out, models.Unchecked{What: what, Count: l.seen[what]})
	}
	return out
}

// pageContentUnchecked says that the content of a page past limit, the
// document's [limits.MaxPageContentBytes], was not checked: the checks that
// read it answer as for content that does not read.
func pageContentUnchecked(limit int64) string {
	return fmt.Sprintf("page content past %d bytes, a quarter of MaxStreamBytes, not checked", limit)
}

// formUnchecked says that the forms, patterns and glyph procedures nested
// past the document's MaxFormDepth were not checked.
func formUnchecked(depth int) string {
	return fmt.Sprintf("forms nested deeper than MaxFormDepth (%d) not checked", depth)
}

// pageTreeUnchecked says that the page tree nodes past
// [document.MaxPageTreeDepth], which the reader prunes too, were not checked.
func pageTreeUnchecked() string {
	return fmt.Sprintf("pages deeper than %d levels in the page tree not checked", document.MaxPageTreeDepth)
}

// noteInvoiceUnchecked records that the invoice XML was not checked against
// what, when err says that it passes the stream budget or nests elements past
// [schematron.MaxPayloadDepth]. The CII spine checks report a stream past the
// budget as unreadable; the passes that need the whole payload, the XML schema
// and the Schematron rules, do not run.
func noteInvoiceUnchecked(ctx context.Context, doc *document.Document, err error, what string) {
	if errors.Is(err, filter.ErrDecompressionBomb) {
		noteUnchecked(ctx, fmt.Sprintf("invoice XML past MaxStreamBytes (%d bytes) not checked against %s", limits.WithDefaults(doc.Limits()).MaxStreamBytes, what))
	}
	if errors.Is(err, schematron.ErrPayloadTooDeep) {
		noteUnchecked(ctx, fmt.Sprintf("invoice XML nested deeper than %d elements not checked against %s", schematron.MaxPayloadDepth, what))
	}
}
