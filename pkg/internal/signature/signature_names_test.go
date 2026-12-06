package signature

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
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

// TestExtractSignaturesFailPastTheFormTextBound pins that the field names
// ExtractSignatures lists count against the bound the listing of the form
// keeps, a sixteenth of MaxStreamBytes: past it the call fails with
// fieldname.ErrFormTooLarge and lists no signature, a first name longer than
// the bound included. HasSignatures still answers yes, and
// ExtractSignatureValues still lists every signature, without names.
func TestExtractSignaturesFailPastTheFormTextBound(t *testing.T) {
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
	for name, data := range map[string][]byte{
		"names past the bound":        data,
		"a first name past the bound": sharedSignatureFormPDF(strings.Repeat("n", 100_000), 3),
	} {
		doc := openSignatureDoc(t, data, 1<<20)
		got, err := ExtractSignatures(ctx, doc)
		if !errors.Is(err, fieldname.ErrFormTooLarge) || got != nil {
			t.Errorf("%s: ExtractSignatures = %d signatures, %v; want none and ErrFormTooLarge", name, len(got), err)
		}
		if has, err := HasSignatures(ctx, doc); err != nil || !has {
			t.Errorf("%s: HasSignatures = %v, %v; want true", name, has, err)
		}
		values, err := ExtractSignatureValues(ctx, doc)
		if err != nil || len(values) == 0 || values[0].FieldName != "" || values[0].DocumentHash != "" || values[0].ByteRange != all[0].ByteRange {
			t.Errorf("%s: ExtractSignatureValues = %d signatures, %v; want each without its name and digest", name, len(values), err)
		}
	}
}

// TestExtractSignaturesFailBelowTheFieldDepth pins that a signature field
// below maxFieldTreeDepth fails ExtractSignatures with
// fieldname.ErrFormTooLarge, and that one just within it is listed.
// HasSignatures, which finds none above the bound, does not answer no: it
// returns the same error. ExtractSignatureValues reads as far as the bound.
func TestExtractSignaturesFailBelowTheFieldDepth(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	chain := func(levels int) []byte {
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		}
		for i := range levels - 1 {
			objs = append(objs, fmt.Sprintf("<< /T (f%d) /Kids [%d 0 R] >>", i, 5+i))
		}
		objs = append(objs, fmt.Sprintf("<< /T (s) /FT /Sig /V %d 0 R >>", 4+levels),
			"<< /Type /Sig /ByteRange [0 100 200 50] /Contents <30820101> >>")
		return buildSigPDF(objs, "")
	}
	within := openSignatureDoc(t, chain(maxFieldTreeDepth+1), 0)
	if got, err := ExtractSignatures(ctx, within); err != nil || len(got) != 1 {
		t.Fatalf("a tree of %d levels: %d signatures, %v; want 1", maxFieldTreeDepth+1, len(got), err)
	}
	deep := openSignatureDoc(t, chain(maxFieldTreeDepth+2), 0)
	if got, err := ExtractSignatures(ctx, deep); !errors.Is(err, fieldname.ErrFormTooLarge) || got != nil {
		t.Errorf("a tree of %d levels: ExtractSignatures = %d signatures, %v; want none and ErrFormTooLarge", maxFieldTreeDepth+2, len(got), err)
	}
	if has, err := HasSignatures(ctx, deep); has || !errors.Is(err, fieldname.ErrFormTooLarge) {
		t.Errorf("HasSignatures = %v, %v; want ErrFormTooLarge, not no, for a signature it cannot reach", has, err)
	}
	if _, err := ExtractSignatureValues(ctx, deep); err != nil {
		t.Errorf("ExtractSignatureValues: %v", err)
	}
}
