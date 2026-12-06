package pdf

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// TestSetFormFieldPastItsSearchDepth pins that SetFormField reports a field
// its search cannot reach for its depth bound as ErrFormTooLarge, an invalid
// input, rather than ErrFormFieldNotFound, and sets one within the bound.
func TestSetFormFieldPastItsSearchDepth(t *testing.T) {
	t.Parallel()

	set := func(levels int) error {
		data, name := formChainPDF(levels, false)
		r, err := Open(t.Context(), bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		w := NewWriter(r)
		defer w.Close()
		w.SetFormField(name, "2")
		return w.WriteTo(t.Context(), io.Discard)
	}
	if err := set(33); err != nil {
		t.Errorf("a field 33 levels deep: %v", err)
	}
	if err := set(34); !errors.Is(err, ErrFormTooLarge) || !IsInvalidInput(err) || errors.Is(err, ErrFormFieldNotFound) {
		t.Errorf("a field 34 levels deep: %v, want ErrFormTooLarge", err)
	}
}
