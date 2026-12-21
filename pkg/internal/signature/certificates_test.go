package signature

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"math/big"
	"testing"
)

// withSerial returns cert, self-signed by key, signed again with the serial
// number whose contents octets are serial.
func withSerial(t *testing.T, key *ecdsa.PrivateKey, cert *x509.Certificate, serial []byte) []byte {
	t.Helper()
	var outer, tbs asn1.RawValue
	if _, err := asn1.Unmarshal(cert.Raw, &outer); err != nil {
		t.Fatal(err)
	}
	rest, err := asn1.Unmarshal(outer.Bytes, &tbs)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := rawElements(tbs.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	var content []byte
	for i, p := range parts {
		// RFC 5280, 4.1: the version, then the serial number.
		if i == 1 {
			p.FullBytes = mustMarshal(t, asn1.RawValue{Tag: asn1.TagInteger, Bytes: serial})
		}
		content = append(content, p.FullBytes...)
	}
	sequence := func(content []byte) []byte {
		return mustMarshal(t, asn1.RawValue{Tag: asn1.TagSequence, IsCompound: true, Bytes: content})
	}
	signed := sequence(content)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	var alg asn1.RawValue
	if _, err := asn1.Unmarshal(rest, &alg); err != nil {
		t.Fatal(err)
	}
	return sequence(append(append(signed, alg.FullBytes...), mustMarshal(t, asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)})...))
}

// TestParseCertificate_NegativeSerial pins that a certificate with a negative
// serial number parses as its issuer signed it, and that a signature made under
// it verifies, its signer named by that number.
func TestParseCertificate_NegativeSerial(t *testing.T) {
	t.Parallel()
	key, cert := testSigningCert(t)
	content := []byte("the signed byte ranges of a PDF")
	for _, tc := range []struct {
		octets []byte
		want   int64
	}{
		{[]byte{0xFF}, -1},
		{[]byte{0x80}, -128},
		{[]byte{0x80, 0x00}, -32768},
		{[]byte{0xDC, 0x01, 0x02}, -2359038},
	} {
		der := withSerial(t, key, cert, tc.octets)
		if _, err := x509.ParseCertificate(der); err == nil {
			t.Fatalf("serial % x: crypto/x509 parses it, so the test shows nothing", tc.octets)
		}
		got, err := parseCertificate(der)
		if err != nil {
			t.Errorf("serial % x: %v", tc.octets, err)
			continue
		}
		if got.SerialNumber.Cmp(big.NewInt(tc.want)) != 0 || !bytes.Equal(got.Raw, der) || !bytes.Contains(der, got.RawTBSCertificate) {
			t.Errorf("serial % x: serial number %v, want %d and the certificate's own bytes", tc.octets, got.SerialNumber, tc.want)
		}
		if err := got.CheckSignature(got.SignatureAlgorithm, got.RawTBSCertificate, got.Signature); err != nil {
			t.Errorf("serial % x: its own signature: %v", tc.octets, err)
		}

		// The certificate comes second, so only its serial number names it.
		_, other := testSigningCert(t)
		certs, err := parseCertificates(append(bytes.Clone(other.Raw), der...))
		if err != nil || len(certs) != 2 {
			t.Fatalf("serial % x: parseCertificates = %d, %v; want both", tc.octets, len(certs), err)
		}
		signer, err := verifyCMSSignature(buildSignedCMS(t, key, got, content), content, certs)
		if err != nil || !bytes.Equal(signer.Raw, der) {
			t.Errorf("serial % x: a signature under it: %v", tc.octets, err)
		}
	}
}

// TestParseCertificate_Refuses pins that a certificate crypto/x509 refuses for
// another reason stays refused.
func TestParseCertificate_Refuses(t *testing.T) {
	t.Parallel()
	key, cert := testSigningCert(t)
	negative := withSerial(t, key, cert, []byte{0xFF})
	for name, der := range map[string][]byte{
		"nothing":                  nil,
		"a truncated certificate":  negative[:len(negative)/2],
		"bytes after it":           append(bytes.Clone(negative), 0),
		"a redundant serial octet": withSerial(t, key, cert, []byte{0xFF, 0x80}),
		"no certificate":           {0x30, 0x02, 0x30, 0x00},
	} {
		if got, err := parseCertificate(der); err == nil {
			t.Errorf("%s: parsed as %v", name, got.Subject)
		}
	}
}

// FuzzParseCertificates feeds arbitrary bytes to [parseCertificates] and
// asserts it never panics and gives each certificate back its own bytes.
func FuzzParseCertificates(f *testing.F) {
	_, cert := testSigningCert(f)
	negative := bytes.Clone(cert.Raw)
	start := bytes.Index(negative, []byte{0x02, 0x02, 0x42, 0x42})
	negative[start+2] = 0xC2
	f.Add(negative)
	f.Add(negative[:len(negative)/2])
	f.Add(append(bytes.Clone(cert.Raw), negative...))
	f.Fuzz(func(t *testing.T, data []byte) {
		certs, err := parseCertificates(data)
		if err != nil {
			return
		}
		var raw []byte
		for _, c := range certs {
			raw = append(raw, c.Raw...)
		}
		if !bytes.Equal(raw, data) {
			t.Fatalf("the certificates hold % x, want % x", raw, data)
		}
	})
}
