package pdf

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/mutations"
)

// TestSignatureInventoriesAgree pins that ExtractSignatures and the
// inventory a rewrite drops (mutations.SignedSignatures) read a document's
// signed fields alike: the nearest /FT and /V (both inheritable, ISO
// 32000-1, 12.7.3.1), a terminal field, and a page widget's name from the /T
// entries of its /Parent chain. A page-only widget past the depth bound fails
// both with ErrFormTooLarge.
func TestSignatureInventoriesAgree(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	const sig = "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 10 20 10] /Contents <00> >>"
	cases := map[string]struct {
		fields, annots string
		objs           []string
		want           []string
	}{
		"a page widget under a named parent that types it": {"[]", "[5 0 R]", []string{
			"<< /T (p) /FT /Sig >>",
			"<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /P 3 0 R /Parent 4 0 R /T (s) /V 6 0 R >>",
			sig,
		}, []string{"p.s"}},
		"a kid that inherits /FT from its parent": {"[4 0 R]", "[5 0 R]", []string{
			"<< /T (p) /FT /Sig /Kids [5 0 R] >>",
			"<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /P 3 0 R /Parent 4 0 R /T (k) /V 6 0 R >>",
			sig,
		}, []string{"p.k"}},
		"a field whose widgets inherit /V": {"[4 0 R]", "[5 0 R]", []string{
			"<< /T (p) /FT /Sig /V 6 0 R /Kids [5 0 R] >>",
			"<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /P 3 0 R /Parent 4 0 R >>",
			sig,
		}, []string{"p"}},
		"one signature two fields name, one only on a page": {"[4 0 R]", "[4 0 R 5 0 R]", []string{
			"<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /P 3 0 R /T (a) /FT /Sig /V 6 0 R >>",
			"<< /Type /Annot /Subtype /Widget /Rect [10 40 90 60] /P 3 0 R /T (b) /FT /Sig /V 6 0 R >>",
			sig,
		}, []string{"a", "b"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := formWalkPDF(tc.fields, tc.annots, tc.objs...)
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			sigs, err := r.ExtractSignatures(ctx)
			if err != nil {
				t.Fatalf("ExtractSignatures: %v", err)
			}
			var got []string
			for _, s := range sigs {
				got = append(got, s.FieldName)
			}
			listed, _, err := mutations.SignedSignatures(ctx, r.doc)
			if err != nil {
				t.Fatalf("SignedSignatures: %v", err)
			}
			var dropped []string
			for _, s := range listed {
				dropped = append(dropped, s.Field)
			}
			if !slices.Equal(got, tc.want) || !slices.Equal(dropped, tc.want) {
				t.Errorf("ExtractSignatures %q, SignedSignatures %q; want both %q", got, dropped, tc.want)
			}
		})
	}

	t.Run("a page widget past the depth bound", func(t *testing.T) {
		t.Parallel()
		data := deepSignedPDF("[]", "[74 0 R]")
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer r.Close()
		if sigs, err := r.ExtractSignatures(ctx); !errors.Is(err, ErrFormTooLarge) || sigs != nil {
			t.Errorf("ExtractSignatures = %d signatures, %v; want ErrFormTooLarge, not a name missing its parents", len(sigs), err)
		}
		if _, _, err := mutations.SignedSignatures(ctx, r.doc); !errors.Is(err, ErrFormTooLarge) {
			t.Errorf("SignedSignatures = %v, want ErrFormTooLarge", err)
		}
	})
}
