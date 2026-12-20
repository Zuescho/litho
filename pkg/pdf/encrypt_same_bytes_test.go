package pdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/cryptotest"

	"github.com/gotenberg/litho/pkg/models"
)

// stringsPDF builds a one-page document with n annotations, each holding
// several strings, so an encrypted write draws many initialization vectors.
func stringsPDF(n int) []byte {
	annots := make([]string, n)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"", // the pages
		"", // the page
		"<< /Length 0 >>\nstream\n\nendstream",
	}
	for i := range n {
		annots[i] = fmt.Sprintf("%d 0 R", len(objs)+1)
		objs = append(objs, fmt.Sprintf(
			"<< /Type /Annot /Subtype /Text /Rect [%d 10 %d 30] /Contents (note %d) /T (author %d) /NM (name %d) /Subj (subject %d) /M (D:2026010100000%dZ) >>",
			10+20*i, 30+20*i, i, i, i, i, i%10))
	}
	objs[1] = "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"
	objs[2] = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Annots [" + strings.Join(annots, " ") + "] >>"
	return buildPDF(objs)
}

// TestEncrypt_SameBytesUnderTheSameRandomness pins that an encrypted write
// draws its randomness in an order fixed by the document: under the same
// random source it gives the same bytes on every run. AES-CBC takes a fresh
// random initialization vector for every string and stream (ISO 32000-1,
// 7.6.2), drawn in map order before, so two runs of one binary under one seed
// wrote two files.
//
// Not parallel: [cryptotest.SetGlobalRandom] replaces crypto/rand for the
// whole test binary.
func TestEncrypt_SameBytesUnderTheSameRandomness(t *testing.T) {
	src := stringsPDF(12)
	for name, alg := range map[string]models.EncryptAlgorithm{
		"RC4-128": models.EncryptRC4_128, "AES-128": models.EncryptAES128, "AES-256": models.EncryptAES256,
	} {
		t.Run(name, func(t *testing.T) {
			var first []byte
			for run := range 8 {
				var out bytes.Buffer
				t.Run(fmt.Sprint(run), func(t *testing.T) {
					cryptotest.SetGlobalRandom(t, 1)
					ctx := context.Background()
					r, err := Open(ctx, bytes.NewReader(src), int64(len(src)))
					if err != nil {
						t.Fatalf("Open: %v", err)
					}
					defer r.Close()
					if err := NewWriter(r).WriteTo(ctx, &out, WithFullRewrite(), WithEncryption(models.EncryptConfig{
						UserPassword: "u", OwnerPassword: "o", Algorithm: alg, Permissions: -1,
					})); err != nil {
						t.Fatalf("WriteTo: %v", err)
					}
				})
				if run == 0 {
					first = out.Bytes()
				} else if !bytes.Equal(out.Bytes(), first) {
					t.Fatalf("run %d wrote other bytes than run 0 under the same random source", run)
				}
			}
		})
	}
}
