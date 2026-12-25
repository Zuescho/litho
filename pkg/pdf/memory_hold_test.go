package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/models"
)

// objectsPDF returns a document of one page, whose content is lines lines of
// text, with objects more objects that the catalog names.
func objectsPDF(objects, lines int) []byte {
	var content, names strings.Builder
	content.WriteString("BT /F1 1 Tf 1 TL 10 90 Td\n")
	for i := range lines {
		fmt.Fprintf(&content, "(line %d) ' 0 0 0 rg 1 0 0 1 0 0 Tm\n", i)
	}
	content.WriteString("ET")
	for i := range objects {
		fmt.Fprintf(&names, "%d 0 R ", 6+i)
	}
	bodies := []string{
		"<</Type/Catalog/Pages 2 0 R/Parts[" + names.String() + "]>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>",
		fmt.Sprintf("<</Length %d>>stream\n%s\nendstream", content.Len(), content.String()),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	}
	for i := range objects {
		bodies = append(bodies, fmt.Sprintf("<</S/P/K %d/Title(part %d)/A<</O/Layout/Width %d>>>>", i, i, i))
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(bodies))
	for i, body := range bodies {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(bodies)+1)
	for _, at := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", at)
	}
	fmt.Fprintf(&out, "trailer<</Root 1 0 R/Size %d>>\nstartxref\n%d\n%%%%EOF\n", len(bodies)+1, start)
	return out.Bytes()
}

// peakWriter keeps the most its pool holds while something writes to it.
type peakWriter struct {
	io.Writer
	pool *MemoryPool
	peak *atomic.Int64
}

func (w peakWriter) Write(b []byte) (int, error) {
	if held := w.pool.Stats().Held; held > w.peak.Load() {
		w.peak.Store(held)
	}
	return w.Writer.Write(b)
}

// TestMemoryPool_CountsDocuments pins that an open document counts for its
// index, then for the objects parsed, that an operation on it counts for more,
// and that closing it gives everything back.
func TestMemoryPool_CountsDocuments(t *testing.T) {
	t.Parallel()
	const objects = 20_000
	src := objectsPDF(objects, 1)
	pool := NewMemoryPool(1 << 30)
	ctx := ContextWithMemoryPool(t.Context(), pool)
	r, err := Open(ctx, bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatal(err)
	}
	index := pool.Stats().Held
	if index < objects*100 {
		t.Errorf("%d bytes held for the index of %d objects", index, objects)
	}
	var peak atomic.Int64
	if err := NewWriter(r).WriteTo(ctx, peakWriter{io.Discard, pool, &peak}, WithFullRewrite()); err != nil {
		t.Fatal(err)
	}
	if peak.Load() < objects*1000 {
		t.Errorf("%d bytes held while %d objects are written", peak.Load(), objects)
	}
	if _, err := r.ValidatePDFA(ctx, models.PDFA2b); err != nil {
		t.Fatal(err)
	}
	if parsed := pool.Stats().Held; parsed <= index || parsed >= peak.Load() {
		t.Errorf("%d bytes held for the objects parsed, want more than the %d of the index and less than the %d of the write", parsed, index, peak.Load())
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if held := pool.Stats().Held; held != 0 {
		t.Errorf("%d bytes held once the document is closed", held)
	}
}

// TestMemoryPool_GarbageDocument pins that a Reader nobody closes gives back
// its memory once nothing reaches it.
func TestMemoryPool_GarbageDocument(t *testing.T) {
	t.Parallel()
	src := objectsPDF(1000, 1)
	pool := NewMemoryPool(1 << 30)
	if _, err := Open(ContextWithMemoryPool(t.Context(), pool), bytes.NewReader(src), int64(len(src))); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		runtime.GC()
		if pool.Stats().Held == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("%d bytes held for a document nothing reaches", pool.Stats().Held)
}

// TestMemoryPool_DocumentsShare pins that requests which convert, merge what
// they converted with other documents, remediate the result and draw it, more
// of them at once than the pool has room for, all end, with the bytes they
// write without a pool.
func TestMemoryPool_DocumentsShare(t *testing.T) {
	t.Parallel()
	big, small := objectsPDF(3000, 1), objectsPDF(20, 1)
	request := func(ctx context.Context, out io.Writer) error {
		var converted, merged, remediated bytes.Buffer
		if _, err := FromText(strings.NewReader("a line")).WriteTo(ctx, &converted); err != nil {
			return fmt.Errorf("converting: %w", err)
		}
		var open []*Reader
		defer func() {
			for _, r := range open {
				_ = r.Close()
			}
		}()
		for _, src := range [][]byte{converted.Bytes(), big, small, big} {
			r, err := Open(ctx, bytes.NewReader(src), int64(len(src)))
			if err != nil {
				return fmt.Errorf("opening: %w", err)
			}
			open = append(open, r)
		}
		if err := Merge(ctx, open, &merged); err != nil {
			return fmt.Errorf("merging: %w", err)
		}
		r, err := Open(ctx, bytes.NewReader(merged.Bytes()), int64(merged.Len()))
		if err != nil {
			return fmt.Errorf("opening the merge: %w", err)
		}
		open = append(open, r)
		w := NewWriter(r)
		if _, err := w.RemediatePDFA(ctx, models.PDFA2b); err != nil {
			return fmt.Errorf("remediating: %w", err)
		}
		if err := w.WriteTo(ctx, &remediated); err != nil {
			return fmt.Errorf("writing: %w", err)
		}
		if _, err := out.Write(remediated.Bytes()); err != nil {
			return err
		}
		return r.RenderPage(ctx, 1, func(img image.Image) error {
			_, err := out.Write(img.(*image.NRGBA).Pix)
			return err
		}, WithRenderDPI(72))
	}

	var alone bytes.Buffer
	if err := request(t.Context(), &alone); err != nil {
		t.Fatal(err)
	}
	const size = 20 << 20 // one remediation takes about half
	pool := NewMemoryPool(size)
	var peak atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			var out bytes.Buffer
			if err := request(ContextWithMemoryPool(t.Context(), pool), peakWriter{&out, pool, &peak}); err != nil {
				t.Error(err)
			} else if !bytes.Equal(out.Bytes(), alone.Bytes()) {
				t.Error("other bytes under pressure")
			}
		})
	}
	wg.Wait()
	time.Sleep(50 * time.Millisecond) // the pool keeps the memory of a page a moment for the next
	s := pool.Stats()
	t.Logf("%+v, peak %d", s, peak.Load())
	if s.Waits == 0 || s.Held != 0 || peak.Load() > 2*size {
		t.Errorf("%+v, %d bytes at the most, want requests that waited and nothing held", s, peak.Load())
	}
}

// TestMemoryPool_DocumentWaitsEnd pins that what opens, reads or writes a
// document waits for the pool, and returns the error of its context when that
// ends first.
func TestMemoryPool_DocumentWaitsEnd(t *testing.T) {
	t.Parallel()
	src := objectsPDF(5000, 20_000)
	pool := NewMemoryPool(32 << 20)
	r, err := Open(ContextWithMemoryPool(t.Context(), pool), bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	calls := map[string]func(ctx context.Context) error{
		"open": func(ctx context.Context) error {
			_, err := Open(ctx, bytes.NewReader(src), int64(len(src)))
			return err
		},
		"write":    func(ctx context.Context) error { return NewWriter(r).WriteTo(ctx, io.Discard) },
		"merge":    func(ctx context.Context) error { return Merge(ctx, []*Reader{r, r}, io.Discard) },
		"validate": func(ctx context.Context) error { _, err := r.ValidatePDFA(ctx, models.PDFA2b); return err },
		"remediate": func(ctx context.Context) error {
			_, err := NewWriter(r).RemediatePDFA(ctx, models.PDFA2b)
			return err
		},
		"text":     func(ctx context.Context) error { _, err := r.ExtractText(ctx, 1); return err },
		"elements": func(ctx context.Context) error { _, err := r.ExtractTextElements(ctx, 1); return err },
	}

	// A page as large as the pool fills it until its use returns.
	poster := openRecompressSource(t, oneImagePDF(30, 20, "", make([]byte, 30*20*3)))
	err = poster.RenderPage(ContextWithMemoryPool(t.Context(), pool), 1, func(image.Image) error {
		for name, call := range calls {
			ctx, cancel := context.WithTimeout(ContextWithMemoryPool(t.Context(), pool), 50*time.Millisecond)
			if err := call(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: %v, want the error of the context", name, err)
			}
			cancel()
		}
		return nil
	}, WithRenderDPI(360))
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range calls {
		if err := call(ContextWithMemoryPool(t.Context(), pool)); err != nil {
			t.Errorf("%s once there is room: %v", name, err)
		}
	}
}
