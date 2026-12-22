package chart

import (
	"context"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestRender_PieLabelsInLinearTime checks that a pie of 32,000 labelled
// points is drawn in time linear in its labels: whether Office's layout
// places the chart reads every label, and each label measured asks.
func TestRender_PieLabelsInLinearTime(t *testing.T) {
	vals := make([]Value, MaxPoints)
	for i := range vals {
		vals[i] = Num(1)
	}
	c := &Chart{Rules: OfficeRules, Groups: []*Group{{Kind: Pie, VaryColors: true, Series: []*Series{{
		Name: "R", Values: Data{Values: vals, Cached: true},
		Labels: Labels{ShowValue: true, Placement: LabelBestFit, Style: TextStyle{Size: 1}},
	}}}}}
	start := time.Now()
	frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 500, Height: 300})
	if d := time.Since(start); d > testlimit.Duration(5*time.Second) {
		t.Errorf("drawing took %v", d)
	}
	if len(frags) == 0 {
		t.Error("nothing drawn")
	}
}
