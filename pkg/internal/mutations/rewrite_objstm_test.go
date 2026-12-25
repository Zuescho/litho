package mutations

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestFullRewrite_PacksOnlyWhatTheRequiredVersionHolds checks that a rewrite
// of a packed source writes a cross-reference table when a remediation
// requires a version without object streams, PDF/A-1's 1.4, even under a later
// version the caller asks for, and keeps the packing under any other one.
func TestFullRewrite_PacksOnlyWhatTheRequiredVersionHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	objects := make([]string, 0, 11)
	objects = append(objects, "<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Count 1 /Kids [3 0 R] >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R 5 0 R 6 0 R 7 0 R 8 0 R 9 0 R 10 0 R 11 0 R] >>")
	for range 8 {
		objects = append(objects, "<< /Type /Annot /Subtype /Text /Rect [10 10 30 30] /Contents (An annotation with a text of some length) >>")
	}
	var packed bytes.Buffer
	if err := FullRewrite(ctx, &packed, FullRewriteConfig{Doc: attachDoc(t, objects...), Version: "1.7", Compact: CompactOptions{PackObjectStreams: true}}); err != nil {
		t.Fatal(err)
	}
	doc, err := document.NewDocument(ctx, bytes.NewReader(packed.Bytes()), int64(packed.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	for required, want := range map[string]bool{"": true, "1.7": true, "1.4": false} {
		var out bytes.Buffer
		if err := FullRewrite(ctx, &out, FullRewriteConfig{Doc: doc, Version: "1.7", RequiredVersion: required}); err != nil {
			t.Fatal(err)
		}
		if got := bytes.Contains(out.Bytes(), []byte("/ObjStm")); got != want {
			t.Errorf("required version %q: object streams %v, want %v", required, got, want)
		}
	}
}
