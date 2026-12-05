package mutations

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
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

// TestSignedSignaturesNamesStopAtTheFormTextBound pins that the names
// SignedSignatures lists count against the bound the listing of the form keeps,
// a sixteenth of MaxStreamBytes: past it the list stops, after the signatures
// before it and in their order, and HasSignedSignatures still finds them.
func TestSignedSignaturesNamesStopAtTheFormTextBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	data := signedKidsPDF(strings.Repeat("n", 4096), 100)
	all := SignedSignatures(ctx, openWithStreamBound(t, data, 0))
	if len(all) != 100 {
		t.Fatalf("default budget: %d signatures, want 100", len(all))
	}
	doc := openWithStreamBound(t, data, 1<<20)
	got := SignedSignatures(ctx, doc)
	if len(got) == 0 || len(got) >= len(all) {
		t.Fatalf("a budget of 1 MiB: %d signatures, want some and fewer than %d", len(got), len(all))
	}
	text := 0
	for i, sig := range got {
		if sig != all[i] {
			t.Fatalf("signature %d = %+v, want %+v", i, sig, all[i])
		}
		text += len(sig.Field)
	}
	if text > 1<<20/16 {
		t.Errorf("the list holds %d bytes of names, past a sixteenth of the budget", text)
	}
	if !HasSignedSignatures(ctx, doc) {
		t.Error("HasSignedSignatures = false for a document whose list stopped at the bound")
	}
}

// TestSignedSignaturesCutsAFirstNameLongerThanTheBound pins that a document
// whose first signature's name alone passes the bound still lists that
// signature, its name cut to the bound: listing none would let a full rewrite
// drop it unasked.
func TestSignedSignaturesCutsAFirstNameLongerThanTheBound(t *testing.T) {
	t.Parallel()

	got := SignedSignatures(context.Background(), openWithStreamBound(t, signedKidsPDF(strings.Repeat("n", 100_000), 3), 1<<20))
	if len(got) != 1 {
		t.Fatalf("%d signatures, want the first alone", len(got))
	}
	if want := strings.Repeat("n", 1<<20/16); got[0].Field != want {
		t.Errorf("name of %d bytes, want the first %d bytes of the name", len(got[0].Field), len(want))
	}
}
