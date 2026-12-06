package parser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
)

// limitedParser returns a parser over src whose values may hold at most limit
// bytes.
func limitedParser(src string, limit int64) *Parser {
	data := []byte(src)
	r := ioat.NewReader(bytes.NewReader(data), int64(len(data)), 0)
	return NewParser(lexer.NewLexer(r)).WithObjectLimit(limit)
}

// distinctKeys returns n dictionary entries of distinct keys.
func distinctKeys(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "/K%d %d ", i, i)
	}
	return b.String()
}

// TestParseObject_ValuesPastTheLimitAreRefusedWhole pins that an object whose
// values would hold more than the limit fails with ErrObjectTooLarge wherever
// the limit falls: inside an array, a dictionary's keys or values, or an
// object nested in either. No container hands back the elements read before
// it, which would read as the whole object.
func TestParseObject_ValuesPastTheLimitAreRefusedWhole(t *testing.T) {
	t.Parallel()
	const limit = 16 << 10
	kids := strings.Repeat("<< /FT /Tx /T (k) /V (1) >> ", 200)
	cases := map[string]string{
		"array of dictionaries":           "[" + kids + "]",
		"dictionary value":                "<< /Kids [" + kids + "] /T (p) >>",
		"dictionary keys":                 "<< " + distinctKeys(2000) + ">>",
		"nested arrays":                   strings.Repeat("[", 50) + strings.Repeat("1000 ", 2000) + strings.Repeat("]", 50),
		"references":                      "[" + strings.Repeat("12 0 R ", 1000) + "]",
		"strings":                         "[" + strings.Repeat("(abcdefgh) ", 1000) + "]",
		"indirect object":                 "1 0 obj\n[" + kids + "]\nendobj",
		"array missing its closing token": "[" + kids,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			obj, err := limitedParser(src, limit).ParseObject(context.Background())
			if !errors.Is(err, ErrObjectTooLarge) {
				t.Fatalf("parsing %d bytes under a limit of %d returned %T, %v; want ErrObjectTooLarge", len(src), limit, obj, err)
			}
			if obj != nil {
				t.Errorf("the refused object came back as %T", obj)
			}
		})
	}
}

// TestParseObject_ChargesWhatTheValueHolds pins that the parser's running
// charge for an object it read is [ast.ValueBytes] of that object: the parser
// and a document's object cache count a value by one definition.
func TestParseObject_ChargesWhatTheValueHolds(t *testing.T) {
	t.Parallel()
	cases := []string{
		"null", "true", "12", "300", "-1", "1.5", "/Name", "(a string)", "<414243>", "12 0 R",
		"[]", "[1 2 3]", "[1000 2000 (s) /N 5 0 R]",
		"<<>>", "<< /A 1 >>", "<< /A 1 /A 2 >>",
		"<< " + strings.Repeat("/K 1 ", 9) + ">>",
		"<< /Kids [" + strings.Repeat("<< /T (k) /V 1000 >> ", 300) + "] /T (p) >>",
		"<< " + distinctKeys(2000) + ">>",
		"[[[1] [2 [3]]] << /D << /E [4 5] >> >>]",
		"1 0 obj << /Length 3 >>\nstream\nabc\nendstream\nendobj",
	}
	for _, src := range cases {
		p := limitedParser(src, 1<<30)
		obj, err := p.ParseObject(context.Background())
		if err != nil {
			t.Fatalf("%.40q: %v", src, err)
		}
		if got, want := p.Held(), ast.ValueBytes(obj); got != want {
			t.Errorf("%.40q: the parser charged %d bytes, the value holds %d", src, got, want)
		}
	}
}

// TestParseObject_StreamDataIsNotCharged pins that a stream's data counts
// nothing against the limit: the lazy stream reads it when asked, so a stream
// of far more data than the limit parses as long as its dictionary fits.
func TestParseObject_StreamDataIsNotCharged(t *testing.T) {
	t.Parallel()
	data := strings.Repeat("0123456789", 10_000)
	src := fmt.Sprintf("1 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj", len(data), data)
	obj, err := limitedParser(src, 1024).ParseObject(context.Background())
	if err != nil {
		t.Fatalf("a stream of %d bytes of data under a 1 KiB limit failed: %v", len(data), err)
	}
	stream, ok := obj.(ast.PdfStream)
	if !ok {
		t.Fatalf("the stream came back as %T", obj)
	}
	if got, err := stream.Bytes(context.Background()); err != nil || string(got) != data {
		t.Errorf("the stream's data read %d bytes, %v; want %d", len(got), err, len(data))
	}
}

// TestParseObject_NoLimitChargesNothing pins that a parser given no limit, as
// a content stream's is, reads any size and charges nothing.
func TestParseObject_NoLimitChargesNothing(t *testing.T) {
	t.Parallel()
	src := "[" + strings.Repeat("1000 ", 100_000) + "]"
	for _, limit := range []int64{0, -1} {
		p := limitedParser(src, limit)
		obj, err := p.ParseObject(context.Background())
		if err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
		if n := len(obj.(ast.PdfArray)); n != 100_000 {
			t.Errorf("limit %d: %d elements, want 100,000", limit, n)
		}
		if p.Held() != 0 {
			t.Errorf("limit %d: charged %d bytes", limit, p.Held())
		}
	}
}
