package pdf

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// refusedWriter fails its test on any write: a write that is refused must
// write nothing.
type refusedWriter struct{ t *testing.T }

func (w refusedWriter) Write(p []byte) (int, error) {
	w.t.Helper()
	w.t.Errorf("%d bytes written by a write that fails", len(p))
	return len(p), nil
}

// longSignedFormPDF builds a one-page document whose form lists a parent
// named with name over three signed signature fields on the page, all signed
// by one dictionary.
func longSignedFormPDF(name string) []byte {
	kids, refs := formWalkKids(6, 4, 3, true, 5)
	parent := "<< /T (" + name + ") /Kids " + refs + " >>"
	return formWalkPDF("[4 0 R]", refs, append([]string{parent, formWalkSignature}, kids...)...)
}

// TestDroppedSignaturesPastTheBoundFailTheWrite pins that an output that
// drops the signatures of a document whose list cannot be made whole, a
// parent named 100 KB over three signed fields under a text bound of 64 KiB,
// fails with ErrFormTooLarge, an invalid input, and writes nothing, on every
// surface of the list: Writer.WriteTo after an edit and after a scratch
// write that recorded the list, Split, Merge, Compose and Pipeline.WriteTo. Without
// WithSignatureRemoval the refusal comes first, ErrSignaturesDropped. A write
// that keeps the signatures succeeds, and the list of a document within the
// bound is whole.
func TestDroppedSignaturesPastTheBoundFailTheWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	limits := WithLimits(models.Limits{MaxStreamBytes: 1 << 20})
	open := func(t *testing.T, data []byte) *Reader {
		t.Helper()
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), limits)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { r.Close() })
		return r
	}
	long := longSignedFormPDF(strings.Repeat("n", 100_000))
	tooLarge := func(t *testing.T, what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrFormTooLarge) || !IsInvalidInput(err) {
			t.Errorf("%s = %v, want ErrFormTooLarge, an invalid input", what, err)
		}
	}
	sentinel := []models.DroppedSignature{{Field: "sentinel"}}

	t.Run("WriteTo", func(t *testing.T) {
		t.Parallel()
		w := NewWriter(open(t, long))
		defer w.Close()
		w.FlattenForm()
		dst := slices.Clone(sentinel)
		tooLarge(t, "WriteTo", w.WriteTo(ctx, refusedWriter{t}, WithSignatureRemoval(), WithDroppedSignatures(&dst)))
		if !slices.Equal(dst, sentinel) || w.DroppedSignatures() != nil {
			t.Errorf("after the failed write: WithDroppedSignatures %v, DroppedSignatures %v; want both untouched", dst, w.DroppedSignatures())
		}
		if err := w.WriteTo(ctx, refusedWriter{t}); !errors.Is(err, ErrSignaturesDropped) {
			t.Errorf("WriteTo without WithSignatureRemoval = %v, want ErrSignaturesDropped", err)
		}
	})
	t.Run("WriteTo after a scratch write", func(t *testing.T) {
		t.Parallel()
		// A remediation or a staged read writes the document to a scratch
		// file first: the list is recorded there, and the write of the output
		// fails on it.
		w := NewWriter(open(t, long))
		defer w.Close()
		w.FlattenForm()
		path, err := w.writeTempFile(ctx, w, "litho-dropped-*.pdf")
		if err != nil {
			t.Fatalf("a scratch write: %v", err)
		}
		removeTempFile(w.reader.doc.Logger, path)
		if !errors.Is(w.droppedSignatures.err, ErrFormTooLarge) {
			t.Fatalf("recorded %v, want ErrFormTooLarge", w.droppedSignatures.err)
		}
		if err := w.WriteTo(ctx, refusedWriter{t}); !errors.Is(err, ErrSignaturesDropped) {
			t.Errorf("WriteTo without WithSignatureRemoval = %v, want ErrSignaturesDropped", err)
		}
		tooLarge(t, "WriteTo", w.WriteTo(ctx, refusedWriter{t}, WithSignatureRemoval()))
	})
	t.Run("incremental write", func(t *testing.T) {
		t.Parallel()
		w := NewWriter(open(t, long))
		defer w.Close()
		if err := w.RotatePages(90, 1); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteTo(ctx, io.Discard); err != nil || len(w.DroppedSignatures()) != 0 {
			t.Errorf("an incremental write = %v, dropped %v; want success and none", err, w.DroppedSignatures())
		}
	})
	t.Run("Split, Merge, Compose", func(t *testing.T) {
		t.Parallel()
		r := open(t, long)
		tooLarge(t, "Split", Split(ctx, r, []int{1}, refusedWriter{t}, WithSignatureRemoval()))
		tooLarge(t, "Merge", Merge(ctx, []*Reader{r, r}, refusedWriter{t}, WithSignatureRemoval()))
		tooLarge(t, "Compose", Compose(ctx, 200, 200, []Placement{{Source: r}}, refusedWriter{t}, WithSignatureRemoval()))
		if err := Split(ctx, r, []int{1}, refusedWriter{t}); !errors.Is(err, ErrSignaturesDropped) {
			t.Errorf("Split without WithSignatureRemoval = %v, want ErrSignaturesDropped", err)
		}
	})
	t.Run("Pipeline", func(t *testing.T) {
		t.Parallel()
		var result models.PipelineResult
		res, err := NewPipeline().Open(open(t, long)).Split([]int{1}).WriteTo(ctx, refusedWriter{t}, WithSignatureRemoval())
		if res != nil {
			result = *res
		}
		tooLarge(t, "Pipeline.WriteTo", err)
		if len(result.DroppedSignatures) != 0 {
			t.Errorf("PipelineResult.DroppedSignatures = %v after the failure, want none", result.DroppedSignatures)
		}
	})
	t.Run("within the bound", func(t *testing.T) {
		t.Parallel()
		w := NewWriter(open(t, longSignedFormPDF("p")))
		defer w.Close()
		w.FlattenForm()
		if err := w.WriteTo(ctx, io.Discard, WithSignatureRemoval()); err != nil {
			t.Fatalf("WriteTo: %v", err)
		}
		want := []models.DroppedSignature{{Field: "p.k0"}, {Field: "p.k1"}, {Field: "p.k2"}}
		if got := w.DroppedSignatures(); !slices.Equal(got, want) {
			t.Errorf("DroppedSignatures = %v, want %v", got, want)
		}
	})
}
