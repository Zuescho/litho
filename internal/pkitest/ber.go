package pkitest

import (
	"crypto/x509"
	"encoding/asn1"
	"testing"
)

// ToBER returns der, a DER SignedData, in the BER a streaming signer writes
// (ITU-T X.690, 8): every constructed value takes the indefinite length and
// every OCTET STRING is split in two chunks. Its certificates stay in DER, the
// encoding their issuer signed (RFC 5280, 4.1.1.3). The values and their order
// are kept, so a signature over their DER encoding holds.
func ToBER(t testing.TB, der []byte) []byte {
	t.Helper()
	var v asn1.RawValue
	rest, err := asn1.Unmarshal(der, &v)
	if err != nil || len(rest) != 0 {
		t.Fatalf("ToBER: %v, %d bytes after the value", err, len(rest))
	}
	if _, err := x509.ParseCertificate(v.FullBytes); err == nil {
		return v.FullBytes
	}
	if v.Class == asn1.ClassUniversal && v.Tag == asn1.TagOctetString {
		half := len(v.Bytes) / 2
		out := []byte{0x24, 0x80}
		for _, chunk := range [][]byte{v.Bytes[:half], v.Bytes[half:]} {
			enc, err := asn1.Marshal(chunk)
			if err != nil {
				t.Fatalf("ToBER: %v", err)
			}
			out = append(out, enc...)
		}
		return append(out, 0, 0)
	}
	if !v.IsCompound {
		return v.FullBytes
	}
	// Every tag of a SignedData takes one byte.
	out := []byte{v.FullBytes[0], 0x80}
	for rest := v.Bytes; len(rest) > 0; {
		var child asn1.RawValue
		if rest, err = asn1.Unmarshal(rest, &child); err != nil {
			t.Fatalf("ToBER: %v", err)
		}
		out = append(out, ToBER(t, child.FullBytes)...)
	}
	return append(out, 0, 0)
}
