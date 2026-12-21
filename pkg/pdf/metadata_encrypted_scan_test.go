package pdf

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestMetadata_EncryptedOutlineTitleIsNoDocumentTitle pins that an encrypted
// document stating no /Title reads none: the raw bytes beside its Info
// dictionary hold other objects' strings as ciphertext, an outline item's
// /Title among them.
func TestMetadata_EncryptedOutlineTitleIsNoDocumentTitle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src := onePagePDF("", "")
	r, err := Open(ctx, bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	w := NewWriter(r)
	w.SetMetadata(models.Metadata{Producer: "tool"})
	w.SetBookmarks([]models.Bookmark{{Title: "Chapter one", PageNumber: 1}})
	var out bytes.Buffer
	err = w.WriteTo(ctx, &out, WithEncryption(models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES256, Permissions: -1}))
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}

	enc, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	defer enc.Close()
	meta, err := enc.Metadata(ctx)
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if title, ok := meta["Title"]; ok {
		t.Errorf("Metadata reads Title %q from a document that states none", title)
	}
	if meta["Producer"] != "tool" {
		t.Errorf("Producer = %q, want %q", meta["Producer"], "tool")
	}
}
