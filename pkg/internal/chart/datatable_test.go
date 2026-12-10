package chart

import (
	"context"
	"math"
	"testing"
)

// TestOfficeLabelExcess_DataTable gives back to the value axis's count
// the room a data table takes under the plot area beyond one line of the
// category labels (officeTableExcess).
func TestOfficeLabelExcess_DataTable(t *testing.T) {
	c := officeChart(1, 2)
	rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: c}
	st := TextStyle{Size: 10, Families: []string{"Ahem"}}
	x := &dim{category: true, lineAt: 100, ax: &Axis{Kind: CategoryAxis, Style: st}}
	x.table = &dataTable{top: 100, rowH: 15, series: make([]tableSeries, 3)}
	want := 60 - rd.officeLabelGap(x, st) - 10
	if got := rd.officeLabelExcess(x); math.Abs(got-want) > 1e-9 {
		t.Errorf("excess %.3f pt, want %.3f", got, want)
	}
}
