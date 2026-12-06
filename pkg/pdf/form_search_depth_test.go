package pdf

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// TestSetFormFieldPastItsSearchDepth pins that SetFormField searches the depth
// FormFields lists: a field 65 levels deep is listed and set, and one 66
// levels deep fails both with ErrFormTooLarge, an invalid input, never
// ErrFormFieldNotFound.
func TestSetFormFieldPastItsSearchDepth(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		levels   int
		tooLarge bool
	}{{65, false}, {66, true}} {
		data, name := formChainPDF(tc.levels, false)
		r, err := Open(t.Context(), bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		fields, listErr := r.FormFields(t.Context())
		w := NewWriter(r)
		w.SetFormField(name, "2")
		setErr := w.WriteTo(t.Context(), io.Discard)
		w.Close()
		if tc.tooLarge {
			if !errors.Is(listErr, ErrFormTooLarge) || !errors.Is(setErr, ErrFormTooLarge) || !IsInvalidInput(setErr) || errors.Is(setErr, ErrFormFieldNotFound) {
				t.Errorf("%d levels: FormFields %v, SetFormField %v; want ErrFormTooLarge from both", tc.levels, listErr, setErr)
			}
			continue
		}
		if listErr != nil || len(fields) != 1 || fields[0].Name != name || setErr != nil {
			t.Errorf("%d levels: FormFields %d fields, %v; SetFormField %v; want the field listed and set", tc.levels, len(fields), listErr, setErr)
		}
	}
}
