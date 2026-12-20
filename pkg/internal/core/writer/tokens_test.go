package writer

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// plainWriter is an io.Writer that lends no buffer, so the serializer
// appends its tokens into fresh memory.
type plainWriter struct{ buf bytes.Buffer }

func (w *plainWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }

// tokenWriters returns the writers a token is checked through, each with
// the function that returns what it holds once written: a plain writer, a
// bytes.Buffer, a bufio.Writer of the package's size, and one of 16 bytes,
// smaller than the longer tokens, whose free room cannot hold them.
func tokenWriters() map[string]func() (io.Writer, func() string) {
	buffered := func(size int) func() (io.Writer, func() string) {
		return func() (io.Writer, func() string) {
			var out bytes.Buffer
			bw := bufio.NewWriterSize(&out, size)
			return bw, func() string { _ = bw.Flush(); return out.String() }
		}
	}
	return map[string]func() (io.Writer, func() string){
		"plain": func() (io.Writer, func() string) {
			w := &plainWriter{}
			return w, func() string { return w.buf.String() }
		},
		"bytes.Buffer": func() (io.Writer, func() string) {
			w := &bytes.Buffer{}
			return w, w.String
		},
		"bufio":    buffered(BufferSize),
		"bufio 16": buffered(16),
	}
}

// oldName is the spelling the serializer gave a name through fmt-era code:
// a slash, then each byte or its #XX escape.
func oldName(n string) string {
	var b strings.Builder
	b.WriteByte('/')
	for i := 0; i < len(n); i++ {
		if needsNameEscape(n[i]) {
			fmt.Fprintf(&b, "#%c%c", hexDigit(n[i]>>4), hexDigit(n[i]&0x0f))
		} else {
			b.WriteByte(n[i])
		}
	}
	return b.String()
}

// TestSerialize_TokensMatchTheirFmtForms pins that the integers, reals,
// indirect references, names and object headers the serializer appends in
// place spell what the fmt and strconv forms it replaced spelled, through a
// writer that lends a buffer, one that does not, and one whose buffer is
// smaller than the token.
func TestSerialize_TokensMatchTheirFmtForms(t *testing.T) {
	ctx := context.Background()
	type tc struct {
		obj  ast.PdfObject
		want string
	}
	var cases []tc
	for _, v := range []int64{0, 1, -1, 9, 65535, 9999999999, 12345678901, math.MaxInt64, math.MinInt64} {
		cases = append(cases, tc{ast.PdfInt(v), strconv.FormatInt(v, 10)})
	}
	for _, v := range []float64{
		0, 1, -1, 0.5, -0.5, 0.00001, -0.00001, 1e-7, -1e-7, 1e-12,
		1e15, -1e15, 1e20, -1e20, 9.3e18, 123456789012345, 595.276, 841.89, 0.000123456,
		11, -11, 11.04, -11.04, 0.1000000015, 0.3333333333333333, 0.7071067811865476,
		1.00000005, 612.34567891, -0.000123456789,
	} {
		cases = append(cases, tc{ast.PdfReal(v), formatReal(v)})
	}
	for _, r := range []ast.PdfIndirectRef{{ObjectNum: 0}, {ObjectNum: 1}, {ObjectNum: math.MaxInt32, GenNum: 65535}, {ObjectNum: 1234567890, GenNum: 7}, {ObjectNum: -3}} {
		cases = append(cases, tc{r, fmt.Sprintf("%d %d R", r.ObjectNum, r.GenNum)})
	}
	for _, n := range []string{"Type", "A#b c/(d)", "Name\x7fwith\x80bytes and a length past sixteen", ""} {
		cases = append(cases, tc{ast.PdfName(n), oldName(n)})
	}
	cases = append(cases, tc{ast.PdfDict{"Zeta": ast.PdfInt(1), "Alpha": ast.PdfArray{ast.PdfIndirectRef{ObjectNum: 1234567890}, ast.PdfReal(0.5)}},
		"<< /Alpha [1234567890 0 R 0.5] /Zeta 1>>"})
	for name, mk := range tokenWriters() {
		for _, c := range cases {
			w, got := mk()
			if _, err := Serialize(ctx, w, c.obj); err != nil {
				t.Fatalf("%s: %#v: %v", name, c.obj, err)
			}
			if g := got(); g != c.want {
				t.Errorf("%s: %#v written %q, want %q", name, c.obj, g, c.want)
			}
		}
		for _, h := range [][2]int{{0, 0}, {1, 65535}, {1234567890, 0}, {math.MaxInt32, 65535}} {
			w, got := mk()
			if _, err := SerializeIndirect(ctx, w, h[0], h[1], ast.PdfNull{}); err != nil {
				t.Fatal(err)
			}
			if g, want := got(), fmt.Sprintf("%d %d obj\n", h[0], h[1])+"null\nendobj\n"; g != want {
				t.Errorf("%s: header %v written %q, want %q", name, h, g, want)
			}
		}
	}
}

// TestAppendPadded_MatchesFmt pins the xref table's zero padding against
// the %0*d verb it replaced, past its width and below zero included.
func TestAppendPadded_MatchesFmt(t *testing.T) {
	for _, v := range []int64{0, 1, 9, 10, 65535, 9999999999, 12345678901, math.MaxInt64, -1, -42, math.MinInt64} {
		for _, width := range []int{5, 10} {
			if got, want := string(appendPadded([]byte("x"), v, width)), "x"+fmt.Sprintf("%0*d", width, v); got != want {
				t.Errorf("appendPadded(%d, %d) = %q, want %q", v, width, got, want)
			}
		}
	}
}

// TestWriteXRefTable_LinesMatchTheirFmtForms pins every line of a
// cross-reference table, the subsection headers and the 20-byte entries
// (ISO 32000-1, 7.5.4), against the fmt forms they replaced, through each
// kind of writer.
func TestWriteXRefTable_LinesMatchTheirFmtForms(t *testing.T) {
	records := []XRefRecord{
		{ObjNum: 0, Offset: 0, Generation: 65535, Free: true},
		{ObjNum: 1, Offset: 12345678901},
		{ObjNum: 2, Offset: 15, Generation: 65535},
		{ObjNum: 7, Offset: 123},
	}
	want := "xref\n" + fmt.Sprintf("%d %d\n", 0, 3) +
		fmt.Sprintf("%010d %05d f\r\n", 0, 65535) +
		fmt.Sprintf("%010d %05d n\r\n", int64(12345678901), 0) +
		fmt.Sprintf("%010d %05d n\r\n", 15, 65535) +
		fmt.Sprintf("%d %d\n", 7, 1) +
		fmt.Sprintf("%010d %05d n\r\n", 123, 0)
	for name, mk := range tokenWriters() {
		w, got := mk()
		if _, err := WriteXRefTable(context.Background(), w, records, ast.PdfDict{"Size": ast.PdfInt(8)}); err != nil {
			t.Fatal(err)
		}
		g := got()
		if !strings.HasPrefix(g, want) {
			t.Errorf("%s: table written\n%q\nwant it to start\n%q", name, g, want)
		}
	}
}
