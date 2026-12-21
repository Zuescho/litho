package pdf

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// encryptedUpdateShape is one encryption a source of the tests below is
// written under: its algorithm, and the password it opens with, "" for a file
// only an owner password protects.
type encryptedUpdateShape struct {
	name     string
	alg      models.EncryptAlgorithm
	user     string
	password string
}

// encryptedUpdateShapes are RC4-128, AES-128 and AES-256, each owner-only and
// with a user password.
func encryptedUpdateShapes() []encryptedUpdateShape {
	var shapes []encryptedUpdateShape
	for _, alg := range []struct {
		name string
		alg  models.EncryptAlgorithm
	}{{"RC4-128", models.EncryptRC4_128}, {"AES-128", models.EncryptAES128}, {"AES-256", models.EncryptAES256}} {
		shapes = append(shapes,
			encryptedUpdateShape{name: alg.name + " owner-only", alg: alg.alg},
			encryptedUpdateShape{name: alg.name + " user password", alg: alg.alg, user: "user", password: "user"})
	}
	return shapes
}

// encryptedFormPDF returns valueFormPDF encrypted under shape, with an owner
// password of its own.
func encryptedFormPDF(t *testing.T, shape encryptedUpdateShape) []byte {
	t.Helper()
	w := NewWriter(openBytes(t, valueFormPDF()))
	defer w.Close()
	w.Encrypt(models.EncryptConfig{UserPassword: shape.user, OwnerPassword: "owner", Algorithm: shape.alg, Permissions: -1})
	var out bytes.Buffer
	if err := w.WriteTo(context.Background(), &out); err != nil {
		t.Fatalf("encrypting the source: %v", err)
	}
	return out.Bytes()
}

// openEncrypted opens data with password and checks it is encrypted under the
// parameters of src, the source it was written from.
func openEncrypted(t *testing.T, data []byte, password string, src *Reader) *Reader {
	t.Helper()
	r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)), WithPassword(password))
	if err != nil {
		t.Fatalf("opening the output with the source's password: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	if !r.IsEncrypted() || !r.doc.Crypto.SameParameters(src.doc.Crypto) {
		t.Fatal("the output does not carry the source's encryption")
	}
	return r
}

// updateOf writes the Writer queue builds over data, opened with password,
// and returns the output, which must append to data.
func updateOf(t *testing.T, data []byte, password string, queue func(w *Writer)) []byte {
	t.Helper()
	r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)), WithPassword(password))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	w := NewWriter(r)
	defer w.Close()
	queue(w)
	var out bytes.Buffer
	if err := w.WriteTo(context.Background(), &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if !bytes.HasPrefix(out.Bytes(), data) {
		t.Fatal("the output does not keep its source's bytes as its prefix: not an incremental update")
	}
	return out.Bytes()
}

// openBytesWithPassword opens b with password, closed with the test.
func openBytesWithPassword(t *testing.T, b []byte, password string) *Reader {
	t.Helper()
	r, err := Open(context.Background(), bytes.NewReader(b), int64(len(b)), WithPassword(password))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// checkEdited checks data, an edit of valueFormPDF, opens with password
// under the encryption of src, with the title and the country the edit set.
func checkEdited(t *testing.T, data []byte, password string, src *Reader) *Reader {
	t.Helper()
	r := openEncrypted(t, data, password, src)
	meta, err := r.Metadata(context.Background())
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if meta["Title"] != "edited title" {
		t.Errorf("title %q, want the edited one", meta["Title"])
	}
	fields, err := r.FormFields(context.Background())
	if err != nil {
		t.Fatalf("FormFields: %v", err)
	}
	for _, f := range fields {
		if f.Name == "country" && f.Value != "DE" {
			t.Errorf("country %q, want DE", f.Value)
		}
	}
	return r
}

// editTitleAndCountry queues the edit checkEdited reads back.
func editTitleAndCountry(w *Writer) {
	w.SetMetadata(models.Metadata{Title: "edited title"})
	w.SetFormField("country", "DE")
}

// TestWriterEditsAnEncryptedFileInPlace pins that an edit of an encrypted file
// is an incremental update encrypted under the file's own key (ISO 32000-1,
// 7.5.6 and 7.6.1): the source's bytes stay its prefix, the output opens with
// the same password under the same encryption, and the strings it appends
// read back.
func TestWriterEditsAnEncryptedFileInPlace(t *testing.T) {
	t.Parallel()

	for _, shape := range encryptedUpdateShapes() {
		t.Run(shape.name, func(t *testing.T) {
			t.Parallel()
			src := encryptedFormPDF(t, shape)
			edited := updateOf(t, src, shape.password, editTitleAndCountry)
			checkEdited(t, edited, shape.password, openBytesWithPassword(t, src, shape.password))
			if bytes.Contains(edited[len(src):], []byte("edited title")) {
				t.Error("the update holds the new title in the clear")
			}
		})
	}
}
