package layout

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestMaskBorder_Warns checks that a mask border, which litho does not
// draw, is reported.
func TestMaskBorder_Warns(t *testing.T) {
	t.Parallel()
	res := run(t, doc(el(sty(width(6), height(6), bg(red), func(s *css.Style) { s.MaskBorder.Source = "a.png" }))), page(6, 6))
	for _, w := range res.Warnings {
		if strings.Contains(w.Message, "mask border") {
			return
		}
	}
	t.Errorf("warnings %+v", res.Warnings)
}
