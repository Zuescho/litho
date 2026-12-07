package filter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestReadAtMost_MatchesReadAllOverALimit checks ReadAtMost against
// io.ReadAll over io.LimitReader, on a reader over a stream decoded whole and
// on readers that stream, end early or fail: the same bytes, the same error,
// and a result with no spare capacity.
func TestReadAtMost_MatchesReadAllOverALimit(t *testing.T) {
	t.Parallel()

	data := sampleText(3, 100_000)
	failure := errors.New("damaged")
	readers := map[string]func() io.Reader{
		"decoded whole": func() io.Reader { return newWholeReader(data) },
		"one byte at a time": func() io.Reader {
			return iotest.OneByteReader(bytes.NewReader(data))
		},
		"data then an error": func() io.Reader {
			return io.MultiReader(bytes.NewReader(data[:70_000]), iotest.ErrReader(failure))
		},
		"an error with the last bytes": func() io.Reader {
			return iotest.DataErrReader(bytes.NewReader(data))
		},
	}
	for name, open := range readers {
		for _, n := range []int64{0, 1, 69_999, 70_000, 99_999, 100_000, 100_001, 1 << 30} {
			want, wantErr := io.ReadAll(io.LimitReader(open(), n))
			got, gotErr := ReadAtMost(context.Background(), open(), n)
			if !bytes.Equal(got, want) || fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
				t.Errorf("%s, at most %d: %d bytes, %v; want %d bytes, %v", name, n, len(got), gotErr, len(want), wantErr)
			}
			if len(got) != cap(got) {
				t.Errorf("%s, at most %d: %d bytes in %d of capacity", name, n, len(got), cap(got))
			}
		}
	}
}

// TestNewStreamReader_TellsTheLengthOfAWholeStream checks that a stream the
// reader decodes whole, unfiltered or through a filter that does not stream,
// is read by ReadAtMost through the one allocation of its length.
func TestNewStreamReader_TellsTheLengthOfAWholeStream(t *testing.T) {
	t.Parallel()

	data := sampleText(5, 50_000)
	for name, stream := range map[string]ast.PdfStream{
		"unfiltered": ast.NewStream(ast.PdfDict{}, data),
		"ASCIIHexDecode": ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("ASCIIHexDecode")},
			[]byte(fmt.Sprintf("%X>", data))),
	} {
		rc, err := NewStreamReader(context.Background(), stream)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if w, ok := rc.(*wholeReader); !ok || w.Len() != len(data) {
			t.Fatalf("%s: reader %T does not tell the %d bytes it holds", name, rc, len(data))
		}
		got, err := ReadAtMost(context.Background(), rc, 1<<30)
		if err != nil || !bytes.Equal(got, data) || cap(got) != len(data) {
			t.Fatalf("%s: %d bytes in %d of capacity, %v; want its %d bytes", name, len(got), cap(got), err, len(data))
		}
	}
}
