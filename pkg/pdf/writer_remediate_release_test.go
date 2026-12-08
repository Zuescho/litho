package pdf

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/remediation"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRemediateReleasesTheSourceOnceWritten pins that the first round
// releases the caches of the document it remediated once its output is
// written, before the output is judged: an object the engine resolved, and a
// font it cached, are no longer held when the revalidation reads the output.
// The engine marks the catalog it resolved in the cache itself, which only a
// cached copy carries, and caches a font under the catalog's number.
func TestRemediateReleasesTheSourceOnceWritten(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := probedPDF()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	w := NewWriter(r)
	defer w.Close()

	const marker = ast.PdfName("HeldInTheCache")
	run := func(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, _ []string) (*remediation.Report, error) {
		catalog, err := document.ResolveDict(ctx, doc, ast.PdfIndirectRef{ObjectNum: 1})
		if err != nil {
			return nil, err
		}
		catalog[marker] = ast.PdfBool(true)
		doc.SetCachedFont(1, "held")
		next := maps.Clone(catalog)
		delete(next, marker)
		next["PageLayout"] = ast.PdfName("SinglePage")
		alloc.AllocAt(1, next)
		return &remediation.Report{Fixed: []string{"set /PageLayout"}}, nil
	}
	var judged int
	var stillHeld []string
	revalidate := func(ctx context.Context, _ *Reader) ([]error, error) {
		judged++
		src := w.reader.doc
		catalog, err := document.ResolveDict(ctx, src, ast.PdfIndirectRef{ObjectNum: 1})
		if err != nil {
			return nil, err
		}
		if _, ok := catalog[marker]; ok {
			stillHeld = append(stillHeld, "the catalog the engine resolved")
		}
		if _, ok := src.CachedFont(1); ok {
			stillHeld = append(stillHeld, "the font the engine cached")
		}
		return nil, nil
	}
	if _, err := w.remediate(ctx, engineTarget, models.DefaultRegressionTolerance, revalidate, run); err != nil {
		t.Fatalf("remediate: %v", err)
	}
	if judged == 0 {
		t.Fatal("no output was revalidated")
	}
	if len(stillHeld) > 0 {
		t.Errorf("the source still holds %v when its output is judged", stillHeld)
	}
}

// TestRemediatedReaderValidatesAsAFreshOne pins that validating a Reader after
// remediating a Writer built on it gives, violation for violation and in the
// same order, the report a fresh Reader of the same bytes gives: the release
// of the remediated document's caches, format-violation record included,
// touches the Writer's copy alone. The remediations roll back (a strict
// tolerance refuses the text the aggressive fixes strip) and run more than
// one round, so every write of the source is followed.
func TestRemediatedReaderValidatesAsAFreshOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// A font key holding a hex string with a non-hex digit, which ISO 19005-2,
	// 6.1.6 forbids, gives the report a format violation the parser records.
	// The font dictionary is written without spaces and padded to its length,
	// so the offsets stay.
	const font = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding /ToUnicode 4 0 R >>"
	odd := "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding/ToUnicode 4 0 R/O<G>>>"
	odd += strings.Repeat(" ", len(font)-len(odd))
	data := bytes.Replace(pages12PDF(), []byte(font), []byte(odd), 1)
	report := func(r *Reader) []string {
		t.Helper()
		vs, err := r.ValidatePDFAReport(ctx, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFAReport: %v", err)
		}
		out := make([]string, len(vs))
		for i, v := range vs {
			out[i] = fmt.Sprintf("%s %s t%d %s | %s | %d", v.Specification, v.Clause, v.TestNumber, v.Description, v.Context, v.Omitted)
		}
		return out
	}
	fresh, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer fresh.Close()
	want := report(fresh)
	if !slices.ContainsFunc(want, func(s string) bool { return strings.Contains(s, "6.1.6") }) {
		t.Fatalf("the source draws no hex string violation: %v", want)
	}

	for _, validateFirst := range []bool{false, true} {
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if validateFirst {
			report(r)
		}
		w := NewWriter(r)
		rep, err := w.RemediatePDFA(ctx, models.PDFA2b, WithAggressiveFixes(), WithRegressionTolerance(strictTextTolerance))
		if err != nil {
			t.Fatalf("RemediatePDFA: %v", err)
		}
		if len(rep.RolledBack) == 0 {
			t.Fatalf("the remediation rolled nothing back, fixed %v", rep.Fixed)
		}
		var out bytes.Buffer
		if err := w.WriteTo(ctx, &out); err != nil {
			t.Fatalf("WriteTo: %v", err)
		}
		if got := report(r); !slices.Equal(got, want) {
			t.Errorf("validated first %v: the remediated Reader reports\n%v\nwhere a fresh one reports\n%v", validateFirst, got, want)
		}
		if err := w.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		r.Close()
	}
}

// TestRemediateReleaseLeavesTheReaderToOtherGoroutines pins that the release
// of the remediated document's caches keeps reading the Writer's Reader from
// another goroutine during a remediation safe, as [NewWriter] promises: the
// release touches the Writer's copy alone. Run under -race.
func TestRemediateReleaseLeavesTheReaderToOtherGoroutines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data := pages12PDF()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	want, err := r.ExtractText(ctx, 12)
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	done := make(chan struct{})
	readErr := make(chan error, 1)
	go func() {
		defer close(readErr)
		for {
			select {
			case <-done:
				return
			default:
			}
			got, err := r.ExtractText(ctx, 12)
			if err != nil || got != want {
				readErr <- fmt.Errorf("page 12 read %q, %v during the remediation, want %q", got, err, want)
				return
			}
			if _, err := r.ValidatePDFA(ctx, models.PDFA2b); err != nil {
				readErr <- err
				return
			}
		}
	}()
	w := NewWriter(r)
	_, remErr := w.RemediatePDFA(ctx, models.PDFA2b, WithAggressiveFixes(), WithRegressionTolerance(strictTextTolerance))
	close(done)
	if err := <-readErr; err != nil {
		t.Error(err)
	}
	if remErr != nil {
		t.Fatalf("RemediatePDFA: %v", remErr)
	}
	if err := w.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}
