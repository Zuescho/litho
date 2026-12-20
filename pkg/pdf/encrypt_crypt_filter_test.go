package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// cryptFilterPDF builds a one-page document whose XMP packet sits under
// /Filter [/Crypt] and whose content stream under /Filter [/Crypt
// /FlateDecode]: two Identity crypt filters (ISO 32000-1, 7.4.10, Table 14),
// the way a source encrypted under /EncryptMetadata false keeps its metadata
// readable.
func cryptFilterPDF(t *testing.T, xmp, text string) []byte {
	t.Helper()
	var flate bytes.Buffer
	zw := zlib.NewWriter(&flate)
	fmt.Fprintf(zw, "BT /F1 12 Tf 72 700 Td (%s) Tj ET", text)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /Metadata 6 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Filter [/Crypt /FlateDecode] /DecodeParms [null null] /Length %d >>\nstream\n%s\nendstream", flate.Len(), flate.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Type /Metadata /Subtype /XML /Filter [/Crypt] /Length %d >>\nstream\n%s\nendstream", len(xmp), xmp),
	})
}

// TestEncrypt_StreamUnderACryptFilterReadsBack pins that a stream whose
// dictionary names the Crypt filter reads back as it was once the document is
// encrypted. A Crypt filter overrides the document's default for its stream,
// and one with no /Name is Identity (ISO 32000-1, 7.6.5 and 7.4.10): the
// writer kept it while encrypting the data with the default filter, so every
// reader following the standard, litho's included, took the IV and the
// ciphertext for the XMP packet and the page content.
func TestEncrypt_StreamUnderACryptFilterReadsBack(t *testing.T) {
	t.Parallel()

	const (
		xmp  = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/><?xpacket end="w"?>`
		text = "behind a crypt filter"
	)
	src := cryptFilterPDF(t, xmp, text)
	for name, alg := range map[string]models.EncryptAlgorithm{
		"RC4-128": models.EncryptRC4_128, "AES-128": models.EncryptAES128, "AES-256": models.EncryptAES256,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			r, err := Open(ctx, bytes.NewReader(src), int64(len(src)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			var out bytes.Buffer
			if err := NewWriter(r).WriteTo(ctx, &out, WithFullRewrite(), WithEncryption(models.EncryptConfig{
				UserPassword: "u", OwnerPassword: "o", Algorithm: alg, Permissions: -1,
			})); err != nil {
				t.Fatalf("WriteTo: %v", err)
			}

			enc, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()), WithPassword("u"))
			if err != nil {
				t.Fatalf("reopening the output: %v", err)
			}
			defer enc.Close()
			openXMP, err := enc.XMPMetadata(ctx)
			if err != nil || openXMP == nil {
				t.Fatalf("XMPMetadata = %v, %v; want the packet", openXMP != nil, err)
			}
			rc, err := openXMP(ctx)
			if err != nil {
				t.Fatalf("opening the XMP packet: %v", err)
			}
			got, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatalf("reading the XMP packet: %v", err)
			}
			if string(got) != xmp {
				t.Errorf("XMP packet = %q, want %q", got, xmp)
			}
			pageText, err := enc.ExtractAllText(ctx)
			if err != nil {
				t.Fatalf("ExtractAllText: %v", err)
			}
			if !strings.Contains(pageText, text) {
				t.Errorf("page text = %q, want it to hold %q", pageText, text)
			}
		})
	}
}
