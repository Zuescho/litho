package hyphenation

import (
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// The languages, by their hyph-utf8 codes.
var (
	enUS   = &Language{name: "en-us", data: packedEnUS}
	enGB   = &Language{name: "en-gb", data: packedEnGB}
	de1996 = &Language{name: "de-1996", data: packedDE1996}
	fr     = &Language{name: "fr", data: packedFR}
	es     = &Language{name: "es", data: packedES}
	it     = &Language{name: "it", data: packedIT}
	pt     = &Language{name: "pt", data: packedPT}
	nl     = &Language{name: "nl", data: packedNL}
)

// MaxWord is the most characters a word may hold to be hyphenated: a
// longer run of letters is left whole. Complexity guard, not
// spec-mandated: the work a word costs grows with its length times the
// longest pattern (17 letters), and no word of the eight languages comes
// near it.
const MaxWord = 128

// Scratch is the memory one hyphenation works in: a caller keeps one and
// passes it to every call, which then allocates nothing. It is not safe
// for concurrent use.
type Scratch struct {
	codes  [MaxWord + 2]byte
	levels [MaxWord + 3]byte
}

// Language is the patterns, exceptions and minimums of one language. It
// is loaded on its first use and read-only after, safe for concurrent
// use.
type Language struct {
	name string
	data string

	once sync.Once
	ok   bool
	// left and right are the language's minimums: the characters a
	// hyphenated word keeps before and after the break.
	left, right int
	// latin maps the characters below U+0100 to their codes, 0 for none;
	// others holds the rest of the alphabet, ascending, the code of
	// others[k] being others[k].code.
	latin  [256]byte
	others []symbol
	// foreign is a code no character of the alphabet has, which a letter
	// outside it takes when [Language.Hyphenate] is asked to read one: no
	// pattern holds it. 0 when the alphabet takes every code.
	foreign byte
	// The offsets of the trie's parts in data: first holds N+1 uint16
	// child starts, labels N codes, ops N digit-vector indexes of opWidth
	// bytes, offs M+1 uint16 offsets into pool.
	nodes, first, labels, ops int
	opWidth                   int
	nops, offs, pool          int
	// exc is the offset of the exception list, nexc its count.
	exc, nexc int
}

// symbol is a character of an alphabet beyond U+00FF and its code.
type symbol struct {
	r    rune
	code byte
}

// For returns the language of the BCP 47 tag, nil when its patterns are
// none of the eight: English, German, French, Spanish, Italian,
// Portuguese and Dutch, whatever the region. English without a region or
// of the United States takes the American patterns, of any other region
// the British; German of every region and spelling the reformed
// spelling's.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 (Gotenberg 9.10.3) hyphenates en and
//     en-US by the American patterns and en-GB, en-AU, en-CA, en-IE,
//     en-IN, en-NZ and en-ZA by the British ("in-form-ation"); de, de-AT,
//     de-CH and de-DE-1901 by the reformed spelling's ("Zu-cker"); text
//     without a language not at all.
func For(tag string) *Language {
	tag = strings.ToLower(strings.ReplaceAll(tag, "_", "-"))
	primary, rest, _ := strings.Cut(tag, "-")
	switch primary {
	case "en":
		if r := region(rest); r != "" && r != "us" {
			return enGB
		}
		return enUS
	case "de":
		return de1996
	case "fr":
		return fr
	case "es":
		return es
	case "it":
		return it
	case "pt":
		return pt
	case "nl":
		return nl
	}
	return nil
}

// region returns the region subtag of the subtags that follow a
// language's, "" for none: two letters or three digits, after an
// optional script of four letters (RFC 5646, 2.1).
func region(rest string) string {
	sub, rest, _ := strings.Cut(rest, "-")
	if len(sub) == 4 {
		sub, _, _ = strings.Cut(rest, "-")
	}
	if len(sub) == 2 || len(sub) == 3 && sub[0] >= '0' && sub[0] <= '9' {
		return sub
	}
	return ""
}

// Name returns the language's hyph-utf8 code: en-us, en-gb, de-1996, fr,
// es, it, pt or nl.
func (l *Language) Name() string { return l.name }

// Size returns the bytes the language's patterns hold once loaded.
func (l *Language) Size() int64 {
	return int64(len(l.data)) + 256 + 8*int64(len(l.others))
}

// Minimums returns the characters the language keeps before and after a
// hyphen by default, the hyphenmins its TeX source states for
// typesetting; 0, 0 when its patterns do not load.
func (l *Language) Minimums() (left, right int) {
	if !l.load() {
		return 0, 0
	}
	return l.left, l.right
}

// load reads the packed trie once and reports whether it is sound.
func (l *Language) load() bool {
	l.once.Do(func() { l.ok = l.parse() })
	return l.ok
}

// The packed form's magic and version, as cmd/gen-hyphenation writes
// them.
const (
	packedMagic   = "LHYP"
	packedVersion = 1
)

// parse reads the header of the packed trie and checks every offset and
// index the lookups follow, so that they never read past it.
func (l *Language) parse() bool {
	d := l.data
	if len(d) < 9 || d[:4] != packedMagic || d[4] != packedVersion || d[7] != 1 && d[7] != 2 {
		return false
	}
	l.left, l.right = int(d[5]), int(d[6])
	l.opWidth = int(d[7])
	k := int(d[8])
	p := 9
	if len(d) < p+4*k+4 {
		return false
	}
	prev := rune(-1)
	for i := range k {
		r := rune(l.u32(p + 4*i)) //nolint:gosec // compared with the previous rune and the Unicode range below
		if r <= prev || r > unicode.MaxRune {
			return false
		}
		prev = r
		code := byte(i + 1) // fits byte: k is a byte
		if r < 256 {
			l.latin[r] = code
		} else {
			l.others = append(l.others, symbol{r, code})
		}
	}
	if k < 255 {
		l.foreign = byte(k + 1)
	}
	p += 4 * k
	n := intconv.Clamp(l.u32(p))
	p += 4
	if n < 1 || n > len(d) || len(d) < p+2*(n+1)+(1+l.opWidth)*n+2 { // fits int: n <= len(d), the embedded patterns of one language, under 1 MiB
		return false
	}
	l.nodes, l.first = n, p
	p += 2 * (n + 1)
	l.labels = p
	p += n
	l.ops = p
	p += l.opWidth * n // fits int: n <= len(d), the embedded patterns of one language, under 1 MiB
	for i := range n {
		f, g := l.u16(l.first+2*i), l.u16(l.first+2*i+2)
		if f > g || f <= i || g > n {
			return false
		}
		if i > 0 && (d[l.labels+i] == 0 || int(d[l.labels+i]) > k) {
			return false
		}
	}
	if l.u16(l.first+2*n) != n {
		return false
	}
	l.nops = l.u16(p)
	p += 2
	if len(d) < p+2*(l.nops+1) {
		return false
	}
	l.offs = p
	p += 2 * (l.nops + 1)
	l.pool = p
	for i := range l.nops {
		if l.u16(l.offs+2*i) > l.u16(l.offs+2*i+2) {
			return false
		}
	}
	p += l.u16(l.offs + 2*l.nops)
	for i := range n {
		if l.op(i) > l.nops {
			return false
		}
	}
	if len(d) < p+2 {
		return false
	}
	l.nexc = l.u16(p)
	p += 2
	l.exc = p
	for range l.nexc {
		if p >= len(d) || p+1+int(d[p]) > len(d) {
			return false
		}
		p += 1 + int(d[p])
	}
	return p == len(d)
}

// u16 reads the little-endian uint16 at offset p of the data.
func (l *Language) u16(p int) int {
	return int(l.data[p]) | int(l.data[p+1])<<8
}

// op returns the index of the digit vector of trie node n, 0 for none.
func (l *Language) op(n int) int {
	if l.opWidth == 1 {
		return int(l.data[l.ops+n])
	}
	return l.u16(l.ops + 2*n)
}

// u32 reads the little-endian uint32 at offset p of the data.
func (l *Language) u32(p int) uint32 {
	return uint32(l.data[p]) | uint32(l.data[p+1])<<8 | uint32(l.data[p+2])<<16 | uint32(l.data[p+3])<<24
}

// code returns the code of r in the language's alphabet, 0 for none.
func (l *Language) code(r rune) byte {
	if r >= 0 && r < 256 {
		return l.latin[r]
	}
	k := sort.Search(len(l.others), func(i int) bool { return l.others[i].r >= r })
	if k < len(l.others) && l.others[k].r == r {
		return l.others[k].code
	}
	return 0
}

// child returns the child of trie node n along code c, 0 for none.
func (l *Language) child(n int, c byte) int {
	lo, hi := l.u16(l.first+2*n), l.u16(l.first+2*n+2)
	for i := lo; i < hi; i++ {
		switch lab := l.data[l.labels+i]; {
		case lab == c:
			return i
		case lab > c:
			return 0
		}
	}
	return 0
}

// Hyphenate appends to dst where word may break, in ascending order: k
// for a break after its first k characters, the line before it ending
// with a hyphen. left and right are the fewest characters kept before and
// after a break, the language's minimums when 0 or less.
//
// A word that the language's exception list holds breaks where the list
// says; any other where its patterns put an odd value (Liang, 1983).
// Letters compare case-folded. A word holding a character outside the
// patterns' alphabet, a digit among them, or longer than [MaxWord], does
// not break; with foreign set, a letter outside the alphabet counts as
// one that no pattern holds, the patterns around it still applying.
func (l *Language) Hyphenate(dst []int, word []rune, left, right int, foreign bool, s *Scratch) []int {
	n := len(word)
	if n > MaxWord || n < 2 || !l.load() {
		return dst
	}
	if left <= 0 {
		left = l.left
	}
	if right <= 0 {
		right = l.right
	}
	left, right = max(left, 1), max(right, 1)
	if left+right > n {
		return dst
	}
	dot := l.code('.')
	s.codes[0], s.codes[n+1] = dot, dot
	foreignSeen := false
	for i, r := range word {
		c := l.code(unicode.ToLower(r))
		if c == 0 && foreign && l.foreign != 0 && unicode.IsLetter(r) {
			c, foreignSeen = l.foreign, true
		}
		if c == 0 || c == dot {
			return dst
		}
		s.codes[i+1] = c
	}
	if !foreignSeen && l.exception(word, s) {
		for k := left; k <= n-right; k++ {
			if s.levels[k]&1 == 1 {
				dst = append(dst, k)
			}
		}
		return dst
	}
	lv := s.levels[:n+3]
	clear(lv)
	codes := s.codes[:n+2]
	for i := range codes {
		node := 0
		for j := i; j < len(codes); j++ {
			if node = l.child(node, codes[j]); node == 0 {
				break
			}
			op := l.op(node)
			if op == 0 {
				continue
			}
			lo, hi := l.u16(l.offs+2*(op-1)), l.u16(l.offs+2*op)
			for t := lo; t < hi && i+t-lo < len(lv); t++ {
				lv[i+t-lo] = max(lv[i+t-lo], l.data[l.pool+t])
			}
		}
	}
	// lv[k+1] is the value of the gap after the word's first k
	// characters: the leading dot takes position 0.
	for k := left; k <= n-right; k++ {
		if lv[k+1]&1 == 1 {
			dst = append(dst, k)
		}
	}
	return dst
}

// exception reports whether the exception list holds word, the codes of
// which s holds, and if so marks its breaks in s.levels: 1 after the
// characters a hyphen follows in the list, 0 elsewhere.
func (l *Language) exception(word []rune, s *Scratch) bool {
	p := l.exc
	n := len(word)
	for range l.nexc {
		size := int(l.data[p])
		e := l.data[p+1 : p+1+size]
		p += 1 + size
		if l.matches(e, n, s) {
			clear(s.levels[:n+1])
			k := 0
			for _, r := range e {
				if r == '-' {
					s.levels[k] = 1
					continue
				}
				k++
			}
			return true
		}
	}
	return false
}

// matches reports whether exception e, a word with hyphens, spells the
// n characters whose codes s holds.
func (l *Language) matches(e string, n int, s *Scratch) bool {
	k := 0
	for len(e) > 0 {
		r, size := utf8.DecodeRuneInString(e)
		e = e[size:]
		if r == '-' {
			continue
		}
		k++
		if k > n || l.code(r) != s.codes[k] {
			return false
		}
	}
	return k == n
}
