package pdf

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// imagePagesPDF builds n pages, each painting an image of its own of about
// size bytes of random samples, stored without a filter.
func imagePagesPDF(n, size int) []byte {
	rng := rand.New(rand.NewPCG(1, 2))
	side := 1
	for side*side*3 < size {
		side++
	}
	samples := make([]byte, side*side*3)
	kids := make([]byte, 0, 8*n)
	for i := range n {
		kids = fmt.Appendf(kids, "%d 0 R ", 3+3*i)
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, n),
	}
	const content = "q 600 0 0 780 6 6 cm /Im Do Q"
	for i := range n {
		for j := range samples {
			samples[j] = byte(rng.Uint32())
		}
		base := 3 + 3*i
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R /Resources << /XObject << /Im %d 0 R >> >> >>", base+1, base+2),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
			fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n%s\nendstream", side, side, len(samples), samples),
		)
	}
	return buildPDF(objs)
}

// liveHeapProbe is a destination that reads the live heap, after a
// collection, each time every more bytes have reached it, and keeps the
// largest reading and the bytes written.
type liveHeapProbe struct {
	out        bytes.Buffer
	next, step int
	peak       uint64
}

func (p *liveHeapProbe) Write(b []byte) (int, error) {
	n, err := p.out.Write(b)
	if p.out.Len() >= p.next {
		p.next = p.out.Len() + p.step
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		p.peak = max(p.peak, ms.HeapAlloc)
	}
	return n, err
}

// mergeTwice merges two copies of data, opened under lim, and returns the
// output and the live heap the merge added at its largest while writing, the
// output it wrote aside.
func mergeTwice(t *testing.T, data []byte, lim models.Limits) ([]byte, uint64) {
	t.Helper()
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	sources := make([]*Reader, 2)
	for i := range sources {
		r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)), WithLimits(lim))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		sources[i] = r
	}
	probe := &liveHeapProbe{step: 4 << 20}
	probe.out.Grow(2*len(data) + 1<<20)
	if err := Merge(context.Background(), sources, probe); err != nil {
		t.Fatal(err)
	}
	return probe.out.Bytes(), probe.peak - min(probe.peak, base.HeapAlloc+uint64(probe.out.Cap()))
}

// TestMerge_HoldsTheCopiedStreamsWithinTheCacheBound pins that a merge holds
// the data of the streams it copies within the bound a source's parsed
// objects may hold, 64 MiB for a MaxStreamBytes of 16 MiB, however many pages
// it writes: the copies past it read their data from the source when written.
// Doubling the pages leaves the merge's live heap where it was, where it held
// every copied stream until the output was written, and the output is the
// one the same merge writes with every copy kept.
func TestMerge_HoldsTheCopiedStreamsWithinTheCacheBound(t *testing.T) {
	if raceEnabled || testing.Short() {
		t.Skip("writes 200 MB of pages; the live heap is read without the race detector")
	}
	lim := models.Limits{MaxStreamBytes: 16 << 20}
	const bound = 64 << 20
	small := imagePagesPDF(96, 512<<10)
	large := imagePagesPDF(192, 512<<10)
	_, smallPeak := mergeTwice(t, small, lim)
	got, largePeak := mergeTwice(t, large, lim)
	t.Logf("live heap at its largest: %d MiB for 96 pages a source, %d MiB for 192", smallPeak>>20, largePeak>>20)
	if largePeak > bound+16<<20 {
		t.Errorf("the merge of 192 pages a source held %d MiB, past the %d MiB bound", largePeak>>20, bound>>20)
	}
	if largePeak > smallPeak+8<<20 {
		t.Errorf("doubling the pages took the live heap from %d to %d MiB", smallPeak>>20, largePeak>>20)
	}
	want, _ := mergeTwice(t, large, models.Limits{MaxStreamBytes: 1 << 30})
	if !bytes.Equal(got, want) {
		t.Errorf("the merge wrote %d bytes, not the %d it writes keeping every copy", len(got), len(want))
	}
}
