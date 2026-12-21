package pdf

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"image"
	"image/color"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/models"
)

// signatureValuePDF builds a two-page document whose first page presents one
// signature field, "group.approval", drawing "Signed by Jane". The field holds
// value, stated on its parent when inherited is set, and perms is the catalog's
// /Perms, "" for none.
func signatureValuePDF(value, perms string, inherited bool) []byte {
	const ap = "BT /Helv 10 Tf 5 20 Td (Signed by Jane) Tj ET"
	catalog := "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [5 0 R] /SigFlags 3 >> "
	if perms != "" {
		catalog += "/Perms " + perms + " "
	}
	own, parent := "", ""
	switch {
	case value == "":
	case inherited:
		parent = " /V " + value
	default:
		own = " /V " + value
	}
	return buildPDF([]string{
		catalog + ">>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [6 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /T (group) /FT /Sig /Kids [6 0 R]" + parent + " >>",
		"<< /Type /Annot /Subtype /Widget /T (approval) /Parent 5 0 R /Rect [50 700 250 750] /F 4 /P 3 0 R /AP << /N 7 0 R >>" + own + " >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 200 50] /Resources << /Font << /Helv 8 0 R >> >> /Length " +
			strconv.Itoa(len(ap)) + " >>\nstream\n" + ap + "\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	})
}

// Signature dictionaries of the shapes a file holds.
const (
	placeholderZeros   = "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 /********** /********** /**********] /Contents <0000000000000000> >>"
	placeholderNoValue = "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 0 0 0] >>"
	damagedCMS         = "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 0 0 0] /Contents <30820001FFFF> >>"
	unknownFilter      = "<< /Type /Sig /Filter /Acme.Sign /SubFilter /acme.v1 /Contents <41434D45> >>"
	preparedToSign     = "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 10 20 10] /Contents <0000000000000000> >>"
)

// TestSignaturePlaceholder_GuardAndListing pins that a placeholder never signed
// is no signature to the refusal to drop one and to the choice of an
// incremental update, and that anything that may be a signature is one to
// both. The listing takes every signature dictionary a field holds, the
// placeholder included, and leaves out the signature only /Perms names.
func TestSignaturePlaceholder_GuardAndListing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		value, perms string
		inherited    bool
		want         bool
	}{
		"zeros":                       {value: placeholderZeros},
		"zeros the field inherits":    {value: placeholderZeros, inherited: true},
		"no /Contents":                {value: placeholderNoValue},
		"an empty /UR3":               {perms: "<< /UR3 " + placeholderZeros + " >>"},
		"a /UR3 with no /Contents":    {perms: "<< /UR3 " + placeholderNoValue + " >>"},
		"a damaged CMS object":        {value: damagedCMS, want: true},
		"a CMS the field inherits":    {value: damagedCMS, inherited: true, want: true},
		"an unknown filter":           {value: unknownFilter, want: true},
		"zeros prepared to be signed": {value: preparedToSign, want: true},
		"a /UR3 holding a signature":  {perms: "<< /UR3 " + damagedCMS + " >>", want: true},
		"a placeholder beside a /UR3": {value: placeholderZeros, perms: "<< /UR3 " + damagedCMS + " >>", want: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			src := openDeclaration(t, signatureValuePDF(tc.value, tc.perms, tc.inherited), false)
			defer src.Close()

			if got := mutations.HasSignedSignatures(ctx, src.doc); got != tc.want {
				t.Errorf("HasSignedSignatures = %v, want %v", got, tc.want)
			}
			listed, err := src.ExtractSignatures(ctx)
			if err != nil {
				t.Fatalf("ExtractSignatures: %v", err)
			}
			has, err := src.HasSignatures(ctx)
			if err != nil {
				t.Fatalf("HasSignatures: %v", err)
			}
			if want := tc.value != ""; has != want || (len(listed) == 1) != want {
				t.Errorf("HasSignatures = %v, ExtractSignatures lists %d; want listed = %v", has, len(listed), want)
			}

			for op, write := range map[string]func(dst *bytes.Buffer) error{
				"rewrite": func(dst *bytes.Buffer) error {
					w := NewWriter(src)
					defer w.Close()
					return w.WriteTo(ctx, dst, WithFullRewrite())
				},
				"split":   func(dst *bytes.Buffer) error { return Split(ctx, src, []int{1}, dst) },
				"compose": func(dst *bytes.Buffer) error { return Compose(ctx, 612, 792, []Placement{{Source: src}}, dst) },
				"merge":   func(dst *bytes.Buffer) error { return Merge(ctx, []*Reader{src, src}, dst) },
			} {
				var out bytes.Buffer
				err := write(&out)
				if tc.want != errors.Is(err, ErrSignaturesDropped) || (!tc.want && err != nil) {
					t.Errorf("%s: err = %v, want refused = %v", op, err, tc.want)
				}
			}
		})
	}
}

// TestErrSignaturesDropped_NamesTheUsageRights pins that the refusal says when a
// signature is the usage rights one, which no field shows and no person made.
func TestErrSignaturesDropped_NamesTheUsageRights(t *testing.T) {
	t.Parallel()
	const usageRights = "a usage rights signature (catalog /Perms /UR3), which enables viewer features and is not a person's"
	for name, tc := range map[string]struct{ value, perms, want string }{
		"a field's":         {damagedCMS, "", "1 signature(s); pass"},
		"the usage rights":  {"", "<< /UR3 " + damagedCMS + " >>", "1 signature(s), " + usageRights + "; pass"},
		"one of each":       {damagedCMS, "<< /UR3 " + damagedCMS + " >>", "2 signature(s), one of them " + usageRights + "; pass"},
		"a certification's": {"", "<< /DocMDP " + damagedCMS + " >>", "1 signature(s); pass"},
	} {
		src := openDeclaration(t, signatureValuePDF(tc.value, tc.perms, false), false)
		err := Split(t.Context(), src, []int{1}, &bytes.Buffer{})
		if !errors.Is(err, ErrSignaturesDropped) || !strings.Contains(err.Error(), ": "+tc.want+" WithSignatureRemoval") {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
		_ = src.Close()
	}
}

// TestSignaturePlaceholder_BlankedSignatureStaysListed pins that zeroing a
// signature does not take it out of the listing: its /Contents zeroed, or its
// /ByteRange too, it is still listed, and verification reports it invalid with
// a reason, so "every listed signature is valid" stays false.
func TestSignaturePlaceholder_BlankedSignatureStaysListed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pki := newTestPKI(t, key)
	signer, err := NewSigner(pki.leaf, pki.leafKey)
	if err != nil {
		t.Fatal(err)
	}
	signed := signWith(t, writerTestPDF(), signer)
	verifyOne(t, signed, pki, 1)

	// Both edits keep every byte offset, as an editor with no reason to
	// rewrite the file would.
	zeroDigits := func(data []byte, re string) []byte {
		t.Helper()
		at := regexp.MustCompile(re).FindSubmatchIndex(data)
		if at == nil {
			t.Fatalf("%s matches nothing in the signed file", re)
		}
		out := bytes.Clone(data)
		for i := at[2]; i < at[3]; i++ {
			if out[i] != ' ' {
				out[i] = '0'
			}
		}
		return out
	}
	noContents := zeroDigits(signed, `/Contents <([0-9A-Fa-f]+)>`)
	for name, data := range map[string][]byte{
		"/Contents":                noContents,
		"/Contents and /ByteRange": zeroDigits(noContents, `/ByteRange \[([0-9 ]+)\]`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := openDeclaration(t, data, false)
			defer r.Close()
			has, err := r.HasSignatures(ctx)
			if err != nil || !has {
				t.Errorf("HasSignatures = %v, %v; want the blanked signature", has, err)
			}
			listed, err := r.ExtractSignatures(ctx)
			if err != nil || len(listed) != 1 {
				t.Errorf("ExtractSignatures lists %d, %v; want the blanked signature", len(listed), err)
			}
			results, err := r.VerifySignatures(ctx, pki.roots())
			if err != nil {
				t.Fatalf("VerifySignatures: %v", err)
			}
			if len(results) != 1 || results[0].HashValid || results[0].CertChainValid || results[0].ErrorMessage == "" {
				t.Errorf("VerifySignatures = %+v, want one signature, invalid with a reason", results)
			}
		})
	}
}

// TestSignaturePlaceholder_AppearanceStays pins that a write that moves the
// bytes of a file leaves a placeholder's field in the form and its widget,
// appearance included, on the page, whether or not the write drops a signature
// beside it.
func TestSignaturePlaceholder_AppearanceStays(t *testing.T) {
	t.Parallel()
	src := func(t *testing.T, perms string) *Reader {
		t.Helper()
		r := openDeclaration(t, signatureValuePDF(placeholderZeros, perms, false), false)
		t.Cleanup(func() { _ = r.Close() })
		return r
	}
	for name, write := range map[string]func(t *testing.T, r *Reader, dst *bytes.Buffer) error{
		"rewrite": func(t *testing.T, r *Reader, dst *bytes.Buffer) error {
			t.Helper()
			w := NewWriter(r)
			defer w.Close()
			return w.WriteTo(t.Context(), dst, WithFullRewrite(), WithSignatureRemoval())
		},
		"split": func(t *testing.T, r *Reader, dst *bytes.Buffer) error {
			t.Helper()
			return Split(t.Context(), r, []int{1}, dst, WithSignatureRemoval())
		},
		"merge": func(t *testing.T, r *Reader, dst *bytes.Buffer) error {
			t.Helper()
			return Merge(t.Context(), []*Reader{r}, dst, WithSignatureRemoval())
		},
		"insert": func(t *testing.T, r *Reader, dst *bytes.Buffer) error {
			t.Helper()
			blank := openDeclaration(t, buildPDF([]string{
				"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
			}), false)
			defer blank.Close()
			w := NewWriter(blank)
			defer w.Close()
			if err := w.InsertPages(0, r, 1); err != nil {
				return err
			}
			return w.WriteTo(t.Context(), dst, WithSignatureRemoval())
		},
	} {
		for beside, perms := range map[string]string{"alone": "", "beside a signature": "<< /UR3 " + damagedCMS + " >>"} {
			t.Run(name+", "+beside, func(t *testing.T) {
				t.Parallel()
				var buf bytes.Buffer
				if err := write(t, src(t, perms), &buf); err != nil {
					t.Fatalf("write: %v", err)
				}
				out := openDeclaration(t, buf.Bytes(), false)
				defer out.Close()
				fields, err := out.FormFields(t.Context())
				if err != nil {
					t.Fatalf("FormFields: %v", err)
				}
				if len(fields) != 1 || fields[0].Name != "group.approval" || fields[0].Type != models.FormFieldSignature {
					t.Errorf("FormFields = %+v, want the signature field group.approval", fields)
				}
				samePage(t, src(t, perms), out)
			})
		}
	}
}

// samePage fails the test when page 1 of got does not draw as page 1 of want,
// or when that draws nothing.
func samePage(t *testing.T, want, got *Reader) {
	t.Helper()
	var pages [2]image.Image
	for i, r := range []*Reader{want, got} {
		page, err := r.RenderPage(t.Context(), 1)
		if err != nil {
			t.Fatalf("RenderPage: %v", err)
		}
		pages[i] = page
	}
	bounds := pages[0].Bounds()
	if bounds != pages[1].Bounds() {
		t.Fatalf("the page measures %v, want %v", pages[1].Bounds(), bounds)
	}
	inked, moved := 0, 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			before := color.GrayModel.Convert(pages[0].At(x, y))
			if before != (color.Gray{Y: 255}) {
				inked++
			}
			if before != color.GrayModel.Convert(pages[1].At(x, y)) {
				moved++
			}
		}
	}
	if inked == 0 || moved != 0 {
		t.Errorf("%d pixels differ of a page that inks %d, want the page as it was", moved, inked)
	}
}
