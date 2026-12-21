package ber

import (
	"errors"
	"fmt"
	"slices"
)

// MaxDepth caps how deeply [ToDER] descends into nested constructed values, so
// a crafted chain of them cannot exhaust the stack. It bounds the work too: a
// byte is moved once for each value that encloses it, so 64 times at most.
// Anti-DoS guard, not spec-mandated: the values of a CMS SignedData or a PKCS
// #12 store nest about a dozen levels deep.
const MaxDepth = 64

// maxTagBytes caps the bytes of a high-tag-number identifier. Anti-DoS guard,
// not spec-mandated: no tag CMS or PKCS #12 uses needs more than one byte, and
// four bytes already encode tag numbers past 2^20.
const maxTagBytes = 4

// Identifier octets of an OCTET STRING, primitive and constructed (X.690, 8.7).
const (
	octetString            = 0x04
	constructedOctetString = 0x24
)

// Sentinel errors of [ToDER].
var (
	// ErrMalformed indicates bytes that are not a BER value.
	ErrMalformed = errors.New("malformed BER encoding")

	// ErrLimit indicates a value past [MaxDepth] or the cap on a tag's length.
	ErrLimit = errors.New("BER encoding exceeds a limit")
)

// ToDER re-encodes the first value of data (ITU-T X.690, 8) and returns it with
// the bytes that follow it, which it does not read. Lengths become definite and
// minimal (X.690, 10.1), and a constructed OCTET STRING becomes the primitive
// one holding its chunks joined (8.7.3 and 10.2). Everything else is copied
// unchanged, so a DER value comes back as it was; what DER further asks, such as
// the order of a SET OF, is the caller's to see to.
//
// The caller bounds the length of data. It returns [ErrMalformed] for bytes
// that are no BER value and [ErrLimit] past [MaxDepth].
func ToDER(data []byte) (der, rest []byte, err error) {
	return appendValue(make([]byte, 0, len(data)), data, 0)
}

// appendValue appends the first value of in, re-encoded (see [ToDER]), to out,
// and returns out and the bytes after the value.
func appendValue(out, in []byte, depth int) (appended, rest []byte, err error) {
	if depth > MaxDepth {
		return nil, nil, fmt.Errorf("%w: values nest deeper than %d", ErrLimit, MaxDepth)
	}
	tag, in, err := readTag(in)
	if err != nil {
		return nil, nil, err
	}
	constructed := tag[0]&0x20 != 0
	joined := tag[0] == constructedOctetString

	// X.690, 8.1.3.6: the indefinite form, constructed values only, closed by
	// the end-of-contents octets 00 00.
	indefinite := in[0] == 0x80
	content := in[1:]
	if indefinite {
		if !constructed {
			return nil, nil, fmt.Errorf("%w: indefinite length on a primitive value", ErrMalformed)
		}
	} else if content, rest, err = readContent(in); err != nil {
		return nil, nil, err
	}

	if joined {
		out = append(out, octetString)
	} else {
		out = append(out, tag...)
	}
	start := len(out)
	if !constructed {
		return insertLength(append(out, content...), start), rest, nil
	}
	for {
		if indefinite {
			if len(content) >= 2 && content[0] == 0 && content[1] == 0 {
				rest = content[2:]
				break
			}
		} else if len(content) == 0 {
			break
		}
		child := len(out)
		out, content, err = appendValue(out, content, depth+1)
		if err != nil {
			return nil, nil, err
		}
		if joined {
			// X.690, 8.7.3.2: each chunk of a constructed OCTET STRING is itself
			// an OCTET STRING.
			if out[child] != octetString {
				return nil, nil, fmt.Errorf("%w: string chunk of identifier %#x", ErrMalformed, out[child])
			}
			out = slices.Delete(out, child, child+headerLen(out[child+1]))
		}
	}
	return insertLength(out, start), rest, nil
}

// readTag returns the identifier octets in starts with, and the bytes after
// them, at least one: the length.
func readTag(in []byte) (tag, rest []byte, err error) {
	if len(in) < 2 {
		return nil, nil, fmt.Errorf("%w: truncated value", ErrMalformed)
	}
	n := 1
	if in[0]&0x1f == 0x1f {
		// X.690, 8.1.2.4: the tag number continues while bit 8 is set.
		for n < len(in) && in[n]&0x80 != 0 {
			n++
			if n > maxTagBytes {
				return nil, nil, fmt.Errorf("%w: identifier longer than %d bytes", ErrLimit, maxTagBytes)
			}
		}
		n++
		if n >= len(in) {
			return nil, nil, fmt.Errorf("%w: truncated identifier", ErrMalformed)
		}
	}
	return in[:n], in[n:], nil
}

// readContent reads the definite length in starts with (X.690, 8.1.3) and
// returns the contents it announces and the bytes after them.
func readContent(in []byte) (content, rest []byte, err error) {
	n := int64(in[0])
	in = in[1:]
	if n&0x80 != 0 {
		// X.690, 8.1.3.5: the long form, n&0x7f length bytes. Four of them
		// reach 4 GiB, past any input a caller has.
		k := int(n & 0x7f) // fits int: seven bits.
		if k > 4 || k > len(in) {
			return nil, nil, fmt.Errorf("%w: length of %d bytes", ErrMalformed, k)
		}
		n = 0
		for _, b := range in[:k] {
			n = n<<8 | int64(b)
		}
		in = in[k:]
	}
	if n > int64(len(in)) {
		return nil, nil, fmt.Errorf("%w: value of %d bytes, %d left", ErrMalformed, n, len(in))
	}
	return in[:n], in[n:], nil
}

// insertLength inserts before out[start:], a value's contents, their minimal
// definite length (X.690, 10.1).
func insertLength(out []byte, start int) []byte {
	n := len(out) - start
	if n < 0x80 {
		return slices.Insert(out, start, byte(n)) //nolint:gosec // n < 0x80 fits one octet.
	}
	var length []byte
	for v := n; v > 0; v >>= 8 {
		length = append(length, byte(v)) //nolint:gosec // One octet of the length at a time.
	}
	length = append(length, 0x80|byte(len(length))) //nolint:gosec // At most 8 octets, the bytes of an int.
	slices.Reverse(length)
	return slices.Insert(out, start, length...)
}

// headerLen returns the bytes the header of a value with a one-byte identifier
// takes, first being the first byte of its definite length.
func headerLen(first byte) int {
	if first < 0x80 {
		return 2
	}
	return 2 + int(first&0x7f)
}
