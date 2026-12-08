package signature

import (
	"context"
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// maxVerificationWork bounds what the policy checks of the signatures of one
// verification read, counted in objects: a revision read counts its
// cross-reference sections and entries, each signature whose appended updates
// are judged counts the entries of the current document, which its
// comparisons go through, and a reference walk counts each object it visits.
//
// It is an anti-DoS guard, not spec-mandated. The checks of one signature are
// bounded ([maxReferenceWalk], [maxEarlierRevisions]), but each signature
// reads the revision it signed and compares it with the current document on
// its own, so the signatures of a file multiply that work: a file signed once
// a revision over S revisions reads S chains of up to S sections, and a form
// of many signatures walks a large document once a signature.
//
// # Corpus evidence
//
//   - All corpora: 47 signatures in 36 files; the most a verification
//     spends is 421, ten thousand times under the bound.
const maxVerificationWork = 4 * maxReferenceWalk

// errVerificationWork reports that the policy checks of a verification have
// spent [maxVerificationWork].
var errVerificationWork = fmt.Errorf("the policy checks of the document's signatures read more than %d objects", maxVerificationWork)

// verificationWork is what the policy checks of one verification may still
// read. It is used by one verification on one goroutine.
type verificationWork struct {
	left int
}

// verificationWorkKey keys the [verificationWork] of a verification in its
// context.
type verificationWorkKey struct{}

// withVerificationWork returns ctx carrying a budget of [maxVerificationWork]
// for the policy checks run under it.
func withVerificationWork(ctx context.Context) context.Context {
	return context.WithValue(ctx, verificationWorkKey{}, &verificationWork{left: maxVerificationWork})
}

// workOf returns the budget ctx carries, or nil when it carries none: the
// checks then spend without bound.
func workOf(ctx context.Context) *verificationWork {
	w, _ := ctx.Value(verificationWorkKey{}).(*verificationWork) //nolint:errcheck // a type assertion, not an error: no budget is nil
	return w
}

// spend takes n objects from w, and fails with [errVerificationWork] once w is
// spent. A nil w spends nothing.
func (w *verificationWork) spend(n int) error {
	if w == nil {
		return nil
	}
	w.left -= n
	if w.left < 0 {
		w.left = -1
		return errVerificationWork
	}
	return nil
}

// readRevision returns the revision of doc that ends at byte end
// ([document.Document.Revision]), spending what reading it costs: its
// sections and its entries. Once the budget is spent it reads nothing.
func readRevision(ctx context.Context, doc *document.Document, end int64) (*document.Document, error) {
	w := workOf(ctx)
	if err := w.spend(0); err != nil {
		return nil, err
	}
	rev, err := doc.Revision(ctx, end)
	if err != nil {
		return nil, err
	}
	if err := w.spend(len(rev.XRefSectionOffsets) + rev.XRefEntryCount()); err != nil {
		return nil, err
	}
	return rev, nil
}

// unfinished reports whether err stopped a check at a bound this package
// keeps: an object past the object bound, or the work of a verification
// spent. Such a check could not be finished, so its signature is reported as
// not within policy rather than as unchanged.
func unfinished(err error) bool {
	return errors.Is(err, errVerificationWork) || errors.Is(err, document.ErrObjectTooLarge)
}
