package filter

import (
	"bytes"
	"context"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestDecodeLZWAndBrotli_AllocateTheOutputOnce pins that LZWDecode and
// BrotliDecode read their output as FlateDecode does, into one allocation of
// its size, with every pool emptied before each decode by a garbage
// collection.
//
// Not parallel, so no other test allocates while the heap is measured.
func TestDecodeLZWAndBrotli_AllocateTheOutputOnce(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector changes what the decoders allocate of their own")
	}
	want := sampleText(11, 1<<20+18)
	ctx := context.Background()
	cases := []struct {
		name   string
		data   []byte
		decode func([]byte) ([]byte, error)
		// readerBytes is what the decoder's reader allocates of its own for
		// this stream: about 2 MiB for LZW's codes, 3 MiB for Brotli's
		// window and tables, with half a MiB to spare.
		readerBytes uint64
	}{
		{"LZWDecode", lzwCompress(want), func(d []byte) ([]byte, error) {
			// compress/lzw widens its codes one code late, as /EarlyChange 0
			// says (ISO 32000-1, Table 8).
			return decodeLZW(ctx, d, ast.PdfDict{"EarlyChange": ast.PdfInt(0)}, limits.DefaultMaxStreamBytes)
		}, 5 << 19},
		{"BrotliDecode", brotliCompress(want), func(d []byte) ([]byte, error) {
			return decodeBrotli(ctx, d, limits.DefaultMaxStreamBytes)
		}, 7 << 19},
	}
	for _, c := range cases {
		const decodes = 4
		var total uint64
		for range decodes {
			runtime.GC()
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			got, err := c.decode(c.data)
			runtime.ReadMemStats(&after)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%s: %d bytes, %v; want its %d bytes", c.name, len(got), err, len(want))
			}
			if len(got) != cap(got) {
				t.Errorf("%s: output holds %d bytes in %d of capacity, want no spare capacity", c.name, len(got), cap(got))
			}
			total += after.TotalAlloc - before.TotalAlloc
		}
		if limit := uint64(decodes)*(uint64(len(want))+c.readerBytes) + 2<<20; total > limit {
			t.Errorf("%s: %d decodes of %d bytes allocated %d bytes, want under %d", c.name, decodes, len(want), total, limit)
		}
	}
}
