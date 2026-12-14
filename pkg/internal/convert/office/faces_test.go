package office

import "testing"

// TestLineShares locks that the line shares of a family PowerPoint was
// measured on are read by name, whatever its case, and a family without
// them has none.
func TestLineShares(t *testing.T) {
	t.Parallel()
	if line, typo, ok := LineShares("Calibri"); !ok || line != 1950.0/2500 || typo != 1536.0/2048 {
		t.Errorf("Calibri: %v, %v, %v", line, typo, ok)
	}
	if _, _, ok := LineShares("HELVETICA"); !ok {
		t.Error("Helvetica has no shares")
	}
	if _, _, ok := LineShares("Tahoma"); ok {
		t.Error("Tahoma has shares")
	}
}
