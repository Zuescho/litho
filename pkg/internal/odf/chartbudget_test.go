package odf

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestChartFromDocument_ChargesTheStyledPoints checks that the points a
// chart:data-point styles are charged to the budget as they are made: 20
// series of one data point repeated 32,000 times, 3 KB of XML, hold 340
// MB, which a budget of 4 MiB refuses before the reader makes them.
func TestChartFromDocument_ChargesTheStyledPoints(t *testing.T) {
	ser := `<chart:series chart:style-name="s1" chart:values-cell-range-address="Sheet1.B2:Sheet1.B3"><chart:data-point chart:style-name="dp" chart:repeated="32000"/></chart:series>`
	root, err := ParseXML(context.Background(), []byte(chartContent(chartStyles, "line", "", strings.Repeat(ser, 20))))
	if err != nil {
		t.Fatal(err)
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	if _, err := ChartFromDocument(ctx, root, nil); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("err = %v, want the budget's refusal", err)
	}
	if mem.Peak() > 4<<20 {
		t.Errorf("peak %d past the budget", mem.Peak())
	}

	root, err = ParseXML(context.Background(), []byte(chartContent(chartStyles, "line", "", ser)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, mem, done = limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	c, err := ChartFromDocument(ctx, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Groups[0].Series[0].Points); n != 32000 || mem.Held() < int64(n)*chartPointCost {
		t.Errorf("%d points, %d bytes held", n, mem.Held())
	}
}
