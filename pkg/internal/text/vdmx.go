package text

import (
	"encoding/binary"
	"fmt"
)

// maxVDMXTableBytes bounds the VDMX table [Face.PixelExtent] reads: a
// group lists at most 256 sizes of 6 bytes, and a face of the core fonts
// carries one to three groups. Anti-DoS guard, not a format limit.
const maxVDMXTableBytes = 64 << 10

// PixelExtent returns the extent above and below the baseline, in whole
// pixels, the face's VDMX table records for a device whose pixels are
// square at ppem pixels an em (OpenType 1.9, VDMX table): yMax, and yMin
// as a negative or zero count; false when the face has no table, no group
// for a square pixel, or no entry for ppem. GDI sizes a font's height from
// it. It reads the table from the face's file, and answers false for a
// document face and for a named instance of a variable font.
func (fc *Face) PixelExtent(ppem int) (yMax, yMin int, ok bool) {
	if fc.src == nil || fc.doc != nil || fc.named != nil || ppem <= 0 || ppem > 0xFFFF {
		return 0, 0, false
	}
	table, err := fc.readVDMX()
	if err != nil || table == nil {
		return 0, 0, false
	}
	return vdmxExtent(table, ppem)
}

// readVDMX reads the face's VDMX table, nil when it has none.
func (fc *Face) readVDMX() ([]byte, error) {
	file, size, err := fc.src.open(fc.src.path)
	if err != nil {
		return nil, err
	}
	defer file.Close() // read-only file: Close reports nothing a read did not
	records, err := readTableDirectory(file, size, fc.dir)
	if err != nil {
		return nil, err
	}
	rec, found := findRecord(records, "VDMX")
	if !found {
		return nil, nil
	}
	if rec.Length > maxVDMXTableBytes {
		return nil, fmt.Errorf("table VDMX of %d bytes past the %d-byte bound", rec.Length, maxVDMXTableBytes)
	}
	table := make([]byte, rec.Length)
	if _, err := file.ReadAt(table, int64(rec.Offset)); err != nil {
		return nil, fmt.Errorf("reading table VDMX: %w", err)
	}
	return table, nil
}

// vdmxExtent returns the entry for ppem of the first group of table, a
// VDMX table, whose ratio range holds a square pixel: a range of
// yStartRatio to yEndRatio over xRatio holding 1, or the 0:0:0 range that
// matches every ratio.
func vdmxExtent(table []byte, ppem int) (yMax, yMin int, ok bool) {
	if len(table) < 6 {
		return 0, 0, false
	}
	ratios := int(binary.BigEndian.Uint16(table[4:6]))
	offsets := 6 + 4*ratios
	if len(table) < offsets+2*ratios {
		return 0, 0, false
	}
	for i := range ratios {
		r := table[6+4*i : 10+4*i]
		x, start, end := r[1], r[2], r[3]
		if (x != 0 || start != 0 || end != 0) && (start > x || x > end) {
			continue
		}
		group := int(binary.BigEndian.Uint16(table[offsets+2*i:]))
		if group+4 > len(table) {
			return 0, 0, false
		}
		n := int(binary.BigEndian.Uint16(table[group:]))
		for e := range n {
			at := group + 4 + 6*e
			if at+6 > len(table) {
				return 0, 0, false
			}
			if int(binary.BigEndian.Uint16(table[at:])) == ppem {
				return int(int16(binary.BigEndian.Uint16(table[at+2:]))), int(int16(binary.BigEndian.Uint16(table[at+4:]))), true //nolint:gosec // yMax and yMin are signed
			}
		}
		return 0, 0, false
	}
	return 0, 0, false
}
