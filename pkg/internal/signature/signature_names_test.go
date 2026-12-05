package signature

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// sharedSignatureFormPDF builds a form whose parent, named name, lists n
// signature fields k0 to kn-1 signed by one dictionary, whose byte range names
// the bytes 0 to 99 and 200 to 249.
func sharedSignatureFormPDF(name string, n int) []byte {
	var kids strings.Builder
	for i := range n {
		fmt.Fprintf(&kids, "<< /T (k%d) /FT /Sig /V 5 0 R >>", i)
	}
	return buildSigPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /T (" + name + ") /Kids [" + kids.String() + "] >>",
		"<< /Type /Sig /ByteRange [0 100 200 50] /Contents <30820101> /M (D:20240101000000Z) >>",
	}, "")
}

func openSignatureDoc(t *testing.T, data []byte, streamBound int64) *document.Document {
	t.Helper()
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil,
		document.WithLimits(models.Limits{MaxStreamBytes: streamBound}))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// TestExtractSignaturesNamesStopAtTheFormTextBound pins that the field names
// ExtractSignatures lists count against the bound the listing of the form
// keeps, a sixteenth of MaxStreamBytes: past it the list stops after the
// signatures before it, each as the full list holds it, a first name longer
// than the bound is cut to it, and HasSignatures still answers yes.
func TestExtractSignaturesNamesStopAtTheFormTextBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	data := sharedSignatureFormPDF(strings.Repeat("n", 4096), 100)
	all, err := ExtractSignatures(ctx, openSignatureDoc(t, data, 0))
	if err != nil || len(all) != 100 {
		t.Fatalf("default budget: %d signatures, %v; want 100", len(all), err)
	}
	want := sha256.Sum256(append(slices.Clone(data[0:100]), data[200:250]...))
	if all[0].DocumentHash != hex.EncodeToString(want[:]) || all[99].DocumentHash != all[0].DocumentHash {
		t.Fatalf("hashes %q and %q, want %x for the shared signature", all[0].DocumentHash, all[99].DocumentHash, want)
	}
	doc := openSignatureDoc(t, data, 1<<20)
	got, err := ExtractSignatures(ctx, doc)
	if err != nil || len(got) == 0 || len(got) >= len(all) {
		t.Fatalf("a budget of 1 MiB: %d signatures, %v; want some and fewer than %d", len(got), err, len(all))
	}
	for i, sig := range got {
		if sig != all[i] {
			t.Fatalf("signature %d = %+v, want %+v", i, sig, all[i])
		}
	}
	if has, err := HasSignatures(ctx, doc); err != nil || !has {
		t.Errorf("HasSignatures = %v, %v; want true", has, err)
	}

	long := openSignatureDoc(t, sharedSignatureFormPDF(strings.Repeat("n", 100_000), 3), 1<<20)
	got, err = ExtractSignatures(ctx, long)
	if err != nil || len(got) != 1 || got[0].FieldName != strings.Repeat("n", 1<<20/16) {
		t.Errorf("a first name past the bound: %d signatures, %v; want the first, its name cut to the bound", len(got), err)
	}
}
