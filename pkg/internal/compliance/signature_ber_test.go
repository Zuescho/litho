package compliance

import (
	"bytes"
	"encoding/base64"
	"testing"
)

// TestParseCMSSignatureBER pins that a SignedData written in BER with
// indefinite lengths, as openssl cms -sign -stream writes it, reads like its
// DER form: one certificate, one signer, so ISO 19005-2, 6.4.3 t2 and t3 both
// pass, as veraPDF finds. Zero padding after the value, which a signature
// /Contents carries, is ignored.
//
// # Corpus evidence
//
//   - pdfjs issue16553.pdf: veraPDF finds one certificate and one signer in
//     its BER SignedData.
func TestParseCMSSignatureBER(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, b64 string }{
		{"BER with indefinite lengths", cmsSignedBERBase64},
		{"DER", cmsSignedDERBase64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			blob, err := base64.StdEncoding.DecodeString(tc.b64)
			if err != nil {
				t.Fatalf("decode fixture: %v", err)
			}
			padded := append(bytes.Clone(blob), make([]byte, 64)...)
			info, err := parseCMSSignature(padded)
			if err != nil {
				t.Fatalf("parseCMSSignature: %v", err)
			}
			if !info.HasCertificate || info.SignerCount != 1 {
				t.Errorf("got %+v, want a certificate and one signer", info)
			}
		})
	}
}
