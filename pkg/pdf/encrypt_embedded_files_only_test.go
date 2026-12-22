package pdf

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/crypto"
	"github.com/gotenberg/litho/pkg/models"
)

// Contents of [embeddedFilesOnlyPDF].
const (
	efOnlyText       = "read without a password"
	efOnlyAttachment = "the attachment is enciphered"
)

// embeddedFilesOnlyPDF builds a one-page document that encrypts its embedded
// file alone under alg and [encryptedPassword]: /StmF and /StrF Identity, and
// a crypt filter with the authorization event authEvent (ISO 32000-1, 7.6.5,
// EXAMPLE 1). The embedded file is reached through /EFF, or through a Crypt
// filter of its own when ownFilter is set.
func embeddedFilesOnlyPDF(t *testing.T, alg models.EncryptAlgorithm, authEvent string, ownFilter bool) []byte {
	t.Helper()
	const id = "0123456789abcdef"
	enc, dict, err := crypto.NewEncryptor(models.EncryptConfig{UserPassword: encryptedPassword, Algorithm: alg, Permissions: -1}, []byte(id))
	if err != nil {
		t.Fatal(err)
	}
	const fileObj = 7
	cipherFn := enc.StreamEncryptFunc(fileObj, 0, ast.PdfDict{"Type": ast.PdfName("EmbeddedFile")})
	data, err := cipherFn([]byte(efOnlyAttachment))
	if err != nil {
		t.Fatal(err)
	}
	filter := ""
	if ownFilter {
		filter = "/Filter [/Crypt] /DecodeParms [<< /Name /StdCF >>] "
	}
	hexOf := func(key ast.PdfName) string {
		s, _ := dict[key].(ast.PdfString)
		return hex.EncodeToString([]byte(s))
	}
	cfm := dict["CF"].(ast.PdfDict)["StdCF"].(ast.PdfDict)["CFM"].(ast.PdfName)
	encrypt := fmt.Sprintf("<< /Filter /Standard /V %d /R %d /Length %d /P %d /O <%s> /U <%s>",
		dict["V"], dict["R"], dict["Length"], dict["P"], hexOf("O"), hexOf("U"))
	if alg == models.EncryptAES256 {
		encrypt += fmt.Sprintf(" /OE <%s> /UE <%s> /Perms <%s>", hexOf("OE"), hexOf("UE"), hexOf("Perms"))
	}
	encrypt += fmt.Sprintf(" /CF << /StdCF << /CFM /%s /AuthEvent /%s >> >> /StmF /Identity /StrF /Identity /EFF /StdCF >>", string(cfm), authEvent)
	content := fmt.Sprintf("BT /F1 12 Tf 72 700 Td (%s) Tj ET", efOnlyText)
	out := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /Names << /EmbeddedFiles << /Names [(note.txt) 6 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Filespec /F (note.txt) /EF << /F 7 0 R >> >>",
		fmt.Sprintf("<< /Type /EmbeddedFile %s/Length %d >>\nstream\n%s\nendstream", filter, len(data), data),
		encrypt,
	})
	return bytes.Replace(out, []byte("/Root 1 0 R"), fmt.Appendf(nil, "/Root 1 0 R /Encrypt 8 0 R /ID [(%s) (%s)]", id, id), 1)
}

// attachmentText returns what the embedded file of r named name reads as.
func attachmentText(t *testing.T, r *Reader, name string) (string, error) {
	t.Helper()
	ctx := context.Background()
	files, err := r.EmbeddedFiles(ctx)
	if err != nil {
		t.Fatalf("EmbeddedFiles: %v", err)
	}
	for _, f := range files {
		if f.Name != name {
			continue
		}
		rc, err := f.Open(ctx)
		if err != nil {
			return "", err
		}
		defer rc.Close()
		data, err := io.ReadAll(rc)
		return string(data), err
	}
	t.Fatalf("no embedded file named %q among %d", name, len(files))
	return "", nil
}

// openEFOnly opens data and closes the Reader with the test.
func openEFOnly(t *testing.T, data []byte, opts ...OpenOption) *Reader {
	t.Helper()
	r, err := Open(context.Background(), bytes.NewReader(data), int64(len(data)), opts...)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// TestOpen_EmbeddedFilesAloneEncrypted pins that a document whose crypt
// filter asks for the password when an embedded file is read, and leaves its
// strings and streams in the clear, opens without one (ISO 32000-2, 7.6.6,
// Table 25, /AuthEvent). The file it encrypts reads with the password and
// returns [ErrInvalidPassword] without it, never its ciphertext.
func TestOpen_EmbeddedFilesAloneEncrypted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, alg := range map[string]models.EncryptAlgorithm{"AES-128": models.EncryptAES128, "AES-256": models.EncryptAES256} {
		for _, own := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/own filter %v", name, own), func(t *testing.T) {
				t.Parallel()
				src := embeddedFilesOnlyPDF(t, alg, "EFOpen", own)
				for _, opts := range [][]OpenOption{nil, {WithPassword("wrong")}} {
					r := openEFOnly(t, src, opts...)
					if text, err := r.ExtractAllText(ctx); err != nil || !strings.Contains(text, efOnlyText) {
						t.Errorf("text without the password = %q, %v; want %q", text, err, efOnlyText)
					}
					if got, err := attachmentText(t, r, "note.txt"); !errors.Is(err, ErrInvalidPassword) {
						t.Errorf("attachment without the password = %q, %v; want ErrInvalidPassword", got, err)
					}
				}
				r := openEFOnly(t, src, WithPassword(encryptedPassword))
				if got, err := attachmentText(t, r, "note.txt"); err != nil || got != efOnlyAttachment {
					t.Errorf("attachment with the password = %q, %v; want %q", got, err, efOnlyAttachment)
				}
			})
		}
	}

	// DocOpen, the default, asks for the password when the document opens.
	src := embeddedFilesOnlyPDF(t, models.EncryptAES256, "DocOpen", false)
	if _, err := Open(ctx, bytes.NewReader(src), int64(len(src))); !errors.Is(err, ErrInvalidPassword) {
		t.Errorf("opening under /AuthEvent /DocOpen without the password: %v, want ErrInvalidPassword", err)
	}
}

// TestWrite_EmbeddedFilesAloneEncrypted pins that no operation writes an
// embedded file of such a document as ciphertext no reader decrypts, or
// leaves it out: opened without the password every write that changes the
// document is refused, and a write with nothing to change copies it. Opened
// with the password, the file reads in the output, under the source's
// encryption, another, or none.
func TestWrite_EmbeddedFilesAloneEncrypted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const newPassword = "another"
	again := WithEncryption(models.EncryptConfig{UserPassword: newPassword, Algorithm: models.EncryptAES256, Permissions: -1})
	title := func(w *Writer) { w.SetMetadata(models.Metadata{Title: "T"}) }
	write := func(edit func(*Writer), opts ...WriteOption) func(*Reader, io.Writer) error {
		return func(r *Reader, dst io.Writer) error {
			w := NewWriter(r)
			if edit != nil {
				edit(w)
			}
			return w.WriteTo(ctx, dst, opts...)
		}
	}
	remediate := func(profile models.PDFAProfile) func(*Reader, io.Writer) error {
		return func(r *Reader, dst io.Writer) error {
			w := NewWriter(r)
			defer w.Close()
			if _, err := w.RemediatePDFA(ctx, profile); err != nil {
				return err
			}
			return w.WriteTo(ctx, dst)
		}
	}
	for _, tc := range []struct {
		name string
		run  func(r *Reader, dst io.Writer) error
		// password opens the embedded file of the output, "" when the output
		// is not encrypted.
		password string
	}{
		{"full rewrite", write(nil, WithFullRewrite()), encryptedPassword},
		{"full rewrite, object streams", write(nil, WithFullRewrite(), WithObjectStreams()), encryptedPassword},
		{"incremental", write(title), encryptedPassword},
		{"signed", write(func(w *Writer) { w.Sign(newCMSTestSigner(t)) }), encryptedPassword},
		{"encrypted again", write(nil, again), newPassword},
		{"encryption removed", write(title, WithEncryptionRemoval()), ""},
		{"PDF/A-3b remediation", remediate(models.PDFA3b), ""},
		{"split", func(r *Reader, dst io.Writer) error { return Split(ctx, r, []int{1}, dst) }, encryptedPassword},
		{"merge", func(r *Reader, dst io.Writer) error {
			return Merge(ctx, []*Reader{r, r}, dst, WithEncryptionRemoval())
		}, ""},
		{"merge, encrypted again", func(r *Reader, dst io.Writer) error { return Merge(ctx, []*Reader{r}, dst, again) }, newPassword},
	} {
		for _, own := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/own filter %v", tc.name, own), func(t *testing.T) {
				src := embeddedFilesOnlyPDF(t, models.EncryptAES256, "EFOpen", own)

				var refused bytes.Buffer
				if err := tc.run(openEFOnly(t, src), &refused); !errors.Is(err, ErrEncryptedNotAuthenticated) {
					t.Errorf("without the password: %v, want ErrEncryptedNotAuthenticated", err)
				}
				if refused.Len() > 0 {
					t.Errorf("the refused write left %d bytes", refused.Len())
				}

				var out bytes.Buffer
				if err := tc.run(openEFOnly(t, src, WithPassword(encryptedPassword)), &out); err != nil {
					t.Fatalf("with the password: %v", err)
				}
				r := openEFOnly(t, out.Bytes(), WithPassword(tc.password))
				if got, want := r.IsEncrypted(), tc.password != ""; got != want {
					t.Errorf("the output is encrypted: %v, want %v", got, want)
				}
				if got, err := attachmentText(t, r, "note.txt"); err != nil || got != efOnlyAttachment {
					t.Errorf("the attachment of the output = %q, %v; want %q", got, err, efOnlyAttachment)
				}
				if tc.password == "" {
					return
				}
				// Under a kept encryption the document still opens without its
				// password; under a new one it does not.
				locked, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
				if tc.password == newPassword {
					if !errors.Is(err, ErrInvalidPassword) {
						t.Errorf("opening the output encrypted again without its password: %v, want ErrInvalidPassword", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("opening the output without its password: %v", err)
				}
				defer locked.Close()
				if got, err := attachmentText(t, locked, "note.txt"); !errors.Is(err, ErrInvalidPassword) {
					t.Errorf("the attachment of the output without the password = %q, %v; want ErrInvalidPassword", got, err)
				}
			})
		}
	}

	t.Run("nothing to change", func(t *testing.T) {
		src := embeddedFilesOnlyPDF(t, models.EncryptAES256, "EFOpen", false)
		var out bytes.Buffer
		if err := NewWriter(openEFOnly(t, src)).WriteTo(ctx, &out); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.Bytes(), src) {
			t.Error("a write with nothing to change did not copy the source")
		}
	})
	t.Run("PDF/A-1b remediation", func(t *testing.T) {
		src := embeddedFilesOnlyPDF(t, models.EncryptAES256, "EFOpen", false)
		if err := remediate(models.PDFA1b)(openEFOnly(t, src), io.Discard); !errors.Is(err, ErrEncryptedNotAuthenticated) {
			t.Errorf("without the password: %v, want ErrEncryptedNotAuthenticated", err)
		}
	})
	t.Run("compose", func(t *testing.T) {
		r := openEFOnly(t, embeddedFilesOnlyPDF(t, models.EncryptAES256, "EFOpen", false))
		if err := Compose(ctx, 612, 792, []Placement{{Source: r}}, io.Discard, WithEncryptionRemoval()); !errors.Is(err, ErrEncryptedNotAuthenticated) {
			t.Errorf("Compose without the password: %v, want ErrEncryptedNotAuthenticated", err)
		}
	})
	t.Run("an attachment added under the kept encryption", func(t *testing.T) {
		var out bytes.Buffer
		w := NewWriter(openEFOnly(t, embeddedFilesOnlyPDF(t, models.EncryptAES256, "EFOpen", false), WithPassword(encryptedPassword)))
		w.AddAttachment("new.txt", []byte("added"), "text/plain")
		if err := w.WriteTo(ctx, &out); err != nil {
			t.Fatal(err)
		}
		if got, err := attachmentText(t, openEFOnly(t, out.Bytes()), "new.txt"); !errors.Is(err, ErrInvalidPassword) {
			t.Errorf("the added attachment without the password = %q, %v; want ErrInvalidPassword", got, err)
		}
		if got, err := attachmentText(t, openEFOnly(t, out.Bytes(), WithPassword(encryptedPassword)), "new.txt"); err != nil || got != "added" {
			t.Errorf("the added attachment = %q, %v", got, err)
		}
	})
}
