package mutations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/models"
)

// signedKidsPDF builds a form whose parent, named name, lists n signed
// signature fields k0 to kn-1, all signed by one dictionary.
func signedKidsPDF(name string, n int) []byte {
	var kids strings.Builder
	for i := range n {
		fmt.Fprintf(&kids, "<< /T (k%d) /FT /Sig /V 6 0 R >>", i)
	}
	return fieldObjsPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [5 0 R] /SigFlags 3 >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		"<< >>",
		"<< /T (" + name + ") /Kids [" + kids.String() + "] >>",
		"<< /Type /Sig /ByteRange [0 1 2 3] /Contents <00> >>",
	})
}

// openWithStreamBound opens data under a MaxStreamBytes of bound, a sixteenth
// of which bounds the text of the form's names.
func openWithStreamBound(t *testing.T, data []byte, bound int64) *document.Document {
	t.Helper()
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil,
		document.WithLimits(models.Limits{MaxStreamBytes: bound}))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// TestSignedSignaturesFailPastTheFormTextBound pins that the names
// SignedSignatures lists count against the bound the listing of the form keeps,
// a sixteenth of MaxStreamBytes: past it, a first name alone past it
// included, the list fails with fieldname.ErrFormTooLarge and holds nothing,
// and HasSignedSignatures still finds the signatures.
func TestSignedSignaturesFailPastTheFormTextBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	data := signedKidsPDF(strings.Repeat("n", 4096), 100)
	all, _, err := SignedSignatures(ctx, openWithStreamBound(t, data, 0))
	if err != nil || len(all) != 100 {
		t.Fatalf("default budget: %d signatures, %v; want 100", len(all), err)
	}
	for name, data := range map[string][]byte{
		"names past the bound":        data,
		"a first name past the bound": signedKidsPDF(strings.Repeat("n", 100_000), 3),
	} {
		doc := openWithStreamBound(t, data, 1<<20)
		got, _, err := SignedSignatures(ctx, doc)
		if !errors.Is(err, fieldname.ErrFormTooLarge) || got != nil {
			t.Errorf("%s: SignedSignatures = %d signatures, %v; want none and ErrFormTooLarge", name, len(got), err)
		}
		if !HasSignedSignatures(ctx, doc) {
			t.Errorf("%s: HasSignedSignatures = false", name)
		}
	}
}

// TestSignedSignaturesFailBelowTheFieldDepth pins that SignedSignatures reads
// the depth the listing of the form reads, fieldname.MaxTreeDepth: a signed
// field at that depth is listed, and a form deeper than it fails the list
// with fieldname.ErrFormTooLarge whether or not the walk found a signature
// above, since one may lie below; HasSignedSignatures answers yes for both,
// and the second result says which found one.
func TestSignedSignaturesFailBelowTheFieldDepth(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	chain := func(levels int, signedAtTop bool) []byte {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [5 0 R 7 0 R] /SigFlags 3 >> >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
			"<< /Type /Sig /ByteRange [0 1 2 3] /Contents <00> >>",
		}
		top := "<< /T (top) /FT /Tx >>"
		if signedAtTop {
			top = "<< /T (top) /FT /Sig /V 4 0 R >>"
		}
		objs = append(objs, top, "<< >>")
		for i := range levels - 1 {
			objs = append(objs, fmt.Sprintf("<< /T (f%d) /Kids [%d 0 R] >>", i, 8+i))
		}
		objs = append(objs, "<< /T (s) /FT /Sig /V 4 0 R >>")
		return fieldObjsPDF(objs)
	}
	within, _, err := SignedSignatures(ctx, openWithStreamBound(t, chain(fieldname.MaxTreeDepth+1, true), 0))
	if err != nil || len(within) != 2 {
		t.Fatalf("a tree of %d levels: %d signatures, %v; want 2", fieldname.MaxTreeDepth+1, len(within), err)
	}
	deep, _, err := SignedSignatures(ctx, openWithStreamBound(t, chain(fieldname.MaxTreeDepth+2, true), 0))
	if !errors.Is(err, fieldname.ErrFormTooLarge) || deep != nil {
		t.Errorf("a tree of %d levels with a signature above: %d signatures, %v; want none and ErrFormTooLarge", fieldname.MaxTreeDepth+2, len(deep), err)
	}
	doc := openWithStreamBound(t, chain(fieldname.MaxTreeDepth+2, false), 0)
	quiet, seen, err := SignedSignatures(ctx, doc)
	if !errors.Is(err, fieldname.ErrFormTooLarge) || quiet != nil || seen {
		t.Errorf("a tree of %d levels with no signature above: %d signatures, seen %v, %v; want none, unseen, ErrFormTooLarge", fieldname.MaxTreeDepth+2, len(quiet), seen, err)
	}
	if !HasSignedSignatures(ctx, doc) {
		t.Error("HasSignedSignatures = false for a form the walk could not read whole")
	}
}
