package pdf

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/gotenberg/litho/internal/pkitest"
	"github.com/gotenberg/litho/pkg/plugins"
)

// berSigner is a Signer whose SignedData is BER, as a streaming signer writes
// it.
type berSigner struct {
	plugins.Signer
	t *testing.T
}

func (s berSigner) Sign(digest []byte) ([]byte, error) {
	der, err := s.Signer.Sign(digest)
	if err != nil {
		return nil, err
	}
	return pkitest.ToBER(s.t, der), nil
}

// TestVerifySignatures_BER pins that a signature in BER verifies, and that one
// byte of the signed file or of a signed attribute changed makes it invalid.
//
// # Corpus evidence
//
//   - pdfjs issue15033.pdf and issue16553.pdf: BER signatures that OpenSSL
//     4.1.0 and poppler's pdfsig verify.
func TestVerifySignatures_BER(t *testing.T) {
	t.Parallel()
	pki := pkitest.New(t)
	signer, err := NewSigner(pki.Leaf, pki.LeafKey, pki.Intermediate)
	if err != nil {
		t.Fatal(err)
	}
	signed := signWith(t, writerTestPDF(), berSigner{signer, t})
	if !bytes.Contains(bytes.ToLower(signed), []byte("/contents <3080")) {
		t.Fatal("the signed file holds no BER /Contents")
	}

	content := bytes.Clone(signed)
	at := bytes.Index(content, []byte("/MediaBox"))
	content[bytes.IndexByte(content[at:], '7')+at] = '8'

	// The signing-time attribute: its type, the SET, then the UTCTime
	// YYMMDDhhmmssZ, whose last digit is the second half of its twelfth octet.
	attribute := bytes.Clone(signed)
	oid := hex.EncodeToString([]byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x09, 0x05, 0x31, 0x80, 0x17, 0x0d})
	at = bytes.Index(bytes.ToLower(attribute), []byte(oid))
	if at < 0 {
		t.Fatal("the signed file holds no signing-time attribute")
	}
	digit := at + len(oid) + 2*11 + 1
	attribute[digit] = '0' + (attribute[digit]-'0'+1)%10

	for name, tc := range map[string]struct {
		data []byte
		want bool
	}{
		"as signed":                  {signed, true},
		"a content byte changed":     {content, false},
		"a signed attribute changed": {attribute, false},
	} {
		results := verifyWith(t, tc.data, pki)
		if len(results) != 1 {
			t.Fatalf("%s: %d signatures, want 1", name, len(results))
		}
		v := results[0]
		if v.HashValid != tc.want || !v.CertChainValid || (v.ErrorMessage == "") != tc.want || v.SignerCN != pki.Leaf.Subject.CommonName {
			t.Errorf("%s: hash %v, chain %v, signer %q, error %q; want hash %v", name, v.HashValid, v.CertChainValid, v.SignerCN, v.ErrorMessage, tc.want)
		}
	}
}
