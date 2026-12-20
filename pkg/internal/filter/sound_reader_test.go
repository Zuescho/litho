package filter

import (
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestNewSoundStreamReader_RefusesWhatRefuseSalvagedRefuses pins that the
// reader a sound stream reader hands on reads whole data to io.EOF and the
// bytes a decoder refusing salvaged data returns, and fails, at its end or
// before, on every stream that decoder refuses: Flate data without its
// Adler-32 checksum, without its zlib header, cut short or without its
// final block, LZW data without its EOD code, and a chain it decodes whole.
func TestNewSoundStreamReader_RefusesWhatRefuseSalvagedRefuses(t *testing.T) {
	plain := bytes.Repeat([]byte("whole rows of samples "), 40)
	zl := zlibCompress(plain)
	var raw bytes.Buffer
	fw, err := flate.NewWriter(&raw, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := fw.Flush(); err != nil {
		t.Fatal(err)
	}
	synced := append([]byte{0x78, 0x9c}, raw.Bytes()...)
	short := []byte("a sample run")
	flateStream := func(data []byte) ast.PdfStream {
		return ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}, data)
	}
	for name, s := range map[string]ast.PdfStream{
		"whole Flate":      flateStream(zl),
		"no checksum":      flateStream(zl[:len(zl)-4]),
		"no zlib header":   flateStream(zl[2:]),
		"cut short":        flateStream(zl[:len(zl)/2]),
		"no final block":   flateStream(synced),
		"whole LZW":        ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("LZWDecode")}, lzwCompress(plain)),
		"LZW without EOD":  ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("LZWDecode")}, lzwLiterals(t, short)),
		"LZW with EOD":     ast.NewStream(ast.PdfDict{"Filter": ast.PdfName("LZWDecode")}, lzwLiterals(t, short, 257)),
		"whole chain":      ast.NewStream(ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("ASCIIHexDecode"), ast.PdfName("FlateDecode")}}, []byte(hexOf(zl)+">")),
		"salvaged chain":   ast.NewStream(ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("ASCIIHexDecode"), ast.PdfName("FlateDecode")}}, []byte(hexOf(zl[:len(zl)-4])+">")),
		"unfiltered bytes": ast.NewStream(ast.PdfDict{}, plain),
	} {
		ctx := context.Background()
		d := NewDecoder(nil, limits.Default())
		want, report, werr := d.RefuseSalvaged().DecodeStreamReport(ctx, s)
		wantOK := werr == nil && !report.Incomplete() && len(report.Salvaged) == 0
		var got []byte
		rc, err := d.NewSoundStreamReader(ctx, s)
		if err == nil {
			got, err = io.ReadAll(rc)
			if closeErr := rc.Close(); err == nil {
				err = closeErr
			}
		}
		if (err == nil) != wantOK || (wantOK && !bytes.Equal(got, want)) {
			t.Errorf("%s: sound reader %d bytes, %v; refusing decoder %d bytes, ok %t (%v)", name, len(got), err, len(want), wantOK, werr)
		}
		if err != nil && !errors.Is(err, ErrSalvagedStream) {
			t.Logf("%s: %v", name, err)
		}
	}
}

// hexOf returns data as ASCIIHexDecode writes it.
func hexOf(data []byte) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, 2*len(data))
	for _, b := range data {
		out = append(out, digits[b>>4], digits[b&15])
	}
	return string(out)
}
