package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/aes"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/cryptotest"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/crypto"
	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/models"
)

// keptView is what a reader reads of a document: what an edit written under
// the source's encryption must leave as the same edit of a decrypted copy
// leaves it.
type keptView struct {
	texts  []string
	fields map[string]string
	files  map[string]string
	title  string
}

// openWith opens data with password pw, none when pw is empty.
func openWith(t *testing.T, data []byte, pw string) *Reader {
	t.Helper()
	var opts []OpenOption
	if pw != "" {
		opts = append(opts, WithPassword(pw))
	}
	return openColorPDF(t, data, opts...)
}

// readView reads data, opened with pw, as [keptView] describes it.
func readView(t *testing.T, data []byte, pw string) keptView {
	t.Helper()
	ctx := context.Background()
	r := openWith(t, data, pw)
	n, err := r.PageCount(ctx)
	if err != nil {
		t.Fatalf("PageCount: %v", err)
	}
	v := keptView{fields: map[string]string{}, files: map[string]string{}}
	for page := 1; page <= n; page++ {
		text, err := r.ExtractText(ctx, page)
		if err != nil && !errors.Is(err, ErrRequiresOCR) {
			t.Fatalf("ExtractText(%d): %v", page, err)
		}
		v.texts = append(v.texts, text)
	}
	fields, err := r.FormFields(ctx)
	if err != nil {
		t.Fatalf("FormFields: %v", err)
	}
	for _, f := range fields {
		v.fields[f.Name] = f.Value
	}
	files, err := r.EmbeddedFiles(ctx)
	if err != nil {
		t.Fatalf("EmbeddedFiles: %v", err)
	}
	for _, f := range files {
		rc, err := f.Open(ctx)
		if err != nil {
			t.Fatalf("opening %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("reading %s: %v", f.Name, err)
		}
		v.files[f.Name] = string(data)
	}
	meta, err := r.Metadata(ctx)
	if err != nil && !errors.Is(err, ErrNoMetadata) {
		t.Fatalf("Metadata: %v", err)
	}
	v.title = meta["Title"]
	return v
}

// equal reports whether v and o read the same.
func (v keptView) equal(o keptView) bool {
	return slices.Equal(v.texts, o.texts) && maps.Equal(v.fields, o.fields) &&
		maps.Equal(v.files, o.files) && v.title == o.title
}

// assertKeepsEncryption checks that out is encrypted as src is: the same
// security handler parameters (/Encrypt entries and first /ID) and file key,
// opening with password pw and, when src needs a password, refusing a wrong
// one and refusing to open without one.
func assertKeepsEncryption(t *testing.T, src, out []byte, pw string) {
	t.Helper()
	if opensWithoutAPassword(t, out) != opensWithoutAPassword(t, src) {
		t.Fatalf("the output opens without a password: %v, the source: %v", opensWithoutAPassword(t, out), opensWithoutAPassword(t, src))
	}
	s, o := openWith(t, src, pw), openWith(t, out, pw)
	if !o.IsEncrypted() {
		t.Fatal("the output is not encrypted")
	}
	if !s.doc.Crypto.SameParameters(o.doc.Crypto) {
		t.Errorf("the output's security handler differs from the source's: V %d R %d P %d, want V %d R %d P %d",
			o.doc.Crypto.V, o.doc.Crypto.R, o.doc.Crypto.PermissionFlags(), s.doc.Crypto.V, s.doc.Crypto.R, s.doc.Crypto.PermissionFlags())
	}
	if !bytes.Equal(s.doc.Crypto.EncryptionKey, o.doc.Crypto.EncryptionKey) {
		t.Error("the output's file key differs from the source's")
	}
	if o.Permissions() != s.Permissions() {
		t.Errorf("Permissions = %+v, want %+v", o.Permissions(), s.Permissions())
	}
	if !opensWithoutAPassword(t, src) {
		if _, err := Open(context.Background(), bytes.NewReader(out), int64(len(out)), WithPassword(pw+"-wrong")); !errors.Is(err, ErrInvalidPassword) {
			t.Errorf("a wrong password opens the output: %v", err)
		}
	}
}

// keepEdit is one edit the matrix applies to an encrypted source and to its
// decrypted copy.
type keepEdit struct {
	name string
	// form selects formPDF as the plain document, threePagePDF otherwise.
	form bool
	// write writes the edit of r to the output, with opts.
	write func(t *testing.T, r *Reader, opts ...WriteOption) []byte
}

// keptWriterEdit returns the write of a [Writer] edit.
func keptWriterEdit(edit func(w *Writer) error, opts ...WriteOption) func(t *testing.T, r *Reader, more ...WriteOption) []byte {
	return func(t *testing.T, r *Reader, more ...WriteOption) []byte {
		t.Helper()
		w := NewWriter(r)
		t.Cleanup(func() { _ = w.Close() })
		if err := edit(w); err != nil {
			t.Fatalf("edit: %v", err)
		}
		return writeAll(t, w, append(slices.Clone(opts), more...)...)
	}
}

var keepEdits = []keepEdit{
	{"SetMetadata", false, keptWriterEdit(func(w *Writer) error { w.SetMetadata(models.Metadata{Title: "Kept"}); return nil })},
	{"SetFormField", true, keptWriterEdit(func(w *Writer) error { w.SetFormField("name", "Jane"); return nil })},
	{"AddAttachment", false, keptWriterEdit(func(w *Writer) error { w.AddAttachment("a.csv", []byte("a,b\n1,2\n"), "text/csv"); return nil })},
	{"RotatePages", false, keptWriterEdit(func(w *Writer) error { return w.RotatePages(90, 2) })},
	{"DeletePages", false, keptWriterEdit(func(w *Writer) error { return w.DeletePages(1) })},
	{"StampText", false, keptWriterEdit(func(w *Writer) error { return w.StampText(TextStamp{Text: "DRAFT"}) })},
	{"FlattenForm", true, keptWriterEdit(func(w *Writer) error { w.FlattenForm(); return nil })},
	{"Compaction", false, keptWriterEdit(func(*Writer) error { return nil }, WithFullRewrite(), WithObjectStreams(), WithDedup(), WithStreamCompression())},
	{"Split", false, func(t *testing.T, r *Reader, opts ...WriteOption) []byte {
		t.Helper()
		var out bytes.Buffer
		if err := Split(context.Background(), r, []int{3, 1}, &out, opts...); err != nil {
			t.Fatalf("Split: %v", err)
		}
		return out.Bytes()
	}},
}

// keepHandlers are the four standard security handlers litho writes.
var keepHandlers = []struct {
	name string
	alg  models.EncryptAlgorithm
}{
	{"RC4-40", models.EncryptRC4_40}, {"RC4-128", models.EncryptRC4_128},
	{"AES-128", models.EncryptAES128}, {"AES-256", models.EncryptAES256},
}

// keepPasswords are an owner password alone, which opens with the empty user
// password under restricted permissions, and a user password.
var keepPasswords = []struct {
	name string
	cfg  func(models.EncryptAlgorithm) models.EncryptConfig
	open string
}{
	{"owner only", func(alg models.EncryptAlgorithm) models.EncryptConfig {
		return models.EncryptConfig{OwnerPassword: "owner", Algorithm: alg, Permissions: models.Permissions{Print: true, FillForms: true}.Mask()}
	}, ""},
	{"user password", func(alg models.EncryptAlgorithm) models.EncryptConfig {
		return models.EncryptConfig{UserPassword: "user", OwnerPassword: "owner", Algorithm: alg, Permissions: -1}
	}, "user"},
}

// encryptWith writes plain encrypted under cfg.
func encryptWith(t *testing.T, plain []byte, cfg models.EncryptConfig) []byte {
	t.Helper()
	w := NewWriter(openColorPDF(t, plain))
	t.Cleanup(func() { _ = w.Close() })
	return writeAll(t, w, WithEncryption(cfg))
}

// TestWriter_KeepsTheSourceEncryptionUnderEveryHandler pins the rule every
// edit of an encrypted source follows: the output is encrypted under the
// source's own handler, RC4 40 and 128 bits, AES-128 and AES-256 alike,
// opened by an owner password alone or by a user password. It opens with the
// same password, refuses a wrong one, carries the same /P, and reads the same
// text, form values, attachments and metadata as the same edit of a decrypted
// copy.
func TestWriter_KeepsTheSourceEncryptionUnderEveryHandler(t *testing.T) {
	t.Parallel()
	for _, h := range keepHandlers {
		for _, pw := range keepPasswords {
			t.Run(h.name+"/"+pw.name, func(t *testing.T) {
				t.Parallel()
				cfg := pw.cfg(h.alg)
				sources := map[bool][]byte{false: encryptWith(t, threePagePDF(), cfg), true: encryptWith(t, formPDF(), cfg)}
				clear := map[bool][]byte{}
				for form, src := range sources {
					w := NewWriter(openWith(t, src, pw.open))
					w.RemoveEncryption()
					clear[form] = writeAll(t, w)
					_ = w.Close()
				}
				for _, e := range keepEdits {
					out := e.write(t, openWith(t, sources[e.form], pw.open))
					assertKeepsEncryption(t, sources[e.form], out, pw.open)
					ref := e.write(t, openWith(t, clear[e.form], ""))
					if got, want := readView(t, out, pw.open), readView(t, ref, ""); !got.equal(want) {
						t.Errorf("%s: the kept output reads %+v, the decrypted copy's edit %+v", e.name, got, want)
					}
				}
			})
		}
	}
}

// TestWriter_RemovalAndNewEncryptionReplaceTheKeptOne pins the two ways out
// of the rule: [Writer.RemoveEncryption] and [WithEncryptionRemoval] write in
// the clear, and [WithEncryption] writes under the caller's new handler.
func TestWriter_RemovalAndNewEncryptionReplaceTheKeptOne(t *testing.T) {
	t.Parallel()
	src := encryptWith(t, threePagePDF(), models.EncryptConfig{UserPassword: "user", Algorithm: models.EncryptAES128, Permissions: -1})
	edit := func(w *Writer) error { w.SetMetadata(models.Metadata{Title: "T"}); return nil }

	w := NewWriter(openWith(t, src, "user"))
	w.RemoveEncryption()
	if !opensWithoutAPassword(t, writeAll(t, w)) {
		t.Error("RemoveEncryption wrote an encrypted output")
	}
	_ = w.Close()
	if out := keptWriterEdit(edit, WithEncryptionRemoval())(t, openWith(t, src, "user")); !opensWithoutAPassword(t, out) {
		t.Error("WithEncryptionRemoval wrote an encrypted output")
	}
	var split bytes.Buffer
	if err := Split(context.Background(), openWith(t, src, "user"), []int{1}, &split, WithEncryptionRemoval()); err != nil || !opensWithoutAPassword(t, split.Bytes()) {
		t.Errorf("Split with WithEncryptionRemoval: %v, opens without a password: %v", err, opensWithoutAPassword(t, split.Bytes()))
	}
	out := keptWriterEdit(edit, WithEncryption(models.EncryptConfig{UserPassword: "new", Algorithm: models.EncryptAES256, Permissions: -1}))(t, openWith(t, src, "user"))
	r := openWith(t, out, "new")
	if r.doc.Crypto.V != 5 {
		t.Errorf("WithEncryption wrote /V %d, want 5", r.doc.Crypto.V)
	}
	// WithEncryption overrides WithEncryptionRemoval.
	out = keptWriterEdit(edit, WithEncryptionRemoval(), WithEncryption(models.EncryptConfig{UserPassword: "new", Algorithm: models.EncryptRC4_128, Permissions: -1}))(t, openWith(t, src, "user"))
	if opensWithoutAPassword(t, out) {
		t.Error("WithEncryption beside WithEncryptionRemoval wrote in the clear")
	}
}

// TestMergeAndCompose_RefuseToDropAnEncryption pins that an output of several
// sources, which cannot keep each source's key, refuses an encrypted source
// unless the caller gives WithEncryption or WithEncryptionRemoval, and writes
// nothing then. One encrypted source alone counts.
func TestMergeAndCompose_RefuseToDropAnEncryption(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src := encryptWith(t, threePagePDF(), models.EncryptConfig{UserPassword: "user", Algorithm: models.EncryptAES128, Permissions: -1})
	enc, plain := openWith(t, src, "user"), openColorPDF(t, untaggedHeadingPDF())
	merge := func(opts ...WriteOption) ([]byte, error) {
		var out bytes.Buffer
		err := Merge(ctx, []*Reader{plain, enc}, &out, opts...)
		return out.Bytes(), err
	}
	compose := func(opts ...WriteOption) ([]byte, error) {
		var out bytes.Buffer
		err := Compose(ctx, 612, 792, []Placement{{Source: enc, Page: 1}}, &out, opts...)
		return out.Bytes(), err
	}
	single := func(opts ...WriteOption) ([]byte, error) {
		var out bytes.Buffer
		err := Merge(ctx, []*Reader{enc}, &out, opts...)
		return out.Bytes(), err
	}
	for name, op := range map[string]func(...WriteOption) ([]byte, error){"Merge": merge, "Compose": compose, "Merge of one": single} {
		out, err := op()
		if !errors.Is(err, ErrEncryptionDropped) || len(out) != 0 || !IsInvalidInput(err) {
			t.Errorf("%s: %v, %d bytes; want ErrEncryptionDropped and nothing written", name, err, len(out))
		}
		if out, err := op(WithEncryptionRemoval()); err != nil || !opensWithoutAPassword(t, out) {
			t.Errorf("%s with WithEncryptionRemoval: %v", name, err)
		}
		out, err = op(WithEncryption(models.EncryptConfig{UserPassword: "new", Algorithm: models.EncryptAES256, Permissions: -1}))
		if err != nil || opensWithoutAPassword(t, out) {
			t.Errorf("%s with WithEncryption: %v", name, err)
		}
	}
}

// craftEncrypted writes a one-page document encrypted under the dictionary
// [crypto.NewEncryptor] builds for cfg, changed by edit, the way a producer
// with crypt filters litho does not write itself encrypts it: the page text
// "Hello kept", the document title "Kept title", an XMP packet holding
// "kept-xmp-marker", and an attachment a.txt holding "attached bytes". The
// key of each handler here does not depend on what edit changes. When the
// dictionary edit leaves defines a crypt filter named Content, the page's
// content stream names it, under /Filter [/Crypt /FlateDecode] and aligned
// /DecodeParms (ISO 32000-1, 7.4.10).
//
// written, when given, changes the dictionary the file carries after the
// objects are encrypted: for an entry no object's encryption reads.
func craftEncrypted(t *testing.T, cfg models.EncryptConfig, edit func(ast.PdfDict), written ...func(ast.PdfDict)) []byte {
	t.Helper()
	ctx := context.Background()
	id := []byte("0123456789abcdef")
	_, dict, err := crypto.NewEncryptor(cfg, id)
	if err != nil {
		t.Fatal(err)
	}
	edit(dict)
	trailerID := ast.PdfArray{ast.PdfString(id), ast.PdfString(id)}
	h, err := crypto.NewHandler(dict, ast.PdfDict{"ID": trailerID})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Authenticate(cfg.UserPassword); err != nil {
		t.Fatal(err)
	}
	if meta, ok := dict["EncryptMetadata"].(ast.PdfBool); ok && !bool(meta) && h.V == 5 {
		// /Perms repeats the flag in its ninth byte (ISO 32000-2, 7.6.4.4.9,
		// Algorithm 8, step f): set it to 'F' to match.
		block, err := aes.NewCipher(h.EncryptionKey)
		if err != nil {
			t.Fatal(err)
		}
		perms := []byte(dict["Perms"].(ast.PdfString))
		block.Decrypt(perms, perms)
		perms[8] = 'F'
		block.Encrypt(perms, perms)
		dict["Perms"] = ast.PdfString(perms)
	}
	enc, encDict, err := crypto.KeepEncryptor(h)
	if err != nil {
		t.Fatal(err)
	}
	ref := func(n int) ast.PdfIndirectRef { return ast.PdfIndirectRef{ObjectNum: n} }
	objs := []ast.PdfObject{
		ast.PdfDict{"Type": ast.PdfName("Catalog"), "Pages": ref(2), "Metadata": ref(7),
			"Names": ast.PdfDict{"EmbeddedFiles": ast.PdfDict{"Names": ast.PdfArray{ast.PdfString("a.txt"), ref(8)}}}},
		ast.PdfDict{"Type": ast.PdfName("Pages"), "Kids": ast.PdfArray{ref(3)}, "Count": ast.PdfInt(1)},
		ast.PdfDict{"Type": ast.PdfName("Page"), "Parent": ref(2), "MediaBox": ast.PdfArray{ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(612), ast.PdfInt(792)},
			"Resources": ast.PdfDict{"Font": ast.PdfDict{"F1": ast.PdfDict{"Type": ast.PdfName("Font"), "Subtype": ast.PdfName("Type1"), "BaseFont": ast.PdfName("Helvetica")}}},
			"Contents":  ref(4), "Annots": ast.PdfArray{ref(5)}},
		contentStream(t, dict),
		ast.PdfDict{"Type": ast.PdfName("Annot"), "Subtype": ast.PdfName("Text"), "Rect": ast.PdfArray{ast.PdfInt(10), ast.PdfInt(10), ast.PdfInt(30), ast.PdfInt(30)}, "Contents": ast.PdfString("a secret note")},
		ast.PdfDict{"Title": ast.PdfString("Kept title")},
		ast.NewStream(ast.PdfDict{"Type": ast.PdfName("Metadata"), "Subtype": ast.PdfName("XML")},
			[]byte(`<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><!-- kept-xmp-marker --></x:xmpmeta><?xpacket end="w"?>`)),
		ast.PdfDict{"Type": ast.PdfName("Filespec"), "F": ast.PdfString("a.txt"), "UF": ast.PdfString("a.txt"), "EF": ast.PdfDict{"F": ref(9)}},
		ast.NewStream(ast.PdfDict{"Type": ast.PdfName("EmbeddedFile")}, []byte("attached bytes")),
	}
	alloc := writer.NewObjAllocator(len(objs))
	for i, o := range objs {
		alloc.AllocAt(i+1, o)
	}
	if err := mutations.EncryptPendingObjects(ctx, alloc, enc); err != nil {
		t.Fatal(err)
	}
	trailer := ast.PdfDict{"Root": ref(1), "Info": ref(6), "ID": trailerID}
	for _, w := range written {
		w(encDict)
	}
	trailer["Encrypt"] = alloc.Alloc(encDict)
	var out bytes.Buffer
	if err := writer.WriteRewrite(ctx, &out, writer.RewriteConfig{Version: "1.7", Allocator: alloc, Trailer: trailer}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// contentStream returns the page content of [craftEncrypted], under the
// crypt filter Content when the encryption dictionary dict defines one.
func contentStream(t *testing.T, dict ast.PdfDict) ast.PdfStream {
	t.Helper()
	text := []byte("BT /F1 12 Tf 72 700 Td (Hello kept) Tj ET")
	if cf, _ := dict["CF"].(ast.PdfDict); cf["Content"] == nil {
		return ast.NewStream(ast.PdfDict{}, text)
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	if _, err := zw.Write(text); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return ast.NewStream(ast.PdfDict{
		"Filter":      ast.PdfArray{ast.PdfName("Crypt"), ast.PdfName("FlateDecode")},
		"DecodeParms": ast.PdfArray{ast.PdfDict{"Type": ast.PdfName("CryptFilterDecodeParms"), "Name": ast.PdfName("Content")}, ast.PdfNull{}},
	}, z.Bytes())
}

// contentFilters returns the /Filter and /DecodeParms of the first page's
// content stream of data, opened with password pw.
func contentFilters(t *testing.T, data []byte, pw string) (ast.PdfObject, ast.PdfObject) {
	t.Helper()
	ctx := context.Background()
	r := openWith(t, data, pw)
	pages, err := r.resolvePages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := pages[0].Dict["Contents"].(ast.PdfIndirectRef)
	obj, err := r.doc.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := obj.(ast.PdfStream)
	if !ok {
		t.Fatalf("the page content is %T", obj)
	}
	return s.Dict["Filter"], s.Dict["DecodeParms"]
}

// craftedView reads what [craftEncrypted] put in data: the page text, the
// title, the annotation's text, the XMP packet and the attachment.
func craftedView(t *testing.T, data []byte, pw string) string {
	t.Helper()
	ctx := context.Background()
	r := openWith(t, data, pw)
	v := readView(t, data, pw)
	annots, err := r.ExtractAnnotations(ctx, 1)
	if err != nil || len(annots) != 1 {
		t.Fatalf("ExtractAnnotations: %v, %d", err, len(annots))
	}
	open, err := r.XMPMetadata(ctx)
	if err != nil || open == nil {
		t.Fatalf("XMPMetadata: %v", err)
	}
	rc, err := open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	xmp, _ := io.ReadAll(rc)
	_ = rc.Close()
	return fmt.Sprintf("%q %q %q %t %v", strings.TrimSpace(v.texts[0]), v.title, annots[0].Contents, bytes.Contains(xmp, []byte("kept-xmp-marker")), v.files)
}

// TestWriter_KeepsEachCryptFilterOfTheSource pins the reader and the writer
// on crypt filters litho does not write itself: strings under an RC4 /StrF
// beside AES-128 streams, attachments under their own /EFF, and the metadata
// stream left in the clear under /EncryptMetadata false (ISO 32000-1, 7.6.5,
// Table 20). The source reads whole, and an edit of it writes each class back
// under its own method, which reads the same.
func TestWriter_KeepsEachCryptFilterOfTheSource(t *testing.T) {
	t.Parallel()
	want := `"Hello kept" "Kept title" "a secret note" true map[a.txt:attached bytes]`
	for _, tc := range []struct {
		name string
		cfg  models.EncryptConfig
		edit func(ast.PdfDict)
		// clearXMP is true when the XMP packet is stored in the clear.
		clearXMP bool
	}{
		{"StrF and EFF differ from StmF", models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES128, Permissions: -1}, func(d ast.PdfDict) {
			cf := d["CF"].(ast.PdfDict)
			cf["StrRC4"] = ast.PdfDict{"CFM": ast.PdfName("V2"), "Length": ast.PdfInt(16), "AuthEvent": ast.PdfName("DocOpen")}
			cf["EffRC4"] = ast.PdfDict{"CFM": ast.PdfName("V2"), "Length": ast.PdfInt(16), "AuthEvent": ast.PdfName("EFOpen")}
			d["StrF"], d["EFF"] = ast.PdfName("StrRC4"), ast.PdfName("EffRC4")
		}, false},
		{"strings in the clear", models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES128, Permissions: -1}, func(d ast.PdfDict) {
			d["StrF"] = ast.PdfName("Identity")
		}, false},
		{"EncryptMetadata false", models.EncryptConfig{UserPassword: "u", Algorithm: models.EncryptAES256, Permissions: -1}, func(d ast.PdfDict) {
			d["EncryptMetadata"] = ast.PdfBool(false)
		}, true},
		{"a stream's own crypt filter", models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES128, Permissions: -1}, func(d ast.PdfDict) {
			d["CF"].(ast.PdfDict)["Content"] = ast.PdfDict{"CFM": ast.PdfName("V2"), "Length": ast.PdfInt(16)}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := craftEncrypted(t, tc.cfg, tc.edit)
			if got := craftedView(t, src, tc.cfg.UserPassword); got != want {
				t.Fatalf("the source reads %s, want %s", got, want)
			}
			out := keptWriterEdit(func(w *Writer) error { return w.RotatePages(90) })(t, openWith(t, src, tc.cfg.UserPassword))
			assertKeepsEncryption(t, src, out, tc.cfg.UserPassword)
			if got := craftedView(t, out, tc.cfg.UserPassword); got != want {
				t.Errorf("the kept output reads %s, want %s", got, want)
			}
			if inClear := bytes.Contains(out, []byte("kept-xmp-marker")); inClear != tc.clearXMP {
				t.Errorf("the XMP packet stored in the clear: %t, want %t", inClear, tc.clearXMP)
			}
			if bytes.Contains(out, []byte("Hello kept")) || bytes.Contains(out, []byte("attached bytes")) {
				t.Error("an enciphered stream is stored in the clear")
			}
			_, srcParms := contentFilters(t, src, tc.cfg.UserPassword)
			if f, p := contentFilters(t, out, tc.cfg.UserPassword); !reflect.DeepEqual(p, srcParms) {
				t.Errorf("the kept content stream has /Filter %v /DecodeParms %v, want the source's /DecodeParms %v", f, p, srcParms)
			}

			// In the clear, or under a new handler, the source's crypt
			// filters are defined nowhere: a stream names none, and keeps its
			// other filters and their parameters.
			for name, opt := range map[string]WriteOption{
				"removal":        WithEncryptionRemoval(),
				"new encryption": WithEncryption(models.EncryptConfig{UserPassword: "new", Algorithm: models.EncryptRC4_128, Permissions: -1}),
			} {
				out := keptWriterEdit(func(w *Writer) error { return w.RotatePages(90) }, opt)(t, openWith(t, src, tc.cfg.UserPassword))
				pw := ""
				if name == "new encryption" {
					pw = "new"
				}
				if got := craftedView(t, out, pw); got != want {
					t.Errorf("%s: the output reads %s, want %s", name, got, want)
				}
				f, p := contentFilters(t, out, pw)
				wantFilter := ast.PdfObject(nil)
				if srcParms != nil {
					wantFilter = ast.PdfName("FlateDecode")
				}
				if !reflect.DeepEqual(f, wantFilter) && !reflect.DeepEqual(f, ast.PdfArray{wantFilter}) || p != nil {
					t.Errorf("%s: the content stream has /Filter %v /DecodeParms %v, want %v and none", name, f, p, wantFilter)
				}
			}
		})
	}
}

// TestWriter_KeepRefusesACryptFilterItCannotWrite pins that a source whose
// crypt filter method litho cannot reproduce, /None here, fails the write
// with [ErrUnsupportedEncryption] and the way out, rather than writing it in
// the clear or wrongly, and that the way out works.
func TestWriter_KeepRefusesACryptFilterItCannotWrite(t *testing.T) {
	t.Parallel()
	src := craftEncrypted(t, models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES128, Permissions: -1}, func(ast.PdfDict) {}, func(d ast.PdfDict) {
		d["CF"].(ast.PdfDict)["Own"] = ast.PdfDict{"CFM": ast.PdfName("None")}
	})
	w := NewWriter(openWith(t, src, ""))
	t.Cleanup(func() { _ = w.Close() })
	if err := w.RotatePages(90); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := w.WriteTo(context.Background(), &out)
	if !errors.Is(err, ErrUnsupportedEncryption) || !strings.Contains(err.Error(), "WithEncryptionRemoval") || out.Len() != 0 {
		t.Fatalf("WriteTo = %v, %d bytes; want ErrUnsupportedEncryption naming the way out, nothing written", err, out.Len())
	}
	if out := keptWriterEdit(func(w *Writer) error { return w.RotatePages(90) }, WithEncryptionRemoval())(t, openWith(t, src, "")); !opensWithoutAPassword(t, out) {
		t.Error("the removal wrote an encrypted output")
	}

	// Streams in the clear beside enciphered strings: an object stream would
	// hold those strings in the clear.
	src = craftEncrypted(t, models.EncryptConfig{OwnerPassword: "o", Algorithm: models.EncryptAES128, Permissions: -1}, func(d ast.PdfDict) {
		d["StmF"] = ast.PdfName("Identity")
	})
	w = NewWriter(openWith(t, src, ""))
	t.Cleanup(func() { _ = w.Close() })
	out.Reset()
	if err := w.RotatePages(90); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteTo(context.Background(), &out, WithFullRewrite(), WithObjectStreams()); !errors.Is(err, ErrUnsupportedEncryption) || out.Len() != 0 {
		t.Errorf("WriteTo with object streams = %v, %d bytes; want ErrUnsupportedEncryption", err, out.Len())
	}
}

// TestWriter_KeptEncryptionWritesTheSameBytes pins that a kept encryption is
// deterministic where the handler is: RC4 draws no randomness, so two writes
// give the same bytes, and AES draws its initialization vectors in the
// document's order, so two writes under the same random source do.
//
// Not parallel: [cryptotest.SetGlobalRandom] replaces crypto/rand for the
// whole test binary.
func TestWriter_KeptEncryptionWritesTheSameBytes(t *testing.T) {
	for _, h := range keepHandlers {
		t.Run(h.name, func(t *testing.T) {
			src := encryptWith(t, threePagePDF(), models.EncryptConfig{UserPassword: "u", Algorithm: h.alg, Permissions: -1})
			var outs [2][]byte
			for i := range outs {
				t.Run(fmt.Sprint(i), func(t *testing.T) {
					if h.alg == models.EncryptAES128 || h.alg == models.EncryptAES256 {
						cryptotest.SetGlobalRandom(t, 1)
					}
					outs[i] = keptWriterEdit(func(w *Writer) error { w.SetMetadata(models.Metadata{Title: "T"}); return nil })(t, openWith(t, src, "u"))
				})
			}
			if !bytes.Equal(outs[0], outs[1]) {
				t.Error("two writes of the same edit under the same randomness differ")
			}
		})
	}
}

// TestWriter_RefusesToDropTheEncryptionOfAnotherSource pins that content a
// Writer takes from another encrypted Reader, the pages [Writer.InsertPages]
// copies or the page [Writer.StampPDF] draws, cannot reach an output that
// does not carry that Reader's encryption, as [Merge] refuses it: WriteTo
// returns [ErrEncryptionDropped] and writes nothing, whether the destination
// is plain or keeps its own encryption, unless the caller asks for a removal
// or a new encryption. A plain source changes nothing: the destination keeps
// its own encryption, or none.
func TestWriter_RefusesToDropTheEncryptionOfAnotherSource(t *testing.T) {
	t.Parallel()
	dest := map[string][]byte{
		"plain":     threePagePDF(),
		"encrypted": encryptWith(t, threePagePDF(), models.EncryptConfig{UserPassword: "d", Algorithm: models.EncryptAES128, Permissions: -1}),
	}
	destPw := map[string]string{"plain": "", "encrypted": "d"}
	foreign := map[string][]byte{
		"plain":     untaggedHeadingPDF(),
		"encrypted": encryptWith(t, untaggedHeadingPDF(), models.EncryptConfig{UserPassword: "f", Algorithm: models.EncryptRC4_128, Permissions: -1}),
	}
	foreignPw := map[string]string{"plain": "", "encrypted": "f"}
	takes := map[string]func(w *Writer, src *Reader) error{
		"InsertPages": func(w *Writer, src *Reader) error { return w.InsertPages(1, src, 1) },
		"StampPDF":    func(w *Writer, src *Reader) error { return w.StampPDF(PDFStamp{Source: src}) },
	}
	newEnc := models.EncryptConfig{UserPassword: "new", Algorithm: models.EncryptAES256, Permissions: -1}
	// Each way to say what the output carries, and none.
	options := map[string]struct {
		before func(w *Writer)
		opts   []WriteOption
		// pw opens the output: "" when it is in the clear, "-" when nothing
		// was asked.
		pw string
	}{
		"no option":        {func(*Writer) {}, nil, "-"},
		"removal option":   {func(*Writer) {}, []WriteOption{WithEncryptionRemoval()}, ""},
		"RemoveEncryption": {func(w *Writer) { w.RemoveEncryption() }, nil, ""},
		"new encryption":   {func(*Writer) {}, []WriteOption{WithEncryption(newEnc)}, "new"},
		"Encrypt":          {func(w *Writer) { w.Encrypt(newEnc) }, nil, "new"},
	}
	for dName, d := range dest {
		for fName, f := range foreign {
			for method, take := range takes {
				for oName, o := range options {
					t.Run(fmt.Sprintf("%s destination/%s source/%s/%s", dName, fName, method, oName), func(t *testing.T) {
						t.Parallel()
						w := NewWriter(openWith(t, d, destPw[dName]))
						t.Cleanup(func() { _ = w.Close() })
						if err := take(w, openWith(t, f, foreignPw[fName])); err != nil {
							t.Fatal(err)
						}
						o.before(w)
						var out bytes.Buffer
						err := w.WriteTo(context.Background(), &out, o.opts...)
						if o.pw == "-" && fName == "encrypted" {
							if !errors.Is(err, ErrEncryptionDropped) || !strings.Contains(err.Error(), "Writer."+method) || out.Len() != 0 {
								t.Fatalf("WriteTo = %v, %d bytes; want ErrEncryptionDropped naming Writer.%s, nothing written", err, out.Len(), method)
							}
							return
						}
						if err != nil {
							t.Fatalf("WriteTo: %v", err)
						}
						switch {
						case o.pw == "-":
							if dName == "encrypted" {
								assertKeepsEncryption(t, d, out.Bytes(), "d")
							} else if !opensWithoutAPassword(t, out.Bytes()) {
								t.Error("the output of a plain destination and source needs a password")
							}
						case o.pw == "":
							if !opensWithoutAPassword(t, out.Bytes()) {
								t.Error("the removal wrote an encrypted output")
							}
						default:
							if opensWithoutAPassword(t, out.Bytes()) {
								t.Error("the new encryption wrote in the clear")
							}
							openWith(t, out.Bytes(), o.pw)
						}
					})
				}
			}
		}
	}
}
