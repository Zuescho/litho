package pdf

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestRefusedObjectIsReachableFromEveryFailingCall pins that a public call
// failing on an object refused for what its parse would hold returns an error
// that is ErrObjectTooLarge and ErrMalformedPDF both, which IsInvalidInput
// reports. The document's page
// tree root holds 60,000 direct pages, about 30 MB parsed, past the 16 MiB
// bound of a 64 MiB stream budget.
func TestRefusedObjectIsReachableFromEveryFailingCall(t *testing.T) {
	if raceEnabled {
		t.Skip("runs in one goroutine, where the race detector has nothing to report")
	}
	t.Parallel()
	pages := "<< /Type /Pages /Count 60000 /Kids [" + strings.Repeat("<< /Type /Page /MediaBox [0 0 100 100] >>", 60000) + "] >>"
	data := objectBudgetPDF("", pages, nil, nil)
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithLimits(models.Limits{MaxStreamBytes: 64 << 20}))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	calls := map[string]func() error{
		"PageCount": func() error {
			_, err := r.PageCount(ctx)
			return err
		},
		"ExtractText": func() error {
			_, err := r.ExtractText(ctx, 1)
			return err
		},
		"ExtractImages": func() error {
			_, err := r.ExtractImages(ctx, 1)
			return err
		},
		"ExtractAnnotations": func() error {
			_, err := r.ExtractAnnotations(ctx, 1)
			return err
		},
		"RenderPage": func() error {
			_, err := r.RenderPage(ctx, 1)
			return err
		},
		"Split": func() error {
			return Split(ctx, r, []int{1}, io.Discard)
		},
		"Merge": func() error {
			return Merge(ctx, []*Reader{r}, io.Discard)
		},
		"WriteTo, full rewrite": func() error {
			w := NewWriter(r)
			defer w.Close()
			return w.WriteTo(ctx, io.Discard, WithFullRewrite())
		},
	}
	failed := 0
	for name, call := range calls {
		err := call()
		if err == nil {
			continue
		}
		failed++
		if !errors.Is(err, ErrObjectTooLarge) || !errors.Is(err, ErrMalformedPDF) {
			t.Errorf("%s failed with %v, want ErrObjectTooLarge and ErrMalformedPDF", name, err)
		}
		if !IsInvalidInput(err) {
			t.Errorf("%s failed with %v, which IsInvalidInput does not report", name, err)
		}
	}
	if failed == 0 {
		t.Fatal("no call failed on a document whose page tree root is refused")
	}
}
