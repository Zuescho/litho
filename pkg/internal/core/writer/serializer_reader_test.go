package writer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestSerialize_CopiesAStreamFromItsReader checks that a stream that can be
// read in pieces is written from its reader, never read whole, with the
// bytes and /Length a stream read whole gets, and that a reader yielding
// another count of bytes than the stream states fails.
func TestSerialize_CopiesAStreamFromItsReader(t *testing.T) {
	t.Parallel()
	data := strings.Repeat("0123456789", 10_000)
	whole := func(context.Context) ([]byte, error) { return nil, errors.New("read whole") }
	s := ast.NewLazyStreamReader(ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}, int64(len(data)), whole, func() io.Reader {
		return strings.NewReader(data)
	})
	var got bytes.Buffer
	if _, err := Serialize(t.Context(), &got, s); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if _, err := Serialize(t.Context(), &want, ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}, []byte(data))); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Errorf("a stream copied from its reader writes %d bytes unlike the %d of the same stream read whole", got.Len(), want.Len())
	}

	for _, n := range []int64{int64(len(data)) - 1, int64(len(data)) + 1} {
		short := ast.NewLazyStreamReader(ast.PdfDict{}, n, whole, func() io.Reader { return strings.NewReader(data) })
		if _, err := Serialize(t.Context(), io.Discard, short); err == nil {
			t.Errorf("a stream stating %d bytes of a reader of %d was written, want an error", n, len(data))
		}
	}
}
