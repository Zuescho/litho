package xlsx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestOpsBox checks that the bounds of a path count the points its ops
// use alone: a glyph far from the origin, moved to, lined, curved and
// closed, is bounded by its own points, not by the unused zero points of
// a move's, a line's or a close's array.
func TestOpsBox(t *testing.T) {
	ops := []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: 100, Y: 90}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 130, Y: 90}}},
		{Kind: typeset.CurveTo, P: [3]typeset.Point{{X: 140, Y: 100}, {X: 140, Y: 120}, {X: 130, Y: 130}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: 100, Y: 130}}},
		{Kind: typeset.ClosePath},
	}
	x0, y0, x1, y1 := opsBox(ops)
	if x0 != 100 || y0 != 90 || x1 != 140 || y1 != 130 {
		t.Errorf("box %v %v %v %v, want 100 90 140 130", x0, y0, x1, y1)
	}
}
