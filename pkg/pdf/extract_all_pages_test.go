package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// threePagesSecondHeavy builds three pages of text whose second page draws
// its text in two content streams of about 700 bytes each, past a page budget
// of 1 KiB, a quarter of a MaxStreamBytes of 4 KiB, which each stream fits.
func threePagesSecondHeavy() []byte {
	text := func(s string) string { return fmt.Sprintf("BT /F1 12 Tf 72 700 Td (%s) Tj ET", s) }
	stream := func(content string) string {
		return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content)
	}
	heavy := text("heavy") + "\n" + strings.Repeat("% filler\n", 76)
	page := func(contents string) string {
		return "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents " + contents +
			" /Resources << /Font << /F1 3 0 R >> >> >>"
	}
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [4 0 R 5 0 R 6 0 R] /Count 3 >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		page("7 0 R"),
		page("[8 0 R 9 0 R]"),
		page("10 0 R"),
		stream(text("first")),
		stream(heavy),
		stream(heavy),
		stream(text("third")),
	})
}

// TestExtractAllPagesKeepsThePagesThatRead pins the reading of every page
// that keeps going past a page that fails: under a MaxStreamBytes of 4 KiB,
// whose page budget the second page passes, the first and third pages keep
// their text and the second reports ErrPageContentTooLarge, while
// ExtractAllText still fails whole on it.
func TestExtractAllPagesKeepsThePagesThatRead(t *testing.T) {
	t.Parallel()
	data := threePagesSecondHeavy()
	r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)),
		WithLimits(models.Limits{MaxStreamBytes: 4 << 10}))
	if err != nil {
		t.Fatal(err)
	}
	pages, err := r.extractAllPages(context.Background(), pageFailureKept)
	if err != nil {
		t.Fatalf("extractAllPages: %v", err)
	}
	if len(pages) != 3 {
		t.Fatalf("%d pages, want 3", len(pages))
	}
	if !strings.Contains(pages[0].text, "first") || pages[0].err != nil {
		t.Errorf("page 1 = %q, %v; want its text", pages[0].text, pages[0].err)
	}
	if pages[1].text != "" || !errors.Is(pages[1].err, ErrPageContentTooLarge) {
		t.Errorf("page 2 = %q, %v; want no text and ErrPageContentTooLarge", pages[1].text, pages[1].err)
	}
	if !strings.Contains(pages[2].text, "third") || pages[2].err != nil {
		t.Errorf("page 3 = %q, %v; want its text", pages[2].text, pages[2].err)
	}
	if got, want := joinPageTexts(pages), pages[0].text+"\n\n"+pages[2].text; got != want {
		t.Errorf("joined = %q, want %q: the first and third pages around an empty one", got, want)
	}

	if _, err := r.ExtractAllText(context.Background()); !errors.Is(err, ErrPageContentTooLarge) {
		t.Errorf("ExtractAllText: %v, want ErrPageContentTooLarge", err)
	}
	if text, err := r.ExtractAllText(context.Background()); err == nil || text != "" {
		t.Errorf("ExtractAllText = %q, %v; want no text and the page's error", text, err)
	}
}

// TestExtractAllPagesStopsWithTheContext pins that a done context ends the
// reading whatever the pages' errors.
func TestExtractAllPagesStopsWithTheContext(t *testing.T) {
	t.Parallel()
	data := threePagesSecondHeavy()
	r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.extractAllPages(ctx, pageFailureKept); !errors.Is(err, context.Canceled) {
		t.Errorf("extractAllPages: %v, want context.Canceled", err)
	}
}

// TestPageFailureKept pins which errors fail one page and which end the
// reading of the document.
func TestPageFailureKept(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		kept bool
	}{
		{fmt.Errorf("page 2: %w", ErrRequiresOCR), true},
		{fmt.Errorf("page 2: %w", ErrPageContentTooLarge), true},
		{fmt.Errorf("page 2: %w", ErrDamagedStream), true},
		{fmt.Errorf("page 2: %w", ErrOCRFailed), true},
		{fmt.Errorf("page 2: %w", context.Canceled), false},
		{errors.New("page 2: a host failure"), false},
	} {
		if got := pageFailureKept(tc.err); got != tc.kept {
			t.Errorf("pageFailureKept(%v) = %v, want %v", tc.err, got, tc.kept)
		}
	}
}
