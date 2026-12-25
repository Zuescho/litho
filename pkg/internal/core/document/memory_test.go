package document

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestOpeningBytes pins where the number of objects of a file comes from.
func TestOpeningBytes(t *testing.T) {
	t.Parallel()
	body := strings.Repeat("%", 100_000)
	for name, tc := range map[string]struct {
		file    string
		objects int64
	}{
		"trailer":                {body + "trailer<</Size 1200/Root 1 0 R>>\nstartxref\n0\n%%EOF", 1200},
		"trailer, spaces":        {body + "trailer<</Size  \r\n 1200/Root 1 0 R>>\nstartxref\n0\n%%EOF", 1200},
		"cross-reference stream": {"7 0 obj<</Type/XRef/Size 900/W[1 2 1]>>stream" + body + "startxref\n0\n%%EOF", 900},
		"linearized": {
			"xref\n0 5\ntrailer<</Size 1500/Prev 90000>>" + body + "trailer<</Size 40>>\nstartxref\n0\n%%EOF", 1500,
		},
		"more than fits":     {body + "trailer<</Size 99999999999>>\nstartxref\n0\n%%EOF", 5002},
		"past an int64":      {body + "trailer<</Size 99999999999999999999>>", 1000},
		"no number":          {body + "trailer<</Size/Root>>", 1000},
		"none, a scan opens": {body, 1000},
		"empty":              {"", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := OpeningBytes(strings.NewReader(tc.file), int64(len(tc.file))); got != tc.objects*openEntryBytes {
				t.Errorf("%d objects, want %d", got/openEntryBytes, tc.objects)
			}
		})
	}
}

// TestDocument_CountsWhatItKeeps pins that a document a pool counts adds the
// objects it parses and the data of the streams it reads, once each, and gives
// them back with its caches and as it closes.
func TestDocument_CountsWhatItKeeps(t *testing.T) {
	t.Parallel()
	const length = 3 << 20
	var file bytes.Buffer
	file.WriteString("%PDF-1.7\n1 0 obj\n<</Type/Catalog/Pages 2 0 R>>\nendobj\n")
	pages := file.Len()
	file.WriteString("2 0 obj\n<</Type/Pages/Kids[]/Count 0>>\nendobj\n")
	stream := file.Len()
	fmt.Fprintf(&file, "3 0 obj\n<</Length %d>>stream\n%s\nendstream\nendobj\n", length, strings.Repeat("a", length))
	start := file.Len()
	fmt.Fprintf(&file, "xref\n0 4\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \ntrailer<</Size 4/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", 9, pages, stream, start)

	doc, err := NewDocument(t.Context(), bytes.NewReader(file.Bytes()), int64(file.Len()), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	pool := limits.NewPool(1<<30, 1, nil)
	opened, err := limits.HoldOpening[Document](limits.ContextWithPool(t.Context(), pool), 1)
	if err != nil {
		t.Fatal(err)
	}
	doc.CountIn(opened)
	held := func(what string, atLeast, below int64) {
		t.Helper()
		if n := pool.Stats().Held; n < atLeast || n >= below {
			t.Errorf("%s: %d bytes held, want %d to %d", what, n, atLeast, below)
		}
	}
	held("opened", 1, 1<<20)
	obj, err := doc.Resolve(t.Context(), ast.PdfIndirectRef{ObjectNum: 3})
	if err != nil {
		t.Fatal(err)
	}
	held("parsed", 1, 1<<20)
	for range 2 {
		if _, err := obj.(ast.PdfStream).Bytes(t.Context()); err != nil {
			t.Fatal(err)
		}
		held("read", length, length+1<<20)
	}
	doc.ClearCaches()
	held("caches cleared", 0, 1<<20)
	doc.Resident().Close()
	held("closed", 0, 1)
}
