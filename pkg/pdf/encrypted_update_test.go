package pdf

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"testing/cryptotest"
	"time"

	"github.com/gotenberg/litho/internal/pkitest"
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

// checkSignatures verifies every signature of r and checks there are want of
// them, each covering its revision, and each with the signing time its
// dictionary was given, which reads back only if the update encrypted it.
func checkSignatures(t *testing.T, r *Reader, want int) {
	t.Helper()
	results, err := r.VerifySignatures(context.Background(), nil)
	if err != nil {
		t.Fatalf("VerifySignatures: %v", err)
	}
	if len(results) != want {
		t.Fatalf("%d signatures, want %d", len(results), want)
	}
	for _, v := range results {
		if !v.HashValid {
			t.Errorf("signature %s does not verify: %s", v.FieldName, v.ErrorMessage)
		}
		if v.SigningTime != "D:20261221120000Z" {
			t.Errorf("signature %s reads its /M as %q", v.FieldName, v.SigningTime)
		}
	}
}

// signingTime is the /M every signature of these tests carries.
var signingTime = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// TestWriterSignsAnEncryptedFileInPlace pins that a signature on an encrypted
// file, a second one and an edit of a signed one are incremental updates
// encrypted under the file's own key: the strings of the signature dictionary
// are encrypted, its /Contents is not (ISO 32000-2, 7.6.2), and every earlier
// signature still verifies.
func TestWriterSignsAnEncryptedFileInPlace(t *testing.T) {
	t.Parallel()

	for _, shape := range encryptedUpdateShapes() {
		t.Run(shape.name, func(t *testing.T) {
			t.Parallel()
			src := encryptedFormPDF(t, shape)
			srcReader := openBytesWithPassword(t, src, shape.password)
			signer := newCMSTestSigner(t)

			signed := updateOf(t, src, shape.password, func(w *Writer) {
				w.Sign(signer, WithSigningTime(signingTime), WithSignatureReason("approved"))
			})
			checkSignatures(t, openEncrypted(t, signed, shape.password, srcReader), 1)
			if bytes.Contains(signed[len(src):], []byte("approved")) {
				t.Error("the update holds the signature's /Reason in the clear")
			}

			twice := updateOf(t, signed, shape.password, func(w *Writer) {
				w.Sign(signer, WithSigningTime(signingTime), WithSignatureField("Second"))
			})
			checkSignatures(t, openEncrypted(t, twice, shape.password, srcReader), 2)

			edited := updateOf(t, signed, shape.password, editTitleAndCountry)
			checkSignatures(t, checkEdited(t, edited, shape.password, srcReader), 1)
		})
	}
}

// TestWriterSignsAnEncryptedFileAfterARewrite pins that a signature asked for
// beside an edit that rewrites an encrypted file goes on that rewrite, under
// the file's encryption: the rewrite is written, read back with the source's
// key, and signed in an update on top.
func TestWriterSignsAnEncryptedFileAfterARewrite(t *testing.T) {
	t.Parallel()

	shape := encryptedUpdateShape{name: "AES-256 user password", alg: models.EncryptAES256, user: "user", password: "user"}
	src := encryptedFormPDF(t, shape)
	srcReader := openBytesWithPassword(t, src, shape.password)
	for _, tc := range []struct {
		name  string
		queue func(w *Writer)
		opts  []WriteOption
	}{
		{name: "WithFullRewrite", opts: []WriteOption{WithFullRewrite()}},
		{name: "a form flattened", queue: func(w *Writer) { w.FlattenForm() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := NewWriter(openBytesWithPassword(t, src, shape.password))
			defer w.Close()
			if tc.queue != nil {
				tc.queue(w)
			}
			w.Sign(newCMSTestSigner(t), WithSigningTime(signingTime))
			var out bytes.Buffer
			if err := w.WriteTo(context.Background(), &out, tc.opts...); err != nil {
				t.Fatalf("WriteTo: %v", err)
			}
			checkSignatures(t, openEncrypted(t, out.Bytes(), shape.password, srcReader), 1)
		})
	}
}

// TestWriterSignsAnEncryptedFileTheSameWay pins that a signed update of an
// encrypted file is the same bytes on every run under the same randomness.
func TestWriterSignsAnEncryptedFileTheSameWay(t *testing.T) {
	for _, alg := range []models.EncryptAlgorithm{models.EncryptRC4_128, models.EncryptAES128, models.EncryptAES256} {
		shape := encryptedUpdateShape{alg: alg, user: "user", password: "user"}
		var first []byte
		for run := range 3 {
			t.Run(fmt.Sprintf("algorithm %d run %d", alg, run), func(t *testing.T) {
				cryptotest.SetGlobalRandom(t, 1)
				src := encryptedFormPDF(t, shape)
				signer := newCMSTestSigner(t)
				out := updateOf(t, src, shape.password, func(w *Writer) {
					w.Sign(signer, WithSigningTime(signingTime))
					w.SetFormField("country", "DE")
				})
				if run == 0 {
					first = out
				} else if !bytes.Equal(out, first) {
					t.Error("the output differs from the first run's")
				}
			})
		}
	}
}

// TestWriterTimestampsAnEncryptedFile pins that a PAdES B-LTA signature of an
// encrypted file, its validation data and the document timestamp over both,
// goes in three updates under the file's encryption, and that each verifies.
func TestWriterTimestampsAnEncryptedFile(t *testing.T) {
	t.Parallel()

	pki := pkitest.New(t)
	signer, err := NewSigner(pki.Leaf, pki.LeafKey, pki.Intermediate)
	if err != nil {
		t.Fatal(err)
	}
	shape := encryptedUpdateShape{alg: models.EncryptAES256, user: "user", password: "user"}
	src := encryptedFormPDF(t, shape)
	out := updateOf(t, src, shape.password, func(w *Writer) {
		w.Sign(signer, WithPAdES(), WithTimestampAuthority(pki.TSAURL()), WithLTV())
		w.Timestamp(pki.TSAURL())
	})
	r := openEncrypted(t, out, shape.password, openBytesWithPassword(t, src, shape.password))
	results, err := r.VerifySignatures(context.Background(), pki.Roots())
	if err != nil {
		t.Fatalf("VerifySignatures: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("%d signatures, want 2", len(results))
	}
	for _, v := range results {
		if !v.HashValid || !v.CertChainValid || !v.HasDSS {
			t.Errorf("%s: hash %v, chain %v, DSS %v: %s", v.FieldName, v.HashValid, v.CertChainValid, v.HasDSS, v.ErrorMessage)
		}
	}
	if !results[0].LTVEnabled {
		t.Errorf("the signature under the document timestamp is not LTV-enabled: %s", results[0].RevocationInfo)
	}
}
