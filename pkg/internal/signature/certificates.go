package signature

import (
	"bytes"
	"crypto/x509"
	"encoding/asn1"
	"math/big"
)

// parseCertificate is [x509.ParseCertificate] for a certificate whose serial
// number may be negative, which crypto/x509 refuses. RFC 5280, 4.1.2.2 asks
// certificate authorities for a positive one and certificate users to handle
// the others gracefully: a signature made under one is as good, and the number
// only names the certificate.
//
// # Corpus evidence
//
//   - pdfjs issue17169.pdf's second signature and issue18801.pdf's: the
//     signer's self-signed certificate has a negative serial number. OpenSSL
//     4.1.0 and poppler's pdfsig verify both signatures.
func parseCertificate(der []byte) (*x509.Certificate, error) {
	cert, err := x509.ParseCertificate(der)
	if err == nil {
		return cert, nil
	}
	start, serial := negativeSerial(der)
	if serial == nil {
		return nil, err
	}
	// The certificate is parsed with a positive serial number of the same
	// length, then given back its own and the bytes its issuer signed. 1 is a
	// first octet that is positive and that no octet after it makes redundant
	// (X.690, 8.3.2).
	patched := bytes.Clone(der)
	patched[start] = 1
	cert, patchedErr := x509.ParseCertificate(patched)
	if patchedErr != nil {
		return nil, patchedErr
	}
	tbs := bytes.Index(patched, cert.RawTBSCertificate)
	cert.Raw = bytes.Clone(der)
	cert.RawTBSCertificate = cert.Raw[tbs : tbs+len(cert.RawTBSCertificate)]
	cert.SerialNumber = serial
	return cert, nil
}

// negativeSerial returns the serial number of the certificate der when it is
// negative, and the offset of its first contents octet; nil otherwise.
func negativeSerial(der []byte) (start int, serial *big.Int) {
	// RFC 5280, 4.1: the Certificate and its TBSCertificate are SEQUENCEs, and
	// the serial number follows the version, [0] EXPLICIT and optional.
	content := der
	for range 2 {
		var seq asn1.RawValue
		if _, err := asn1.Unmarshal(content, &seq); err != nil || seq.Class != asn1.ClassUniversal || seq.Tag != asn1.TagSequence {
			return 0, nil
		}
		start += len(seq.FullBytes) - len(seq.Bytes)
		content = seq.Bytes
	}
	var v asn1.RawValue
	rest, err := asn1.Unmarshal(content, &v)
	if err == nil && v.Class == asn1.ClassContextSpecific && v.Tag == 0 {
		start += len(v.FullBytes)
		content = rest
		_, err = asn1.Unmarshal(content, &v)
	}
	if err != nil {
		return 0, nil
	}
	if _, err := asn1.Unmarshal(content, &serial); err != nil || serial.Sign() >= 0 {
		return 0, nil
	}
	return start + len(v.FullBytes) - len(v.Bytes), serial
}

// parseCertificates is [x509.ParseCertificates] by [parseCertificate]: der
// holds certificates one after another, and one that does not parse fails them
// all.
func parseCertificates(der []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for len(der) > 0 {
		var v asn1.RawValue
		rest, err := asn1.Unmarshal(der, &v)
		if err != nil {
			return nil, err
		}
		cert, err := parseCertificate(v.FullBytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, cert)
		der = rest
	}
	return certs, nil
}
