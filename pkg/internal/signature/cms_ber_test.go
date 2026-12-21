package signature

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gotenberg/litho/internal/pkitest"
)

// berSignature returns a timestamped signature over content, in DER and in the
// BER of it (see [pkitest.ToBER]).
func berSignature(t *testing.T, content []byte) (pki *pkitest.PKI, der, inBER []byte) {
	t.Helper()
	pki = pkitest.New(t)
	s, err := NewCMSSigner(pki.Leaf, pki.LeafKey, []*x509.Certificate{pki.Intermediate})
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(content)
	der, err = s.Sign(digest[:], time.Now(), true)
	if err != nil {
		t.Fatal(err)
	}
	value, err := SignatureValue(der)
	if err != nil {
		t.Fatal(err)
	}
	imprint := sha256.Sum256(value)
	token, err := RequestTimestamp(context.Background(), pki.TSAURL(), imprint[:])
	if err != nil {
		t.Fatal(err)
	}
	if der, err = AddSignatureTimestamp(der, token); err != nil {
		t.Fatal(err)
	}
	return pki, der, pkitest.ToBER(t, der)
}

// verifyContents verifies contents over content as [VerifySignatures] does.
func verifyContents(t *testing.T, contents, content []byte) (*x509.Certificate, error) {
	t.Helper()
	der := derContents(contents)
	certs, err := parsePKCS7Certificates(der)
	if err != nil {
		return nil, err
	}
	return verifyCMSSignature(der, content, certs)
}

// TestVerifyBERSignature pins that a SignedData in BER verifies as its DER does,
// padded with zeros as a /Contents is, its timestamp token included, and that
// it is read without being edited: [AddSignatureTimestamp] still refuses it.
func TestVerifyBERSignature(t *testing.T) {
	t.Parallel()
	content := []byte("the signed byte ranges of a PDF")
	pki, der, inBER := berSignature(t, content)
	if inBER[1] != 0x80 {
		t.Fatalf("the BER signature starts % x, want an indefinite length", inBER[:2])
	}
	for _, padding := range []int{0, 1, 4096} {
		padded := append(bytes.Clone(inBER), make([]byte, padding)...)
		if got := derContents(padded); !bytes.Equal(got, der) {
			t.Errorf("padded with %d bytes, it does not re-encode to its DER", padding)
		}
		signer, err := verifyContents(t, padded, content)
		if err != nil || !bytes.Equal(signer.Raw, pki.Leaf.Raw) {
			t.Errorf("padded with %d bytes: %v, want it signed by the leaf", padding, err)
		}
		ts, err := signatureTimestamp(derContents(padded), content, false)
		if err != nil || ts == nil || !bytes.Equal(ts.Signer.Raw, pki.TSA.Raw) {
			t.Errorf("padded with %d bytes: timestamp %+v, %v; want one from the TSA", padding, ts, err)
		}
	}
	if _, err := AddSignatureTimestamp(inBER, der); !errors.Is(err, ErrSignatureMalformed) {
		t.Errorf("AddSignatureTimestamp on BER: %v, want ErrSignatureMalformed", err)
	}
}

// TestVerifyBERSignature_Tampered pins that reading BER lets no change through:
// one byte of the content, of any signed attribute or of the signature value.
func TestVerifyBERSignature_Tampered(t *testing.T) {
	t.Parallel()
	content := []byte("the signed byte ranges of a PDF")
	_, der, inBER := berSignature(t, content)

	for i := range content {
		other := bytes.Clone(content)
		other[i] ^= 1
		if _, err := verifyContents(t, inBER, other); !errors.Is(err, ErrSignatureInvalid) {
			t.Errorf("content byte %d changed: %v, want ErrSignatureInvalid", i, err)
		}
	}

	var ci contentInfo
	var sd signedDataFull
	if _, err := asn1.Unmarshal(der, &ci); err != nil {
		t.Fatal(err)
	}
	if _, err := asn1.Unmarshal(ci.Content.Bytes, &sd); err != nil {
		t.Fatal(err)
	}
	si := sd.SignerInfos[0]
	for name, value := range map[string][]byte{
		"signed attributes": si.SignedAttrs.FullBytes,
		"signature value":   mustMarshal(t, si.Signature),
	} {
		part := pkitest.ToBER(t, value)
		at := bytes.Index(inBER, part)
		if at < 0 {
			t.Fatalf("the BER signature does not hold its %s", name)
		}
		for i := range part {
			tampered := bytes.Clone(inBER)
			tampered[at+i] ^= 1
			if _, err := verifyContents(t, tampered, content); err == nil {
				t.Errorf("%s, byte %d changed: it verifies", name, i)
			}
		}
	}

	// A messageDigest made to match the changed content leaves the signature
	// over the attributes to say so.
	other := bytes.Clone(content)
	other[0] ^= 1
	was, is := sha256.Sum256(content), sha256.Sum256(other)
	forged := inBER
	for _, half := range [][2]int{{0, 16}, {16, 32}} {
		if !bytes.Contains(forged, was[half[0]:half[1]]) {
			t.Fatal("the BER signature does not hold its messageDigest in two chunks")
		}
		forged = bytes.ReplaceAll(forged, was[half[0]:half[1]], is[half[0]:half[1]])
	}
	if _, err := verifyContents(t, forged, other); !errors.Is(err, ErrSignatureInvalid) {
		t.Errorf("a forged messageDigest: %v, want ErrSignatureInvalid", err)
	}
}

// TestVerifyCMSSignature_AttributeOrder pins that signed attributes a
// SignedData holds in another order than DER's verify when the signature is
// over their DER encoding, the one RFC 5652, 5.4 has signed, and when it is
// over them as they stand, as OpenSSL reads them.
func TestVerifyCMSSignature_AttributeOrder(t *testing.T) {
	t.Parallel()
	key, cert := testSigningCert(t)
	certs := []*x509.Certificate{cert}
	content := []byte("the signed byte ranges of a PDF")
	parts, err := splitSignerInfo(buildSignedCMS(t, key, cert, content))
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(parts.signerInfo, func(e asn1.RawValue) bool { return e.Class == asn1.ClassContextSpecific && e.Tag == 0 })
	attrs, err := rawElements(parts.signerInfo[at].Bytes)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(attrs, func(a, b asn1.RawValue) int { return compareDER(b.FullBytes, a.FullBytes) })
	var reversed, sorted []byte
	for i := range attrs {
		reversed = append(reversed, attrs[i].FullBytes...)
		sorted = append(sorted, attrs[len(attrs)-1-i].FullBytes...)
	}
	set := func(content []byte) []byte {
		return mustMarshal(t, asn1.RawValue{Tag: asn1.TagSet, IsCompound: true, Bytes: content})
	}
	for name, tc := range map[string]struct {
		signed []byte
		want   error
	}{
		"signed in DER order": {set(sorted), nil},
		"signed as they lie":  {set(reversed), nil},
		"signed over others":  {set(sorted[:len(attrs[1].FullBytes)]), ErrSignatureInvalid},
	} {
		digest := sha256.Sum256(tc.signed)
		value, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		var si []byte
		for i, e := range parts.signerInfo {
			switch {
			case i == at:
				si = append(si, mustMarshal(t, asn1.RawValue{Class: asn1.ClassContextSpecific, IsCompound: true, Bytes: reversed})...)
			case e.Class == asn1.ClassUniversal && e.Tag == asn1.TagOctetString:
				si = append(si, mustMarshal(t, value)...)
			default:
				si = append(si, e.FullBytes...)
			}
		}
		var sd []byte
		for _, e := range parts.signedData {
			sd = append(sd, e.FullBytes...)
		}
		sd = append(sd, set(mustMarshal(t, asn1.RawValue{Tag: asn1.TagSequence, IsCompound: true, Bytes: si}))...)
		der := mustMarshal(t, contentInfo{
			ContentType: oidCMSSignedData,
			Content: asn1.RawValue{Class: asn1.ClassContextSpecific, IsCompound: true, Bytes: mustMarshal(t,
				asn1.RawValue{Tag: asn1.TagSequence, IsCompound: true, Bytes: sd})},
		})
		if _, err := verifyCMSSignature(der, content, certs); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
}

// TestDERContents_Bounds pins that contents past the size or the nesting BER is
// read to are left as they are, and that DER is, whatever its size.
func TestDERContents_Bounds(t *testing.T) {
	t.Parallel()
	large := func(open, end []byte) []byte {
		return slices.Concat(open, mustMarshal(t, make([]byte, maxBERContents)), []byte{0x05, 0x00}, end)
	}
	inDER := mustMarshal(t, asn1.RawValue{Tag: asn1.TagSequence, IsCompound: true, Bytes: large(nil, nil)})
	for name, contents := range map[string][]byte{
		"BER past the size":    append(large([]byte{0x30, 0x80}, nil), 0x05, 0x00, 0, 0),
		"BER past the nesting": bytes.Repeat([]byte{0x30, 0x80}, 1<<15),
		"DER past the size":    inDER,
	} {
		if got := derContents(contents); !bytes.Equal(got, contents) {
			t.Errorf("%s: re-encoded to %d bytes of %d", name, len(got), len(contents))
		}
	}
}
