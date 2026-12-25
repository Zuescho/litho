package textfile

import (
	"bytes"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"
)

// survey is what one pass over a text, read in pieces, tells of its encoding.
type survey struct {
	// head is the first bytes of the text, as many as the longest byte
	// order mark.
	head []byte
	// tail is the start of a character the next piece ends.
	tail []byte
	// invalid is set once the text is not UTF-8.
	invalid bool
	// letters counts the ASCII letters, high the bytes of 0x80 and above.
	letters, high int64
}

// read adds the next piece of the text to s.
func (s *survey) read(piece []byte) {
	if n := len(utf8Mark) - len(s.head); n > 0 {
		s.head = append(s.head, piece[:min(n, len(piece))]...)
	}
	for _, c := range piece {
		switch {
		case c >= utf8.RuneSelf:
			s.high++
		case 'a' <= c|0x20 && c|0x20 <= 'z':
			s.letters++
		}
	}
	if s.invalid {
		return
	}
	for len(s.tail) > 0 && len(piece) > 0 {
		s.tail, piece = append(s.tail, piece[0]), piece[1:]
		if utf8.FullRune(s.tail) {
			s.invalid = !utf8.Valid(s.tail)
			s.tail = s.tail[:0]
		}
	}
	// The last bytes may start a character: they wait for the next piece.
	for i := 1; i < utf8.UTFMax && i <= len(piece); i++ {
		if c := piece[len(piece)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(piece[len(piece)-i:]) {
				s.tail = append(s.tail, piece[len(piece)-i:]...)
				piece = piece[:len(piece)-i]
			}
			break
		}
	}
	s.invalid = s.invalid || !utf8.Valid(piece)
}

// valid reports whether the whole text is UTF-8.
func (s *survey) valid() bool { return !s.invalid && len(s.tail) == 0 }

// marked returns the encoding the byte order mark of the text names, and
// false for a text without one.
func (s *survey) marked() (page, bool) {
	switch {
	case bytes.HasPrefix(s.head, utf8Mark):
		return page{}, true
	case bytes.HasPrefix(s.head, utf16LEMark):
		return utf16LE, true
	case bytes.HasPrefix(s.head, utf16BEMark):
		return utf16BE, true
	}
	return page{}, false
}

// check decodes a text read in pieces to tell whether it is valid in an
// encoding.
type check struct {
	t *encoding.Decoder
	// tail is the start of a character the next piece ends.
	tail    []byte
	invalid bool
	out     [4 << 10]byte
}

// read adds the next piece of the text to c.
func (c *check) read(piece []byte) { c.decode(append(c.tail, piece...), false) }

// decode decodes src, the text's end when end is set.
func (c *check) decode(src []byte, end bool) {
	for !c.invalid {
		n, m, err := c.t.Transform(c.out[:], src, end)
		c.invalid = bytes.ContainsRune(c.out[:n], utf8.RuneError)
		src = src[m:]
		if err != transform.ErrShortDst { //nolint:errorlint // a transformer returns the sentinel itself
			break
		}
	}
	c.tail = append(c.tail[:0], src...)
}

// valid reports whether the whole text is in the encoding.
func (c *check) valid() bool {
	c.decode(c.tail, true)
	return !c.invalid && len(c.tail) == 0
}
