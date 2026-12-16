package text

import "testing"

// vdmxTable returns a VDMX table of one group for every ratio, holding one
// entry: ppem pixels an em, yMax above the baseline and yMin below it.
func vdmxTable(ppem uint16, yMax, yMin int16) []byte {
	return []byte{
		0, 1, 0, 1, 0, 1, // version, numRecs, numRatios
		1, 0, 0, 0, // the 0:0:0 range, which holds every ratio
		0, 12, // the group's offset
		0, 1, byte(ppem), byte(ppem), // recs, startsz, endsz
		byte(ppem >> 8), byte(ppem), byte(uint16(yMax) >> 8), byte(yMax), byte(uint16(yMin) >> 8), byte(yMin),
	}
}

func TestVDMXExtent(t *testing.T) {
	table := vdmxTable(13, 12, -3)
	if yMax, yMin, ok := vdmxExtent(table, 13); !ok || yMax != 12 || yMin != -3 {
		t.Fatalf("vdmxExtent(13) = %d, %d, %t, want 12, -3, true", yMax, yMin, ok)
	}
	if _, _, ok := vdmxExtent(table, 14); ok {
		t.Fatal("vdmxExtent(14) answered for a size the table does not hold")
	}
	for n := range table {
		if _, _, ok := vdmxExtent(table[:n], 13); ok {
			t.Fatalf("vdmxExtent answered for a table cut at %d bytes", n)
		}
	}
}

func FuzzVDMXExtent(f *testing.F) {
	valid := vdmxTable(13, 12, -3)
	f.Add(valid, 13)
	f.Add(valid[:len(valid)/2], 13)
	f.Fuzz(func(_ *testing.T, table []byte, ppem int) {
		vdmxExtent(table, ppem)
	})
}
