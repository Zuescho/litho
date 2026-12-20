package compliance

import "testing"

// TestBuildNameToGID_KeepsTheLowestGID pins the glyph a name selects when the
// program labels several glyphs with it: the lowest GID, whatever order the
// table is read in.
func TestBuildNameToGID_KeepsTheLowestGID(t *testing.T) {
	names := map[uint16]string{1: "a", 2: "b", 3: "c", 4: "d"}
	for gid := uint16(5); gid < 64; gid++ {
		names[gid] = "a"
	}
	for range 20 {
		if got := buildNameToGID(names)["a"]; got != 1 {
			t.Fatalf("buildNameToGID()[%q] = %d, want 1", "a", got)
		}
	}
}
