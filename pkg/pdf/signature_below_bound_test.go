package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/models"
)

// deepSignedPDF builds a document whose fields f0 to f69 each parent the
// next, the last over a signed signature field s at depth 70, past the depth
// the walks read: listed from the form with fields, and shown on the page with
// annots.
func deepSignedPDF(fields, annots string) []byte {
	const depth = 70
	objs := make([]string, 0, depth+2)
	for i := range depth {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf("/Parent %d 0 R ", 3+i)
		}
		objs = append(objs, fmt.Sprintf("<< /T (f%d) %s/Kids [%d 0 R] >>", i, parent, 5+i))
	}
	objs = append(objs,
		fmt.Sprintf("<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /P 3 0 R /Parent %d 0 R /T (s) /FT /Sig /V %d 0 R >>", 3+depth, 5+depth),
		formWalkSignature)
	return formWalkPDF(fields, annots, objs...)
}

// TestSignatureBelowTheBoundIsNeverDroppedUnseen pins that an output that
// would drop the signatures of a form the walk could not read whole is never
// written: a signed field at depth 70, listed in /Fields and shown on the page,
// listed in /Fields alone, or shown only on the page under a /Parent chain
// past the bound. Where the walk saw the signature, the refusal without
// WithSignatureRemoval is ErrSignaturesDropped and with it ErrFormTooLarge;
// where it did not, both are ErrFormTooLarge, and HasSignatures answers with
// it rather than "no". A full rewrite, Merge and Split write nothing; an
// incremental write keeps the signature and succeeds, and so does a
// remediation and its write.
func TestSignatureBelowTheBoundIsNeverDroppedUnseen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	cases := map[string]struct {
		data []byte
		seen bool
	}{
		"in /Fields and on the page": {deepSignedPDF("[4 0 R]", "[74 0 R]"), true},
		"in /Fields alone":           {deepSignedPDF("[4 0 R]", "[]"), false},
		"on the page alone":          {deepSignedPDF("[]", "[74 0 R]"), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			open := func() *Reader {
				r, err := Open(ctx, bytes.NewReader(tc.data), int64(len(tc.data)))
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				t.Cleanup(func() { r.Close() })
				return r
			}
			r := open()
			has, err := r.HasSignatures(ctx)
			switch {
			case tc.seen && (err != nil || !has):
				t.Errorf("HasSignatures = %v, %v; want true", has, err)
			case !tc.seen && (!errors.Is(err, ErrFormTooLarge) || has):
				t.Errorf("HasSignatures = %v, %v; want ErrFormTooLarge", has, err)
			}
			if !mutations.HasSignedSignatures(ctx, r.doc) {
				t.Error("HasSignedSignatures = false")
			}
			without := ErrFormTooLarge
			if tc.seen {
				without = ErrSignaturesDropped
			}
			for _, removal := range []bool{false, true} {
				var opts []WriteOption
				want := without
				if removal {
					opts, want = []WriteOption{WithSignatureRemoval()}, ErrFormTooLarge
				}
				w := NewWriter(open())
				err := w.WriteTo(ctx, refusedWriter{t}, append(opts, WithFullRewrite())...)
				w.Close()
				if !errors.Is(err, want) || !IsInvalidInput(err) {
					t.Errorf("full rewrite (removal %v) = %v, want %v", removal, err, want)
				}
				if err := Merge(ctx, []*Reader{open()}, refusedWriter{t}, opts...); !errors.Is(err, want) {
					t.Errorf("Merge (removal %v) = %v, want %v", removal, err, want)
				}
				if err := Split(ctx, open(), []int{1}, refusedWriter{t}, opts...); !errors.Is(err, want) {
					t.Errorf("Split (removal %v) = %v, want %v", removal, err, want)
				}
			}
			w := NewWriter(open())
			defer w.Close()
			if err := w.RotatePages(90, 1); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := w.WriteTo(ctx, &out); err != nil || !bytes.HasPrefix(out.Bytes(), tc.data) {
				t.Errorf("incremental write = %v; want the source kept, its signature with it", err)
			}
			// A remediation keeps such a form's bytes, as a signed one's.
			rw := NewWriter(open())
			defer rw.Close()
			if _, err := rw.RemediatePDFA(ctx, models.PDFA2b); err != nil {
				t.Fatalf("RemediatePDFA: %v", err)
			}
			if err := rw.WriteTo(ctx, io.Discard); err != nil {
				t.Errorf("WriteTo after RemediatePDFA: %v", err)
			}
		})
	}
}
