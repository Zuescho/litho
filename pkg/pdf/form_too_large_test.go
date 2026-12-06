package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// formChainPDF builds a document whose form lists one field, the root of a
// chain of levels fields each the parent of the next, the last terminal: a
// text field storing 1, or with sig a signed signature field. It returns the
// document and the fully qualified name of the last field.
func formChainPDF(levels int, sig bool) ([]byte, string) {
	objs := make([]string, 0, levels+1)
	parts := make([]string, 0, levels)
	for i := range levels - 1 {
		objs = append(objs, fmt.Sprintf("<< /T (f%d) /Kids [%d 0 R] >>", i, 5+i))
		parts = append(parts, fmt.Sprintf("f%d", i))
	}
	last := "<< /T (leaf) /FT /Tx /V (1) >>"
	if sig {
		last = fmt.Sprintf("<< /T (leaf) /FT /Sig /V %d 0 R >>", 4+levels)
		objs = append(objs, last, "<< /Type /Sig /ByteRange [0 10 20 10] /Contents <00> >>")
	} else {
		objs = append(objs, last)
	}
	return hostileFormPDF("", objs[:1], objs[1:]...), strings.Join(append(parts, "leaf"), ".")
}

// formFanOutPDF builds a document whose field tree gives one chain of fields
// 2^levels names: each level is a nameless field over two named fields that
// both list the next level.
func formFanOutPDF(levels int) []byte {
	objs := make([]string, 0, 3*levels+1)
	for i := range levels {
		node := 4 + 3*i
		objs = append(objs,
			fmt.Sprintf("<< /Kids [%d 0 R %d 0 R] >>", node+1, node+2),
			fmt.Sprintf("<< /T (a) /Kids [%d 0 R] >>", node+3),
			fmt.Sprintf("<< /T (b) /Kids [%d 0 R] >>", node+3),
		)
	}
	objs = append(objs, "<< /T (leaf) /FT /Tx /V (v) >>")
	return hostileFormPDF("", objs[:1], objs[1:]...)
}

// TestFormTooLargeAtEachBound pins that each listing of a form fails with
// ErrFormTooLarge, an invalid input, and returns nothing at each bound that
// would cut it: the count of fields the walk reads and the depth of the field
// tree (the text bound is pinned by TestFormFieldsTextBoundMovesWithMaxStreamBytes).
// HasFormFields answers on the same forms, and a full rewrite that flattens
// the form succeeds past the count of fields; past the depth it fails, since
// a signature may lie below, and HasSignatures does not answer "no".
func TestFormTooLargeAtEachBound(t *testing.T) {
	t.Parallel()

	tooLarge := func(t *testing.T, what string, n int, err error) {
		t.Helper()
		if !errors.Is(err, ErrFormTooLarge) || !IsInvalidInput(err) || n != 0 {
			t.Errorf("%s = %d entries, %v; want none and ErrFormTooLarge, an invalid input", what, n, err)
		}
	}
	open := func(t *testing.T, data []byte) *Reader {
		t.Helper()
		r, err := Open(t.Context(), bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		return r
	}
	flattenTo := func(t *testing.T, r *Reader, dst io.Writer) error {
		t.Helper()
		w := NewWriter(r)
		defer w.Close()
		w.FlattenForm()
		return w.WriteTo(t.Context(), dst, WithSignatureRemoval())
	}
	flattenErr := func(t *testing.T, r *Reader) error {
		t.Helper()
		return flattenTo(t, r, refusedWriter{t})
	}
	flatten := func(t *testing.T, r *Reader) {
		t.Helper()
		if err := flattenTo(t, r, io.Discard); err != nil {
			t.Errorf("FlattenForm: %v", err)
		}
	}

	t.Run("fields", func(t *testing.T) {
		t.Parallel()
		r := open(t, formFanOutPDF(30))
		fields, err := r.FormFields(t.Context())
		tooLarge(t, "FormFields", len(fields), err)
		data, err := r.FormData(t.Context())
		tooLarge(t, "FormData", len(data), err)
		if has, err := r.HasFormFields(t.Context()); err != nil || !has {
			t.Errorf("HasFormFields = %v, %v; want true", has, err)
		}
		flatten(t, r)
	})
	t.Run("depth", func(t *testing.T) {
		t.Parallel()
		within, _ := formChainPDF(65, false)
		if fields, err := open(t, within).FormFields(t.Context()); err != nil || len(fields) != 1 {
			t.Fatalf("a tree of 65 levels: %d fields, %v; want 1", len(fields), err)
		}
		deep, _ := formChainPDF(66, false)
		r := open(t, deep)
		fields, err := r.FormFields(t.Context())
		tooLarge(t, "FormFields", len(fields), err)
		data, err := r.FormData(t.Context())
		tooLarge(t, "FormData", len(data), err)
		// A full rewrite of a form the walk cannot read whole may drop a
		// signature it did not see.
		tooLarge(t, "FlattenForm", 0, flattenErr(t, r))
	})
	t.Run("signature depth", func(t *testing.T) {
		t.Parallel()
		within, _ := formChainPDF(65, true)
		if sigs, err := open(t, within).ExtractSignatures(t.Context()); err != nil || len(sigs) != 1 {
			t.Fatalf("a tree of 65 levels: %d signatures, %v; want 1", len(sigs), err)
		}
		deep, _ := formChainPDF(66, true)
		r := open(t, deep)
		sigs, err := r.ExtractSignatures(t.Context())
		tooLarge(t, "ExtractSignatures", len(sigs), err)
		results, err := r.VerifySignatures(t.Context(), nil)
		tooLarge(t, "VerifySignatures", len(results), err)
		has, err := r.HasSignatures(t.Context())
		if has {
			t.Error("HasSignatures = true for a signature it cannot reach")
		}
		tooLarge(t, "HasSignatures", 0, err)
		tooLarge(t, "FlattenForm", 0, flattenErr(t, r))
	})
}
