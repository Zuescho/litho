package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// selectPagesOut writes count pages of distinct sizes through a Stream that
// selects spec, as the pages come under its [pageRangeOrder] when ordered,
// else resolved against the count at the end, and returns the file.
func selectPagesOut(t *testing.T, spec string, count int, ordered bool) ([]byte, error) {
	t.Helper()
	ctx := context.Background()
	s, err := typeset.NewStream(ctx, typeset.Options{}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Abort()
	if ordered {
		order, ok := newPageRangeOrder(spec)
		if !ok {
			t.Fatalf("%q reads with no page count", spec)
		}
		s.SelectInOrder(order)
	} else {
		s.Select(func(n int) ([]int, error) { return resolvePageRanges(spec, n) })
	}
	for i := range count {
		w := float64(100 + i)
		p := &typeset.Page{Width: w, Height: 200, Content: []typeset.Fragment{
			&typeset.Path{Ops: []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 1, Y: 1}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: w - 1, Y: 1}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: 1, Y: 100}}}, {Kind: typeset.ClosePath}},
				Fill: &typeset.Fill{Color: typeset.Color{R: float64(i%7) / 7, A: 1}}},
		}}
		if err := s.Page(ctx, p); err != nil {
			return nil, err
		}
	}
	var buf bytes.Buffer
	if err := s.Close(ctx, &typeset.Document{}, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// TestPageRangeOrder_WritesWhatTheCountResolves writes, deciding each page
// as it comes, the bytes a selection resolved against the page count
// writes, and fails where it fails, for every kind of part and their
// mixes, on documents of one to nine pages.
func TestPageRangeOrder_WritesWhatTheCountResolves(t *testing.T) {
	t.Parallel()
	specs := []string{
		"1", "3", "2-4", "3-", "-3", "even", "odd", "last", "!1", "!last", "odd,!1",
		"1-3,!2", "3,1", "1,1", "3,1-4", "!2,3,1", "last,1", "1,last", "even,odd",
		"odd,even", "3-,1", "5,2-3,last", "!odd", "2-,!last", "last,!last", "odd,odd,2",
		"even,!4-", "4-6,1-2,!5", "LAST , 2", "9", "1-3,!1-3",
	}
	for _, spec := range specs {
		for count := 1; count <= 9; count++ {
			want, wantErr := selectPagesOut(t, spec, count, false)
			got, err := selectPagesOut(t, spec, count, true)
			if (err != nil) != (wantErr != nil) {
				t.Errorf("%q of %d pages: error %v, want %v", spec, count, err, wantErr)
				continue
			}
			if err != nil {
				if !errors.Is(err, ErrInvalidConvertOptions) || err.Error() != wantErr.Error() {
					t.Errorf("%q of %d pages: error %v, want %v", spec, count, err, wantErr)
				}
				continue
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%q of %d pages: other bytes than the selection resolved at the end", spec, count)
			}
		}
	}
}

// TestConvert_TextSelectionHoldsOnlyWhatItsOrderNeeds converts a long
// text source under page selections whose pages come in their order and
// holds about what the conversion without a selection holds, where a
// selection that writes a page later than it comes holds that page alone.
func TestConvert_TextSelectionHoldsOnlyWhatItsOrderNeeds(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	// Three hundred paragraphs lay out 47 pages: a selection that holds
	// every page holds six times what the conversion without one does.
	src := strings.Repeat(strings.Repeat("The committee discusses the annual budget in great detail. ", 10)+"\n", 300)
	peakOf := func(opts ...TextOption) (int64, int) {
		peak, pages := budgetPeak(t, func(l *slog.Logger) *Conversion {
			return FromText(strings.NewReader(src), append([]TextOption{WithConvertFontDirs(dir), WithConvertLogger(l)}, opts...)...)
		})
		return peak, pages
	}
	whole, pages := peakOf()
	if pages < 40 {
		t.Fatalf("%d pages, want a long document", pages)
	}
	specs := []string{"1", "2-5", "odd", "last", "!1", fmt.Sprintf("%d,1", pages/2), "3-,1"}
	if raceEnabled {
		// The account a conversion logs is the same without the race
		// detector, and a conversion takes a second under it: under the
		// detector two selections run, one in order and the one that holds
		// a page while later ones are written.
		specs = []string{"odd", "3-,1"}
	}
	for _, spec := range specs {
		peak, _ := peakOf(WithPageRanges(spec))
		if peak > whole+whole/2 {
			t.Errorf("%q: peak %d, want about the %d of the conversion without a selection", spec, peak, whole)
		}
	}
	if _, err := FromText(strings.NewReader(src), WithConvertFontDirs(dir), WithPageRanges(fmt.Sprintf("%d", pages+1))).WriteTo(context.Background(), io.Discard); !errors.Is(err, ErrInvalidConvertOptions) || !errors.Is(err, ErrInvalidPageRange) {
		t.Errorf("a page past the last: %v, want ErrInvalidConvertOptions and ErrInvalidPageRange", err)
	}
}
