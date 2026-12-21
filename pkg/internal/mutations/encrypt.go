package mutations

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/crypto"
	"github.com/gotenberg/litho/pkg/models"
)

// Encryption is how a full rewrite encrypts its output: under a new security
// handler, or under the one its source was read with.
type Encryption struct {
	// Config, when not nil, encrypts the output under a new handler built
	// from it, with a new /ID (see [applyEncryption]).
	Config *models.EncryptConfig
	// Keep, when Config is nil, encrypts the output under this handler, the
	// source's: its /Encrypt dictionary as read, its file key, and its first
	// /ID string (see [keepEncryption]).
	Keep *crypto.Handler
}

// newEncryption returns the Encryption of cfg, nil when cfg is nil.
func newEncryption(cfg *models.EncryptConfig) *Encryption {
	if cfg == nil {
		return nil
	}
	return &Encryption{Config: cfg}
}

// keepEncryption encrypts every pending object under enc, an Encryptor bound
// to a source's handler, and installs dict, the source's /Encrypt dictionary,
// with id as the first /ID string, in the trailer.
//
// It follows [applyEncryption] in order and for the same reasons, but keeps
// what that one replaces. The file key of the RC4 and AES-128 handlers is
// derived from the first /ID string (ISO 32000-1, 7.6.3.3, Algorithm 2), so
// that string stays the source's; the second stays whatever the rewrite
// copied, the source's own when it had one. AES-256 derives no key from it
// (ISO 32000-2, 7.6.4.3.3), and it is kept all the same. A stream keeps its
// own Crypt filter and is enciphered under the method a reader decrypts it
// with (see [crypto.Handler.StreamMethod]), so a stream the source keeps in
// the clear, Identity or the metadata under /EncryptMetadata false, stays so.
// The dictionary is allocated after the sweep, unencrypted (7.6.1).
func keepEncryption(ctx context.Context, alloc *writer.ObjAllocator, trailer ast.PdfDict, enc *crypto.Encryptor, dict ast.PdfDict, id []byte) error {
	if _, err := writer.HoistDirectStreams(ctx, alloc, trailer); err != nil {
		return fmt.Errorf("hoisting direct streams: %w", err)
	}
	if err := EncryptPendingObjects(ctx, alloc, enc); err != nil {
		return fmt.Errorf("encrypting objects: %w", err)
	}
	trailer["Encrypt"] = alloc.Alloc(dict)
	if id == nil {
		// No /ID entered the key: a /ID the rewrite carries from elsewhere
		// would enter it for every other reader.
		delete(trailer, "ID")
		return nil
	}
	second := ast.PdfObject(ast.PdfString(string(id)))
	if arr, ok := trailer["ID"].(ast.PdfArray); ok && len(arr) == 2 {
		if s, ok := arr[1].(ast.PdfString); ok {
			second = s
		}
	}
	trailer["ID"] = ast.PdfArray{ast.PdfString(string(id)), second}
	return nil
}

// IncrementalEncryption returns what an incremental update of doc encrypts
// the objects it appends with, nil when doc is not encrypted, and sets in
// trailer, the update's, the /Encrypt and /ID the file's key derives from.
//
// An update of an encrypted file appends its objects encrypted under the
// file's key, and its trailer repeats the /Encrypt entry and the /ID array,
// whose first string the key derives from (ISO 32000-1, 7.5.6; 7.6.3.3,
// Algorithm 2). Each object is encrypted as [keepEncryption] encrypts a full
// rewrite's: strings under /StrF, a stream under the crypt filter a reader
// decrypts it with, the metadata stream in the clear under /EncryptMetadata
// false, and a signature's /Contents in the clear (ISO 32000-2, 7.6.2). The
// encryption dictionary is never encrypted (7.6.1), and the update leaves the
// one the file has where it is.
//
// It returns an error wrapping [crypto.ErrUnsupportedEncryption] when doc's
// encryption cannot be written as the file has it (see
// [crypto.KeepEncryptor]).
func IncrementalEncryption(doc *document.Document, trailer ast.PdfDict) (func(ctx context.Context, objNum, genNum int, obj ast.PdfObject) (ast.PdfObject, error), error) {
	if !doc.IsEncrypted {
		return nil, nil
	}
	enc, _, err := crypto.KeepEncryptor(doc.Crypto)
	if err != nil {
		return nil, fmt.Errorf("keeping the source's encryption: %w", err)
	}
	encryptRef, _ := doc.Index.Trailer["Encrypt"].(ast.PdfIndirectRef)
	trailer["Encrypt"] = doc.Index.Trailer["Encrypt"]
	if id := doc.Crypto.DocumentID(); id != nil {
		second := ast.PdfObject(ast.PdfString(string(id)))
		if arr, ok := doc.Index.Trailer["ID"].(ast.PdfArray); ok && len(arr) == 2 {
			if s, ok := arr[1].(ast.PdfString); ok {
				second = s
			}
		}
		trailer["ID"] = ast.PdfArray{ast.PdfString(string(id)), second}
	}
	return func(ctx context.Context, objNum, genNum int, obj ast.PdfObject) (ast.PdfObject, error) {
		if encryptRef.ObjectNum > 0 && objNum == encryptRef.ObjectNum {
			return obj, nil
		}
		return encryptObject(ctx, obj, enc, objNum, genNum)
	}, nil
}

// applyEncryption encrypts every pending object and installs the /Encrypt
// dictionary and the matching /ID in the trailer. cfg must be non-nil.
//
// Order is load-bearing twice over. Every object the output will hold must
// already be in the allocator when this runs: [EncryptPendingObjects] walks
// what is pending, so an object allocated afterwards is written in plaintext
// inside a file whose trailer declares encryption, which no conforming reader
// can recover. The compaction passes run before it for that reason, through
// [writer.Compact]: packing allocates object streams, and the sweep encrypts
// each as one stream, which is how ISO 32000-1, 7.5.7 has the strings an
// object stream holds encrypted, never separately. And the /Encrypt
// dictionary is allocated after that sweep because ISO 32000-1, 7.6.1 exempts
// it from encryption: encrypting it would leave the handler unable to read
// the parameters it needs to decrypt.
//
// The trailer /ID is replaced rather than carried from the source. The
// standard security handler derives the file encryption key from the first
// /ID element (ISO 32000-1, 7.6.3.3), so a preserved /ID and a freshly
// generated key disagree and every string and stream decrypts to garbage.
//
// version is the header version the output is written with. When the output
// declares PDF 2.0, bit 10 of the P entry is set whatever mask cfg carries
// (see [crypto.AccessibilityPermission]).
func applyEncryption(ctx context.Context, alloc *writer.ObjAllocator, trailer ast.PdfDict, cfg *models.EncryptConfig, version string) error {
	enc := *cfg
	// ISO 32000-2, 7.6.4.2, Table 22, bit 10: "Not used. This bit was
	// previously used to determine whether content could be extracted for the
	// purposes of accessibility, however, that restriction has been deprecated
	// in PDF 2.0. PDF readers shall ignore this bit and PDF writers shall
	// always set this bit to 1 to ensure compatibility with PDF readers
	// following earlier specifications." The PDF Association errata for ISO
	// 32000-2:2020 leave that row as it is. Below 2.0, ISO 32000-1, 7.6.3.2,
	// Table 22 keeps the bit a permission a file may withhold, so the caller's
	// mask stands. The bit goes in before the encryptor is built: P enters the
	// file key (ISO 32000-1, 7.6.3.3, Algorithm 2) and /Perms (ISO 32000-2,
	// 7.6.4.4.9), so it must be final before either is computed.
	if writer.DeclaresPDF2(alloc, trailer, version) {
		enc.Permissions |= crypto.AccessibilityPermission
	}
	docID := GenerateDocumentID()
	encryptor, encDict, err := crypto.NewEncryptor(enc, docID)
	if err != nil {
		return fmt.Errorf("creating encryptor: %w", err)
	}

	// A stream written inside another object moves into one of its own before
	// the sweep keys its data to an object number (ISO 32000-1, 7.3.8.1 and
	// 7.6.2, Algorithm 1): moved afterwards, it would decrypt to noise.
	// [writer.Compact] hoisted already; a second walk finds nothing, and keeps
	// this correct on its own.
	if _, err := writer.HoistDirectStreams(ctx, alloc, trailer); err != nil {
		return fmt.Errorf("hoisting direct streams: %w", err)
	}
	if err := EncryptPendingObjects(ctx, alloc, encryptor); err != nil {
		return fmt.Errorf("encrypting objects: %w", err)
	}

	trailer["Encrypt"] = alloc.Alloc(encDict)
	trailer["ID"] = ast.PdfArray{
		ast.PdfString(string(docID)),
		ast.PdfString(string(docID)),
	}
	return nil
}

// EncryptPendingObjects encrypts all string and stream objects in the allocator.
//
// The objects are taken in object-number order, and a dictionary's entries in
// key order (see [encryptDict]): AES draws a random initialization vector for
// every string and stream (ISO 32000-1, 7.6.2, Algorithm 1), so the order of
// the draws is the document's, never a map's, and a fixed random source
// writes the same bytes on every run.
func EncryptPendingObjects(ctx context.Context, alloc *writer.ObjAllocator, enc *crypto.Encryptor) error {
	pending := alloc.Pending()
	for _, objNum := range slices.Sorted(maps.Keys(pending)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		encrypted, err := encryptObject(ctx, pending[objNum], enc, objNum, 0)
		if err != nil {
			return fmt.Errorf("encrypting object %d: %w", objNum, err)
		}
		alloc.AllocAt(objNum, encrypted)
	}
	return nil
}

// dropCryptFilters removes the Crypt filter of every stream alloc holds, for
// an output written in the clear: with no /Encrypt dictionary, a crypt filter
// a stream names is defined nowhere (ISO 32000-1, 7.4.10 and 7.6.5), and a
// reader may refuse the stream. The data the reader decrypted stays as it is,
// under the stream's other filters (see [withoutCryptFilters]).
func dropCryptFilters(alloc *writer.ObjAllocator) {
	pending := alloc.Pending()
	for _, objNum := range slices.Sorted(maps.Keys(pending)) {
		s, ok := pending[objNum].(ast.PdfStream)
		if !ok {
			continue
		}
		if namesCryptFilter(s.Dict) {
			s.Dict = withoutCryptFilters(s.Dict)
			alloc.AllocAt(objNum, s)
		}
	}
}

// namesCryptFilter reports whether the /Filter of d names the Crypt filter.
func namesCryptFilter(d ast.PdfDict) bool {
	switch f := d["Filter"].(type) {
	case ast.PdfName:
		return f == "Crypt"
	case ast.PdfArray:
		return slices.Contains(f, ast.PdfObject(ast.PdfName("Crypt")))
	}
	return false
}

// encryptObject recursively encrypts strings and streams within an object.
func encryptObject(ctx context.Context, obj ast.PdfObject, enc *crypto.Encryptor, objNum, genNum int) (ast.PdfObject, error) {
	encFn := enc.EncryptFunc(objNum, genNum)

	switch v := obj.(type) {
	case ast.PdfString:
		encrypted, err := encFn([]byte(v))
		if err != nil {
			return nil, err
		}
		return ast.PdfString(string(encrypted)), nil
	case ast.PdfStream:
		data, err := v.Bytes(ctx)
		if err != nil {
			return nil, err
		}
		// A new handler has one crypt filter, so a stream's own goes (see
		// [withoutCryptFilters]); the source's handler has every filter the
		// stream may name, so it stays and selects the method.
		dict := v.Dict
		if !enc.Kept() {
			dict = withoutCryptFilters(dict)
		}
		if streamFn := enc.StreamEncryptFunc(objNum, genNum, dict); streamFn != nil {
			if data, err = streamFn(data); err != nil {
				return nil, err
			}
		}
		// Encrypt strings in the dict (but not /Length, /Filter, /DecodeParms).
		newDict, err := encryptDict(ctx, dict, enc, objNum, genNum)
		if err != nil {
			return nil, err
		}
		return ast.NewStream(newDict, data), nil
	case ast.PdfDict:
		return encryptDict(ctx, v, enc, objNum, genNum)
	case ast.PdfArray:
		result := make(ast.PdfArray, len(v))
		for i, elem := range v {
			encrypted, err := encryptObject(ctx, elem, enc, objNum, genNum)
			if err != nil {
				return nil, err
			}
			result[i] = encrypted
		}
		return result, nil
	default:
		return obj, nil // scalars, refs, null: not encrypted
	}
}

// withoutCryptFilters returns the dictionary of a stream the sweep encrypts
// with every Crypt filter taken out of its /Filter, and the matching entry out
// of its /DecodeParms (or /DP). d is returned as it is when it names none.
//
// A Crypt filter overrides the document's default crypt filter for its stream
// (ISO 32000-1, 7.6.5), and one without a /Name in its parameters names
// Identity, which passes the data unchanged (7.4.10, Table 14). A source
// encrypted under /EncryptMetadata false marks its metadata stream that way
// to keep it readable. The sweep encrypts every stream with the output's one
// crypt filter, the /StmF of the /Encrypt dictionary it writes, under
// /EncryptMetadata true; a Crypt filter carried over would tell every reader
// to take that stream's ciphertext as its data. The reader has already
// decrypted what the filter asked for, so dropping it changes no content.
//
// /Filter and /DecodeParms are read as direct objects, as the parser reads
// them to decide that a stream is not encrypted.
//
// # Corpus evidence
//
//   - pdfjs: issue19484_1, issue19484_2 and xfa_bug1739502 carry their
//     /Metadata under /Filter [/Crypt]. Encrypted with AES-128, AES-256 or
//     RC4-128, litho read the XMP packet back as IV and ciphertext, a
//     different one on every AES run; qpdf decrypted it anyway.
func withoutCryptFilters(d ast.PdfDict) ast.PdfDict {
	parmsKey := ast.PdfName("DecodeParms")
	if _, ok := d[parmsKey]; !ok {
		if _, ok := d["DP"]; ok {
			parmsKey = "DP"
		}
	}
	var (
		filters ast.PdfArray
		parms   ast.PdfObject
	)
	switch f := d["Filter"].(type) {
	case ast.PdfName:
		if f != "Crypt" {
			return d
		}
	case ast.PdfArray:
		if !slices.Contains(f, ast.PdfObject(ast.PdfName("Crypt"))) {
			return d
		}
		arr, isArray := d[parmsKey].(ast.PdfArray)
		var kept ast.PdfArray
		for i, item := range f {
			if item == ast.PdfName("Crypt") {
				continue
			}
			filters = append(filters, item)
			if isArray && i < len(arr) {
				kept = append(kept, arr[i])
			}
		}
		switch {
		case isArray:
			if slices.ContainsFunc(kept, isParameters) {
				parms = kept
			}
		case f[0] != ast.PdfName("Crypt"):
			// A single dictionary under a filter array is the first
			// filter's (see filter.extractDecodeParms), which stays first.
			parms = d[parmsKey]
		}
	default:
		return d
	}
	out := maps.Clone(d)
	delete(out, "Filter")
	delete(out, parmsKey)
	if len(filters) > 0 {
		out["Filter"] = filters
	}
	if parms != nil {
		out[parmsKey] = parms
	}
	return out
}

// isParameters reports whether p is a filter's parameters rather than the
// null standing for none.
func isParameters(p ast.PdfObject) bool {
	_, isNull := p.(ast.PdfNull)
	return p != nil && !isNull
}

// encryptDict encrypts string values within a dictionary, in key order.
//
// The /Contents of a signature dictionary stays in the clear: ISO 32000-2,
// 7.6.2 lists it among the strings encryption does not apply to, since the
// signature value fills the hole its ByteRange leaves after the digest is
// computed. Encrypted, it reached every reader as noise, the parser included,
// which reads it in the clear (see [parser.IsSignatureDict], the test both
// sides share).
//
// # Corpus evidence
//
//   - All corpora: 162 signed documents, the 61 corpus files that carry a
//     signature and 101 outputs litho signed, encrypted at AES-256. litho read
//     none of the 142 signature values it finds back as signed, and reads all
//     142 now. qpdf reads 159 of 164 back, from 2. It decrypts a document
//     timestamp's value, which litho leaves in the clear as it does a /Sig's:
//     pdfjs issue8047.pdf and issue15813.pdf.
func encryptDict(ctx context.Context, d ast.PdfDict, enc *crypto.Encryptor, objNum, genNum int) (ast.PdfDict, error) {
	signature := parser.IsSignatureDict(d)
	result := make(ast.PdfDict, len(d))
	for _, k := range slices.Sorted(maps.Keys(d)) {
		v := d[k]
		if signature && k == "Contents" {
			result[k] = v
			continue
		}
		encrypted, err := encryptObject(ctx, v, enc, objNum, genNum)
		if err != nil {
			return nil, err
		}
		result[k] = encrypted
	}
	return result, nil
}
