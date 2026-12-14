package ods

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestChartData_ReadsARangeOnceAndChargesIt checks that a chart range is
// read from the cells once for every chart that names it, its values
// charged to the budget, rows and columns alike, and that a range the
// budget cannot hold reads nothing.
func TestChartData_ReadsARangeOnceAndChargesIt(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	r := &reader{ctx: ctx}
	reads := 0
	k := chartRange{ref: "S.A1:S.A100"}
	for range 10 {
		got := r.chartData(k, func() []chart.Value { reads++; return make([]chart.Value, 100) })
		if len(got) != 100 {
			t.Fatalf("%d values", len(got))
		}
	}
	for range 10 {
		r.chartGrid(k, func() [][]chart.Value {
			reads++
			return [][]chart.Value{make([]chart.Value, 50), make([]chart.Value, 50)}
		})
	}
	if reads != 2 || mem.Held() != 200*chartValueCost {
		t.Errorf("%d reads, %d bytes held; want 2 and %d", reads, mem.Held(), 200*chartValueCost)
	}
	if got := r.chartData(chartRange{ref: "S.B1:S.B99999"}, func() []chart.Value { return make([]chart.Value, 4*chart.MaxPoints) }); got != nil || !errors.Is(mem.Err(), limits.ErrMemoryBudget) {
		t.Errorf("a range past the budget gives %d values, budget %v", len(got), mem.Err())
	}
}
