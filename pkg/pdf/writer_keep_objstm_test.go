package pdf

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/models"
)

// packingSource returns a tagged document of three pages, with its objects
// packed into object streams or each on its own, at PDF 1.7 either way.
func packingSource(t *testing.T, packed bool) []byte {
	t.Helper()
	src := strings.Repeat("A paragraph of text.\n\n", 40)
	data, _ := convertText(t, convertFontDir(t), src+"\f"+src+"\f"+src, WithDefaultLanguage("en"))
	if !packed {
		data = rewritten(t, data, WithVersion("1.4"))
		data = rewritten(t, data, WithVersion("1.7"))
	}
	if got := bytes.Contains(data, []byte(objStmMarker)); got != packed || !bytes.HasPrefix(data, []byte("%PDF-1.7")) {
		t.Fatalf("source of version %q packed: %v, want 1.7 and %v", data[:8], got, packed)
	}
	return data
}

// rewritten returns data written in full with opts.
func rewritten(t *testing.T, data []byte, opts ...WriteOption) []byte {
	t.Helper()
	out, err := writeWithOptions(t, data, nil, nil, append([]WriteOption{WithFullRewrite()}, opts...))
	if err != nil {
		t.Fatalf("rewriting: %v", err)
	}
	return out
}

// TestFullRewrite_KeepsObjectStreams checks that every operation that writes a
// new file packs its objects when a source of it does, declaring PDF 1.5 or
// later, that one packed source among several is enough whatever its place,
// and that sources without object streams get none.
func TestFullRewrite_KeepsObjectStreams(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	secret := models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES256, Permissions: -1}
	edit := func(edit func(*Writer) error, opts ...WriteOption) func(*testing.T, []byte, []byte) []byte {
		return func(t *testing.T, src, _ []byte) []byte {
			t.Helper()
			out, err := writeWithOptions(t, src, func(w *Writer) {
				if err := edit(w); err != nil {
					t.Fatal(err)
				}
			}, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
	}
	for name, op := range map[string]func(t *testing.T, src, other []byte) []byte{
		"full rewrite":  edit(func(*Writer) error { return nil }, WithFullRewrite()),
		"page deletion": edit(func(w *Writer) error { return w.DeletePages(2) }),
		"encryption":    edit(func(*Writer) error { return nil }, WithEncryption(secret)),
		"decryption": func(t *testing.T, src, _ []byte) []byte {
			t.Helper()
			enc := rewritten(t, src, WithEncryption(secret))
			return rewritten(t, enc, WithEncryptionRemoval())
		},
		"signature removal": func(t *testing.T, src, _ []byte) []byte {
			t.Helper()
			signed, err := writeWithOptions(t, src, func(w *Writer) { w.Sign(newCMSTestSigner(t)) }, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			return rewritten(t, signed, WithSignatureRemoval())
		},
		"split": func(t *testing.T, src, _ []byte) []byte {
			t.Helper()
			var out bytes.Buffer
			if err := Split(ctx, openWith(t, src, ""), []int{1, 2}, &out); err != nil {
				t.Fatal(err)
			}
			return out.Bytes()
		},
		"merge, first": func(t *testing.T, src, other []byte) []byte {
			t.Helper()
			var out bytes.Buffer
			if err := Merge(ctx, []*Reader{openWith(t, src, ""), openWith(t, other, "")}, &out); err != nil {
				t.Fatal(err)
			}
			return out.Bytes()
		},
		"merge, last": func(t *testing.T, src, other []byte) []byte {
			t.Helper()
			var out bytes.Buffer
			if err := Merge(ctx, []*Reader{openWith(t, other, ""), openWith(t, src, "")}, &out); err != nil {
				t.Fatal(err)
			}
			return out.Bytes()
		},
		"compose": func(t *testing.T, src, other []byte) []byte {
			t.Helper()
			var out bytes.Buffer
			placements := []Placement{{Source: openWith(t, other, ""), Page: 1, TargetPage: 1, Scale: 1}, {Source: openWith(t, src, ""), Page: 1, TargetPage: 2, Scale: 1}}
			if err := Compose(ctx, 595, 842, placements, &out); err != nil {
				t.Fatal(err)
			}
			return out.Bytes()
		},
		"pipeline of a split, a merge and an edit": func(t *testing.T, src, other []byte) []byte {
			t.Helper()
			return runPipeline(t, NewPipeline().Open(openWith(t, src, "")).Split([]int{1}).Merge([]*Reader{openWith(t, other, "")}).
				Apply(func(_ context.Context, w *Writer) error { return w.RotatePages(90) }))
		},
		"PDF/A-2b remediation": edit(func(w *Writer) error { _, err := w.RemediatePDFA(ctx, models.PDFA2b); return err }),
		"PDF/A-3b remediation": edit(func(w *Writer) error { _, err := w.RemediatePDFA(ctx, models.PDFA3b); return err }),
		"PDF/UA-1 remediation": edit(func(w *Writer) error {
			w.SetMetadata(models.Metadata{Title: "T"})
			_, err := w.RemediatePDFUA(ctx, models.PDFUA1)
			return err
		}, WithFullRewrite()),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			packed, plain := packingSource(t, true), packingSource(t, false)
			out := op(t, packed, plain)
			if !bytes.Contains(out, []byte(objStmMarker)) || !bytes.Contains(out, []byte("/Type /XRef")) {
				t.Error("the output of a packed source holds no object stream")
			}
			if v := openWith(t, out, "").Version(); v < "1.5" {
				t.Errorf("the packed output declares PDF %s", v)
			}
			if out := op(t, plain, plain); bytes.Contains(out, []byte(objStmMarker)) || bytes.Contains(out, []byte("/Type /XRef")) {
				t.Error("the output of a source without object streams holds one, or a cross-reference stream")
			}
		})
	}
}

// TestFullRewrite_LeavesObjectStreamsOut checks the outputs of packed sources
// that cannot hold object streams: a version before PDF 1.5 (ISO 32000-1,
// 7.5.7), PDF/A-1 (ISO 19005-1, 6.1.4), claimed by a source or reached by a
// remediation, and an encryption that leaves streams in the clear. Each is
// written, without an error, with every object on its own.
func TestFullRewrite_LeavesObjectStreamsOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	toPDFA1 := func(ctx context.Context, w *Writer) error {
		_, err := w.RemediatePDFA(ctx, models.PDFA1b)
		return err
	}
	pdfa1 := func(t *testing.T) []byte {
		t.Helper()
		return runPipeline(t, NewPipeline().Open(openWith(t, packingSource(t, true), "")).Apply(toPDFA1))
	}
	for name, tc := range map[string]struct {
		write   func(t *testing.T, packed []byte) []byte
		version string
	}{
		"PDF 1.4 asked for": {func(t *testing.T, packed []byte) []byte {
			t.Helper()
			return rewritten(t, packed, WithVersion("1.4"))
		}, "1.4"},
		"a source that declares PDF 1.4": {func(t *testing.T, packed []byte) []byte {
			t.Helper()
			return rewritten(t, bytes.Replace(packed, []byte("%PDF-1.7"), []byte("%PDF-1.4"), 1))
		}, "1.4"},
		"PDF/A-1 remediation": {func(t *testing.T, packed []byte) []byte {
			t.Helper()
			return runPipeline(t, NewPipeline().Open(openWith(t, packed, "")).Apply(toPDFA1))
		}, "1.4"},
		"PDF/A-1 remediation, a later version asked for": {func(t *testing.T, packed []byte) []byte {
			t.Helper()
			return runPipeline(t, NewPipeline().Open(openWith(t, packed, "")).Apply(toPDFA1), WithFullRewrite(), WithVersion("1.7"))
		}, "1.7"},
		"PDF/A-1 remediation of a merge": {func(t *testing.T, packed []byte) []byte {
			t.Helper()
			return runPipeline(t, NewPipeline().Open(openWith(t, packed, "")).Merge([]*Reader{openWith(t, packed, "")}).Apply(toPDFA1))
		}, "1.4"},
		"merge into a PDF/A-1 file": {func(t *testing.T, packed []byte) []byte {
			t.Helper()
			var out bytes.Buffer
			if err := Merge(ctx, []*Reader{openWith(t, pdfa1(t), ""), openWith(t, packed, "")}, &out); err != nil {
				t.Fatal(err)
			}
			return out.Bytes()
		}, "1.7"},
		"packed source that claims PDF/A-1": {func(t *testing.T, _ []byte) []byte {
			t.Helper()
			claims := rewritten(t, pdfa1(t), WithObjectStreams())
			if !bytes.Contains(claims, []byte(objStmMarker)) {
				t.Fatal("the source is not packed")
			}
			return rewritten(t, claims)
		}, "1.5"},
		"kept encryption with streams in the clear": {func(t *testing.T, packed []byte) []byte {
			t.Helper()
			src := craftEncrypted(t, models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES128, Permissions: -1}, func(d ast.PdfDict) {
				d["StmF"] = ast.PdfName("Identity")
			})
			out, err := writeWithOptions(t, src, func(w *Writer) {
				if err := w.InsertPages(0, openWith(t, packed, "")); err != nil {
					t.Fatal(err)
				}
			}, nil, []WriteOption{WithFullRewrite()})
			if err != nil {
				t.Fatal(err)
			}
			return out
		}, "1.7"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := tc.write(t, packingSource(t, true))
			if bytes.Contains(out, []byte("/ObjStm")) || bytes.Contains(out, []byte("/Type /XRef")) {
				t.Error("the output holds an object stream or a cross-reference stream")
			}
			if !bytes.HasPrefix(out, []byte("%PDF-"+tc.version)) {
				t.Errorf("header %q, want PDF %s", out[:8], tc.version)
			}
			if n, err := openWith(t, out, "").PageCount(ctx); err != nil || n == 0 {
				t.Errorf("PageCount = %d, %v", n, err)
			}
		})
	}
}
