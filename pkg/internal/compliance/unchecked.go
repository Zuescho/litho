package compliance

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// Unchecked is one kind of part of a document a validation run did not
// look at because a limit stopped it, and how many times the run met it. What
// says what was not checked and which limit caused it. The verdict of the
// run does not count what it did not check.
type Unchecked struct {
	What  string
	Count int
}

// uncheckedLedger gathers the [Unchecked] parts of the validation runs whose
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
func WithUncheckedLedger(ctx context.Context) (context.Context, func() []Unchecked) {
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

func (l *uncheckedLedger) entries() []Unchecked {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Unchecked, 0, len(l.seen))
	for _, what := range slices.Sorted(maps.Keys(l.seen)) {
		out = append(out, Unchecked{What: what, Count: l.seen[what]})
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

// pageTreeUnchecked says that the page tree nodes past [maxPageTreeDepth]
// were not checked.
func pageTreeUnchecked() string {
	return fmt.Sprintf("pages deeper than %d levels in the page tree not checked", maxPageTreeDepth)
}
