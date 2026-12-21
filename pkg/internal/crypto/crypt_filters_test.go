package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" //nolint:gosec // MD5 is the PDF key derivation under test.
	"crypto/rc4" //nolint:gosec // RC4 is the PDF cipher under test.
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// objectKey computes Algorithm 1 of ISO 32000-1, 7.6.2 by hand: the file key,
// three bytes of the object number, two of the generation, and "sAlT" for
// AES, hashed with MD5 and cut to the key length plus five, at most 16.
func objectKey(fileKey []byte, objNum, genNum int, salt bool) []byte {
	md := md5.New() //nolint:gosec // MD5 is the PDF key derivation under test.
	md.Write(fileKey)
	md.Write([]byte{byte(objNum), byte(objNum >> 8), byte(objNum >> 16), byte(genNum), byte(genNum >> 8)})
	if salt {
		md.Write([]byte("sAlT"))
	}
	return md.Sum(nil)[:min(len(fileKey)+5, 16)]
}

// rc4Under enciphers data with RC4 under key.
func rc4Under(t *testing.T, key, data []byte) []byte {
	t.Helper()
	c, err := rc4.NewCipher(key) //nolint:gosec // RC4 is the PDF cipher under test.
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out
}

// aesUnder enciphers data with AES-CBC under key, a zero IV and PKCS #7
// padding.
func aesUnder(t *testing.T, key, data []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - len(data)%aes.BlockSize
	padded := append(bytes.Clone(data), bytes.Repeat([]byte{byte(pad)}, pad)...)
	out := make([]byte, aes.BlockSize+len(padded))
	cipher.NewCBCEncrypter(block, out[:aes.BlockSize]).CryptBlocks(out[aes.BlockSize:], padded)
	return out
}

// TestHandler_DecryptsEachClassUnderItsOwnCryptFilter pins the method each
// string and stream decrypts with, against keys computed by hand: strings
// under /StrF, streams under /StmF, embedded files under /EFF, a stream's own
// Crypt filter first, and the metadata in the clear under /EncryptMetadata
// false (ISO 32000-1, 7.6.5, Tables 20 and 25). An absent /StmF or /StrF is
// Identity, and Encryptor writes what Handler reads.
func TestHandler_DecryptsEachClassUnderItsOwnCryptFilter(t *testing.T) {
	t.Parallel()
	fileKey := []byte("0123456789abcdef")
	plain := []byte("a string or a stream of object 7")
	rc4Data := rc4Under(t, objectKey(fileKey, 7, 0, false), plain)
	aesData := aesUnder(t, objectKey(fileKey, 7, 0, true), plain)

	h, err := NewHandler(ast.PdfDict{
		"Filter": ast.PdfName("Standard"), "V": ast.PdfInt(4), "R": ast.PdfInt(4),
		"CF": ast.PdfDict{
			"StdCF": ast.PdfDict{"CFM": ast.PdfName("AESV2")},
			"RC":    ast.PdfDict{"CFM": ast.PdfName("V2")},
			"Own":   ast.PdfDict{"CFM": ast.PdfName("None")},
		},
		"StmF": ast.PdfName("StdCF"), "StrF": ast.PdfName("RC"), "EFF": ast.PdfName("RC"),
		"EncryptMetadata": ast.PdfBool(false),
	}, ast.PdfDict{})
	if err != nil {
		t.Fatal(err)
	}
	h.EncryptionKey, h.Authenticated = fileKey, true

	if got, err := h.DecryptFunc(7, 0)(rc4Data); err != nil || !bytes.Equal(got, plain) {
		t.Errorf("a string under /StrF RC4 reads %q, %v", got, err)
	}
	crypt := func(name string) ast.PdfDict {
		return ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("Crypt"), ast.PdfName("FlateDecode")}, "DecodeParms": ast.PdfArray{ast.PdfDict{"Name": ast.PdfName(name)}, ast.PdfNull{}}}
	}
	for _, tc := range []struct {
		name string
		dict ast.PdfDict
		data []byte // nil for a stream stored in the clear
	}{
		{"a stream under /StmF AES-128", ast.PdfDict{}, aesData},
		{"an embedded file under /EFF RC4", ast.PdfDict{"Type": ast.PdfName("EmbeddedFile")}, rc4Data},
		{"metadata under /EncryptMetadata false", ast.PdfDict{"Type": ast.PdfName("Metadata")}, nil},
		{"a stream's own crypt filter", crypt("RC"), rc4Data},
		{"its own Identity crypt filter", crypt("Identity"), nil},
		{"its own /None crypt filter", crypt("Own"), nil},
		{"an embedded file's own crypt filter", ast.PdfDict{"Type": ast.PdfName("EmbeddedFile"), "Filter": ast.PdfName("Crypt"), "DecodeParms": ast.PdfDict{"Name": ast.PdfName("StdCF")}}, aesData},
	} {
		fn := h.StreamDecryptFunc(7, 0, tc.dict)
		if tc.data == nil {
			if fn != nil {
				t.Errorf("%s: decrypted, want stored in the clear", tc.name)
			}
			continue
		}
		if fn == nil {
			t.Errorf("%s: stored in the clear, want decrypted", tc.name)
			continue
		}
		if got, err := fn(bytes.Clone(tc.data)); err != nil || !bytes.Equal(got, plain) {
			t.Errorf("%s: reads %q, %v", tc.name, got, err)
		}
		enc := &Encryptor{handler: h, kept: true}
		out, err := enc.StreamEncryptFunc(7, 0, tc.dict)(plain)
		if err != nil {
			t.Fatal(err)
		}
		if back, err := fn(out); err != nil || !bytes.Equal(back, plain) {
			t.Errorf("%s: what Encryptor writes reads %q, %v", tc.name, back, err)
		}
	}

	absent, err := NewHandler(ast.PdfDict{"Filter": ast.PdfName("Standard"), "V": ast.PdfInt(4), "R": ast.PdfInt(4)}, ast.PdfDict{})
	if err != nil {
		t.Fatal(err)
	}
	if absent.StreamMethod(ast.PdfDict{}) != methodIdentity || absent.strMethod != methodIdentity {
		t.Errorf("absent /StmF and /StrF read %s and %s, want Identity", absent.StreamMethod(ast.PdfDict{}), absent.strMethod)
	}
}

// TestKeepEncryptor_RefusesWhatItCannotWriteBack pins the refusals of
// KeepEncryptor: a crypt filter method other than Identity, RC4 or AES, a
// handler other than the standard one, an entry still indirect, and a handler
// with no file key.
func TestKeepEncryptor_RefusesWhatItCannotWriteBack(t *testing.T) {
	t.Parallel()
	base := func() ast.PdfDict {
		return ast.PdfDict{"Filter": ast.PdfName("Standard"), "V": ast.PdfInt(4), "R": ast.PdfInt(4),
			"CF": ast.PdfDict{"StdCF": ast.PdfDict{"CFM": ast.PdfName("AESV2")}}, "StmF": ast.PdfName("StdCF"), "StrF": ast.PdfName("StdCF")}
	}
	handler := func(d ast.PdfDict, keyed bool) *Handler {
		h, err := NewHandler(d, ast.PdfDict{})
		if err != nil {
			t.Fatal(err)
		}
		if keyed {
			h.EncryptionKey, h.Authenticated = []byte("0123456789abcdef"), true
		}
		return h
	}
	if _, dict, err := KeepEncryptor(handler(base(), true)); err != nil || dict["StmF"] != ast.PdfName("StdCF") {
		t.Fatalf("KeepEncryptor = %v, %v", dict, err)
	}
	none := base()
	none["CF"].(ast.PdfDict)["X"] = ast.PdfDict{"CFM": ast.PdfName("None")}
	other := base()
	other["Filter"] = ast.PdfName("Adobe.PubSec")
	indirect := base()
	indirect["Recipients"] = ast.PdfIndirectRef{ObjectNum: 9}
	for name, h := range map[string]*Handler{
		"/None": handler(none, true), "another handler": handler(other, true),
		"an indirect entry": handler(indirect, true), "no file key": handler(base(), false),
	} {
		if _, _, err := KeepEncryptor(h); !errors.Is(err, ErrUnsupportedEncryption) {
			t.Errorf("%s: %v, want ErrUnsupportedEncryption", name, err)
		}
	}
}
