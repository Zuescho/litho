package document

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"testing"
)

// classicUpdates returns a file of n incremental updates (ISO 32000-1,
// 7.5.6) after its first section, each a classic cross-reference section that
// adds one object.
func classicUpdates(n int) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	off1 := buf.Len()
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	off2 := buf.Len()
	buf.WriteString("2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n")
	prev := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 3\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \ntrailer\n<< /Size 3 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", off1, off2, prev)
	for i := range n {
		num := 3 + i
		off := buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n[%d]\nendobj\n", num, i)
		xref := buf.Len()
		fmt.Fprintf(&buf, "xref\n%d 1\n%010d 00000 n \ntrailer\n<< /Size %d /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", num, off, num+1, prev, xref)
		prev = xref
	}
	return buf.Bytes()
}

// allocatedOpening returns the bytes opening data allocates.
func allocatedOpening(t *testing.T, data []byte) uint64 {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	runtime.ReadMemStats(&after)
	if err != nil || doc.Rebuilt {
		t.Fatalf("NewDocument: %v, rebuilt %v", err, doc != nil && doc.Rebuilt)
	}
	return after.TotalAlloc - before.TotalAlloc
}

// TestParseXRefChain_AllocatesLinearlyInSections pins that reading a chain of
// classic sections costs what the sections hold: copying the index once a
// section made a file of n sections, each adding an object, allocate in n
// squared. Four times the sections must allocate well under eight times the
// bytes; the copy made it sixteen.
func TestParseXRefChain_AllocatesLinearlyInSections(t *testing.T) {
	small := allocatedOpening(t, classicUpdates(1_000))
	large := allocatedOpening(t, classicUpdates(4_000))
	if large > 8*small {
		t.Errorf("1,000 sections allocate %d bytes and 4,000 allocate %d, %.1f times as much: want linear", small, large, float64(large)/float64(small))
	}
}

// TestHybridXRef_NewerSectionWinsOverAnOlderStream pins ISO 32000-1, 7.5.6 in a
// hybrid-reference file (7.5.8.4): an update after the hybrid section defines
// object 3 anew, and the older section's /XRefStm, which also lists object 3,
// does not override it, while the stream still overrides its own table.
func TestHybridXRef_NewerSectionWinsOverAnOlderStream(t *testing.T) {
	base, off3old, off3new := buildHybridPDF()
	var prev int
	if _, err := fmt.Sscanf(string(base[bytes.LastIndex(base, []byte("startxref\n")):]), "startxref\n%d", &prev); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	buf.Write(base)
	off3newest := buf.Len()
	buf.WriteString("3 0 obj\n<< /Type /Font /BaseFont /NewestFont >>\nendobj\n")
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n3 1\n%010d 00000 n \ntrailer\n<< /Size 5 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", off3newest, prev, xref)
	data := buf.Bytes()

	doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil || doc.Rebuilt {
		t.Fatalf("NewDocument: %v, rebuilt %v", err, doc != nil && doc.Rebuilt)
	}
	if got := doc.xrefEntries[3].Offset; got != int64(off3newest) {
		t.Errorf("object 3 is at %d, want the newest update's %d (the stream's is %d, the old table's %d)", got, off3newest, off3new, off3old)
	}

	// The revision before the update still reads the stream over its table.
	rev, err := doc.Revision(context.Background(), int64(len(base)))
	if err != nil {
		t.Fatal(err)
	}
	if got := rev.xrefEntries[3].Offset; got != off3new {
		t.Errorf("in the hybrid revision object 3 is at %d, want the stream's %d", got, off3new)
	}
}
