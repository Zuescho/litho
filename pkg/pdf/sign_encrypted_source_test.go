package pdf

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
	"github.com/gotenberg/litho/pkg/plugins"
)

// TestWriterSignsAnEncryptedSourceAfterARemediation pins what a remediation
// does to a signature asked for on an encrypted source, whatever was queued
// before it and however many rounds it kept.
//
// A remediation reads a decrypted copy of the source when an edit is queued
// before it or when it keeps a later round. A signature asked for on the
// encrypted document goes on that document: the output is the remediated
// rewrite under the source's encryption, signed in an update on top, never the
// decrypted copy. A PDF/A remediation writes its output in the clear (ISO
// 19005-2, 6.1.3), a decryption the caller did not ask for beside the
// signature, so it is refused.
func TestWriterSignsAnEncryptedSourceAfterARemediation(t *testing.T) {
	t.Parallel()

	const userPw = "secret"
	encrypted := encryptedWithUserPassword(t, userPw, "owner")
	edit := func(w *Writer) { w.SetMetadata(models.Metadata{Title: "edited"}) }
	pdfa := func(ctx context.Context, w *Writer) error {
		_, err := w.RemediatePDFA(ctx, models.PDFA2b)
		return err
	}

	for _, tc := range []struct {
		name  string
		signs bool
		write func(ctx context.Context, t *testing.T, r *Reader, signer plugins.Signer, out *bytes.Buffer) error
	}{
		{
			name: "a PDF/A-2b remediation",
			write: func(ctx context.Context, t *testing.T, r *Reader, signer plugins.Signer, out *bytes.Buffer) error {
				w := NewWriter(r)
				defer w.Close()
				if err := pdfa(ctx, w); err != nil {
					t.Fatalf("RemediatePDFA: %v", err)
				}
				w.Sign(signer)
				return w.WriteTo(ctx, out)
			},
		},
		{
			name: "an edit then a PDF/A-2b remediation",
			write: func(ctx context.Context, t *testing.T, r *Reader, signer plugins.Signer, out *bytes.Buffer) error {
				w := NewWriter(r)
				defer w.Close()
				edit(w)
				if err := pdfa(ctx, w); err != nil {
					t.Fatalf("RemediatePDFA: %v", err)
				}
				w.Sign(signer)
				return w.WriteTo(ctx, out)
			},
		},
		{
			name:  "Sign, an edit, then a PDF/UA-1 remediation",
			signs: true,
			write: func(ctx context.Context, t *testing.T, r *Reader, signer plugins.Signer, out *bytes.Buffer) error {
				w := NewWriter(r)
				defer w.Close()
				w.Sign(signer)
				edit(w)
				if _, err := w.RemediatePDFUA(ctx, models.PDFUA1); err != nil {
					t.Fatalf("RemediatePDFUA: %v", err)
				}
				return w.WriteTo(ctx, out)
			},
		},
		{
			name:  "a remediation keeping a later round",
			signs: true,
			write: func(ctx context.Context, t *testing.T, r *Reader, signer plugins.Signer, out *bytes.Buffer) error {
				w := NewWriter(r)
				defer w.Close()
				e := &roundsEngine{steps: []roundsStep{{keys: []string{"PageLayout"}}, {keys: []string{"PageMode"}}}}
				if _, err := w.remediate(ctx, engineTarget, models.DefaultRegressionTolerance, e.revalidate, e.run); err != nil {
					t.Fatalf("remediate: %v", err)
				}
				if len(e.disabled) != 2 {
					t.Fatalf("the engine ran %d rounds, want 2", len(e.disabled))
				}
				w.Sign(signer)
				return w.WriteTo(ctx, out)
			},
		},
		{
			name: "a pipeline signing after an edit and a remediation",
			write: func(ctx context.Context, _ *testing.T, r *Reader, signer plugins.Signer, out *bytes.Buffer) error {
				_, err := NewPipeline().Open(r).
					Apply(func(ctx context.Context, w *Writer) error {
						edit(w)
						return pdfa(ctx, w)
					}).
					Apply(func(_ context.Context, w *Writer) error {
						w.Sign(signer)
						return nil
					}).
					WriteTo(ctx, out)
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			r, err := Open(ctx, bytes.NewReader(encrypted), int64(len(encrypted)), WithPassword(userPw))
			if err != nil {
				t.Fatalf("Open with the user password: %v", err)
			}
			defer r.Close()
			signer := newCMSTestSigner(t)
			var out bytes.Buffer
			err = tc.write(ctx, t, r, signer, &out)
			if tc.signs {
				if err != nil {
					t.Fatalf("the write returned %v", err)
				}
				checkSignedUnderEncryption(t, out.Bytes(), userPw, r, 1)
				return
			}
			if !errors.Is(err, ErrSignFullRewriteIncompatible) {
				t.Fatalf("the write returned %v, want ErrSignFullRewriteIncompatible", err)
			}
			if out.Len() != 0 {
				t.Errorf("the refused write wrote %d bytes", out.Len())
			}
			if n := signer.calls.Load(); n != 0 {
				t.Errorf("the signer ran %d times for a refused write", n)
			}
		})
	}
}

// checkSignedUnderEncryption checks data opens with password under the
// encryption of src and holds want signatures, each verifying.
func checkSignedUnderEncryption(t *testing.T, data []byte, password string, src *Reader, want int) {
	t.Helper()
	r := openEncrypted(t, data, password, src)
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
	}
}

// TestWriter_SignEncryptedSourceInTheClear_ReturnsIncompatible covers the arm
// of the sign-compatibility guard the source reaches: an encrypted source whose
// output would not keep its encryption. The signature belongs in the encrypted
// document, and [WithEncryptionRemoval] asks for a decrypted one.
//
// The document must be AUTHENTICATED, and that is the precondition below rather
// than an assumption: an unauthenticated encrypted source is refused earlier by
// [ErrEncryptedNotAuthenticated], which would make this test pass against the
// wrong guard entirely.
func TestWriter_SignEncryptedSourceInTheClear_ReturnsIncompatible(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const userPw = "secret"
	encrypted := encryptedWithUserPassword(t, userPw, "owner")

	r, err := Open(ctx, bytes.NewReader(encrypted), int64(len(encrypted)), WithPassword(userPw))
	if err != nil {
		t.Fatalf("Open with the user password: %v", err)
	}
	defer r.Close()

	if !r.IsEncrypted() {
		t.Fatal("precondition: the fixture is not encrypted, so this exercises no encryption arm")
	}

	w := NewWriter(r)
	w.Sign(&mockSigner{})

	var out bytes.Buffer
	err = w.WriteTo(ctx, &out, WithEncryptionRemoval())
	if !errors.Is(err, ErrSignFullRewriteIncompatible) {
		t.Errorf("WriteTo = %v, want errors.Is(err, ErrSignFullRewriteIncompatible)", err)
	}
	// Not the unauthenticated guard: that one fires earlier, and matching it
	// here would mean the fixture never reached the sign-compatibility check.
	if errors.Is(err, ErrEncryptedNotAuthenticated) {
		t.Errorf("WriteTo = %v, matched ErrEncryptedNotAuthenticated: the source was "+
			"authenticated, so this test did not reach the guard it targets", err)
	}
}

// TestWriter_SignPlaintextSource_IsAccepted is the control that keeps the test
// above honest.
//
// Without it, a guard that rejected every signed write would satisfy the
// assertion there. Signing a plaintext document with no other operation must
// still succeed, because that is the whole supported case for signing.
func TestWriter_SignPlaintextSource_IsAccepted(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := writerTestPDF()

	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	if r.IsEncrypted() {
		t.Fatal("precondition: the plaintext fixture reports as encrypted")
	}

	w := NewWriter(r)
	w.Sign(&mockSigner{})

	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo on a plaintext source: %v, want it accepted", err)
	}
	if out.Len() == 0 {
		t.Error("WriteTo produced no output")
	}
}
