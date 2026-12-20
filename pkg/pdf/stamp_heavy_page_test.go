package pdf

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// heavySource opens threePagesSecondHeavy, whose second page draws about
// 1.4 KiB of content in two streams, under lim.
func heavySource(t *testing.T, lim models.Limits) *Reader {
	t.Helper()
	data := threePagesSecondHeavy()
	r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)), WithLimits(lim))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// stampHeavy stamps page 2 of a source opened under lim on page 1 of
// threePagePDF and returns the output, or WriteTo's error.
func stampHeavy(t *testing.T, lim models.Limits) ([]byte, error) {
	t.Helper()
	data := threePagePDF()
	target, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	w := NewWriter(target)
	if err := w.StampPDF(PDFStamp{Source: heavySource(t, lim), Page: 2, Scale: 0.5}, 1); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = w.WriteTo(context.Background(), &out)
	return out.Bytes(), err
}

// TestStampPDF_TakesAPagePastThePageBudget pins that a stamp draws a source
// page whose content passes the page budget, a quarter of MaxStreamBytes, as
// long as it fits MaxStreamBytes itself: the page is drawn as a form and no
// operator of it is parsed. The output is the one the page gives under the
// default limits, byte for byte. A page past MaxStreamBytes still fails with
// ErrPageContentTooLarge.
func TestStampPDF_TakesAPagePastThePageBudget(t *testing.T) {
	t.Parallel()
	want, err := stampHeavy(t, models.Limits{})
	if err != nil {
		t.Fatalf("WriteTo under the default limits: %v", err)
	}
	got, err := stampHeavy(t, models.Limits{MaxStreamBytes: 4 << 10})
	if err != nil {
		t.Fatalf("WriteTo with the page past a quarter of MaxStreamBytes: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the stamp past the page budget wrote %d bytes, not the %d the default limits write", len(got), len(want))
	}
	if _, err := stampHeavy(t, models.Limits{MaxStreamBytes: 1 << 10}); !errors.Is(err, ErrPageContentTooLarge) {
		t.Errorf("WriteTo with the page past MaxStreamBytes: %v, want ErrPageContentTooLarge", err)
	}
}

// TestCompose_TakesAPagePastThePageBudget is
// TestStampPDF_TakesAPagePastThePageBudget for Compose.
func TestCompose_TakesAPagePastThePageBudget(t *testing.T) {
	t.Parallel()
	compose := func(lim models.Limits) ([]byte, error) {
		var out bytes.Buffer
		err := Compose(context.Background(), 612, 792, []Placement{{Source: heavySource(t, lim), Page: 2, Scale: 1}}, &out)
		return out.Bytes(), err
	}
	want, err := compose(models.Limits{})
	if err != nil {
		t.Fatalf("Compose under the default limits: %v", err)
	}
	got, err := compose(models.Limits{MaxStreamBytes: 4 << 10})
	if err != nil {
		t.Fatalf("Compose with the page past a quarter of MaxStreamBytes: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the placement past the page budget wrote %d bytes, not the %d the default limits write", len(got), len(want))
	}
	if _, err := compose(models.Limits{MaxStreamBytes: 1 << 10}); !errors.Is(err, ErrPageContentTooLarge) {
		t.Errorf("Compose with the page past MaxStreamBytes: %v, want ErrPageContentTooLarge", err)
	}
}
