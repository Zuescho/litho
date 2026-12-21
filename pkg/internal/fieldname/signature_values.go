package fieldname

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// SignatureValues tells a signature a rewrite would destroy from a placeholder
// never signed: the one answer the refusal to drop a signature, the choice of
// an incremental update and the drawing of a signature into its page share.
//
// Listing and verifying signatures ask something else, what the form claims,
// and take every signature dictionary, a blank one included. A signature whose
// bytes were zeroed reads like a placeholder: it holds nothing a rewrite could
// destroy, but a listing that left it out would let whoever zeroed it make
// "every listed signature verifies" true.
//
// One value serves one operation, which does not outlive the call it came
// with. It reads each object once: any number of fields may name one signature
// dictionary, or dictionaries one /Contents, whose zero bytes would otherwise
// be read again for each.
type SignatureValues struct {
	fileSize int64
	resolve  func(ast.PdfObject) (ast.PdfObject, error)
	// dicts, contents and ranges hold the answers for the signature
	// dictionaries, the /Contents and the /ByteRange written as objects of
	// their own, by object number.
	dicts    map[int]bool
	contents map[int]contentsState
	ranges   map[int]bool
}

// contentsState is what a signature dictionary's /Contents holds.
type contentsState int

const (
	// contentsAbsent is no /Contents.
	contentsAbsent contentsState = iota
	// contentsBlank is an empty string, or zero bytes alone: the room a
	// signer leaves for the signature.
	contentsBlank
	// contentsHeld is anything else, a value that does not read included.
	contentsHeld
)

// NewSignatureValues returns the answers of one operation on a document whose
// file holds fileSize bytes. resolve reads an object, from wherever the caller
// holds the newest copies.
func NewSignatureValues(fileSize int64, resolve func(ast.PdfObject) (ast.PdfObject, error)) *SignatureValues {
	return &SignatureValues{
		fileSize: fileSize, resolve: resolve,
		dicts: make(map[int]bool), contents: make(map[int]contentsState), ranges: make(map[int]bool),
	}
}

// Signed reports whether value, the /V of a signature field or a catalog
// /Perms entry, is a signature dictionary that may hold a signature.
//
// The signature is the /Contents string (ISO 32000-1, 12.8.1, Table 252). A
// dictionary holds none, and is a placeholder, in two cases alone:
//
//   - It has no /Contents.
//   - Its /Contents is empty or zero bytes alone, and its /ByteRange names no
//     bytes of the file. Zero bytes under a /ByteRange that does name some are
//     a file prepared for a signature made elsewhere, which a rewrite would
//     spoil, so they count.
//
// Every other dictionary counts, whatever its /Filter and /SubFilter: litho
// need not read a signature, nor find it valid, for its owner to want it kept.
// So does one whose /Contents or /ByteRange does not read, since a damaged
// file may hold the signature all the same.
//
// # Corpus evidence
//
//   - pdfjs, pdfcpu, verapdf, litho/pdf: 81 files hold 101 signatures, and no
//     placeholder. 54 are usage rights signatures only /Perms /UR3 names,
//     which neither a listing of the fields nor poppler's pdfsig reports:
//     OpenSSL 4.1.0 verifies 52 over their /ByteRange.
func (s *SignatureValues) Signed(value ast.PdfObject) bool {
	ref, isRef := value.(ast.PdfIndirectRef)
	if isRef {
		if signed, done := s.dicts[ref.ObjectNum]; done {
			return signed
		}
	}
	signed := false
	if obj, err := s.resolve(value); err == nil {
		if dict, isDict := obj.(ast.PdfDict); isDict && dict != nil {
			signed = s.holds(dict)
		}
	}
	if isRef {
		s.dicts[ref.ObjectNum] = signed
	}
	return signed
}

// holds reports whether the signature dictionary sig may hold a signature, as
// [SignatureValues.Signed] describes.
func (s *SignatureValues) holds(sig ast.PdfDict) bool {
	switch s.contentsOf(sig["Contents"]) {
	case contentsAbsent:
		return false
	case contentsBlank:
		return s.namesBytes(sig["ByteRange"])
	case contentsHeld:
	}
	return true
}

// contentsOf reads obj, a signature dictionary's /Contents.
func (s *SignatureValues) contentsOf(obj ast.PdfObject) contentsState {
	ref, isRef := obj.(ast.PdfIndirectRef)
	if isRef {
		if state, done := s.contents[ref.ObjectNum]; done {
			return state
		}
	}
	state := contentsHeld
	resolved, err := s.resolve(obj)
	if err == nil {
		switch v := resolved.(type) {
		case nil, ast.PdfNull:
			// A reference that leads nowhere is null (ISO 32000-1, 7.3.10),
			// but in a damaged file it is a signature that was lost.
			if !isRef {
				state = contentsAbsent
			}
		case ast.PdfString:
			if strings.TrimLeft(string(v), "\x00") == "" {
				state = contentsBlank
			}
		}
	}
	if isRef {
		s.contents[ref.ObjectNum] = state
	}
	return state
}

// namesBytes reports whether obj, a signature dictionary's /ByteRange, names
// bytes the file holds: pairs of an offset and a length (ISO 32000-1, 12.8.1,
// Table 252), each inside the file and one at least not empty. A signer that
// has not signed yet leaves zeros, numbers past the end of the file, or
// something else than numbers there. One that does not read counts as naming
// some.
func (s *SignatureValues) namesBytes(obj ast.PdfObject) bool {
	ref, isRef := obj.(ast.PdfIndirectRef)
	if isRef {
		if names, done := s.ranges[ref.ObjectNum]; done {
			return names
		}
	}
	names := true
	if resolved, err := s.resolve(obj); err == nil {
		pairs, _ := resolved.(ast.PdfArray)
		names = s.pairsNameBytes(pairs)
	}
	if isRef {
		s.ranges[ref.ObjectNum] = names
	}
	return names
}

// pairsNameBytes is [SignatureValues.namesBytes] of an array that reads.
func (s *SignatureValues) pairsNameBytes(pairs ast.PdfArray) bool {
	if len(pairs)%2 != 0 {
		return false
	}
	covers := false
	for i := 0; i < len(pairs); i += 2 {
		var pair [2]int64
		for j := range pair {
			n, err := s.resolve(pairs[i+j])
			if err != nil {
				return true
			}
			v, isInt := n.(ast.PdfInt)
			if !isInt {
				return false
			}
			pair[j] = int64(v)
		}
		offset, length := pair[0], pair[1]
		if offset < 0 || length < 0 || offset > s.fileSize || length > s.fileSize-offset {
			return false
		}
		covers = covers || length > 0
	}
	return covers
}
