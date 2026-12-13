package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// upstreamCommit is the commit of hyphenation/tex-hyphen the files come
// from.
const upstreamCommit = "5684c0f51c0b81133db2efbe60a408b4155a3ff5"

// language is one language the package hyphenates: its hyph-utf8 code,
// the minimums its TeX source's header states for typesetting, and
// whether hyph-utf8 ships an exception list for it.
type language struct {
	code        string
	left, right int
	exceptions  bool
}

// languages are the eight languages, in the order of the package's table.
var languages = []language{
	{code: "en-us", left: 2, right: 3, exceptions: true},
	{code: "en-gb", left: 2, right: 3, exceptions: true},
	{code: "de-1996", left: 2, right: 2},
	{code: "fr", left: 2, right: 2},
	{code: "es", left: 2, right: 2},
	{code: "it", left: 2, right: 2},
	{code: "pt", left: 2, right: 3, exceptions: true},
	{code: "nl", left: 2, right: 2, exceptions: true},
}

// digests are the SHA-256 digests of the files at upstreamCommit.
var digests = map[string]string{
	"hyph-en-us.pat.txt":   "0f57318b878b132547ae92db39a6e1d1cf2a05d9008874955d6ecb910007a463",
	"hyph-en-us.hyp.txt":   "5e785c27e151f878c312991d937b5582615b77737ab30bac413d5967d6aa21da",
	"hyph-en-gb.pat.txt":   "651b89b4a0d4051995db8586e81ab109a4c7395d7706c06483893ebab5af013b",
	"hyph-en-gb.hyp.txt":   "947b7b8e76f6a0d8ebe296178ff92ad624e4912ffbaaf59b26f81a395124e366",
	"hyph-de-1996.pat.txt": "0570839683e4843a6210b188e2a586fe06f2b6b73952ec8106a634209d735adb",
	"hyph-fr.pat.txt":      "fd40a89e9e8eb0784a0919e50378814843e44afa41c5beaf0a85f6562820f6c2",
	"hyph-es.pat.txt":      "7ae8fa8d6a61ea4111c4a0412d019b62e7c07a62673121d0b711c5bc08d8e00c",
	"hyph-it.pat.txt":      "ce650cffad4e81ecaf04591f3274a8ed909e82c587698c55e33b00e2aa7746de",
	"hyph-pt.pat.txt":      "37cab85eee09030843f74d7e34453422b69404491abb0d8fa61ad42539b22ee8",
	"hyph-pt.hyp.txt":      "5c093a9e48dc8f87624693f31b8da7d090ed1e6eeb07fce7bcfd5689d7f941a8",
	"hyph-nl.pat.txt":      "ac5795c1d6cd7027e6ec3a9e58e173789f999669e40ffd81755a4db7d3214165",
	"hyph-nl.hyp.txt":      "5902ba4d760815a51a972b6d05f514dde1842c16fa2859b907e2d299edbb3299",
}

// The packed form, which pkg/internal/hyphenation reads: the magic, the
// version, and the limits its fields take.
const (
	packedMagic   = "LHYP"
	packedVersion = 1
	// maxNodes is the most nodes a trie of uint16 child indexes holds.
	maxNodes = 1<<16 - 1
	// maxOps is the most distinct digit vectors a uint16 op index names,
	// 0 naming none.
	maxOps = 1<<16 - 1
	// maxSymbols is the most characters a byte label names, 0 naming
	// none.
	maxSymbols = 255
	// maxException is the most bytes one exception holds.
	maxException = 255
)

// maxFileBytes caps a source file. Anti-DoS guard for a build-time tool,
// not a format limit: the largest file, hyph-de-1996.pat.txt, holds
// 271,672 bytes.
const maxFileBytes = 4 << 20

func main() {
	dir := flag.String("dir", ".", "the package directory: patterns read from, packed and sources_gen.go written to")
	flag.Parse()
	if err := run(*dir); err != nil {
		fmt.Fprintln(os.Stderr, "gen-hyphenation:", err)
		os.Exit(1)
	}
}

// run packs every language and writes the digests.
func run(dir string) error {
	for _, l := range languages {
		pats, err := readSource(dir, "hyph-"+l.code+".pat.txt")
		if err != nil {
			return err
		}
		var exc []byte
		if l.exceptions {
			if exc, err = readSource(dir, "hyph-"+l.code+".hyp.txt"); err != nil {
				return err
			}
		}
		packed, err := pack(l, pats, exc)
		if err != nil {
			return fmt.Errorf("%s: %w", l.code, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "packed", l.code+".bin"), packed, 0o600); err != nil {
			return err
		}
	}
	src, err := sourcesGo()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "sources_gen.go"), src, 0o600)
}

// readSource reads a file of the patterns directory and checks its
// digest.
func readSource(dir, name string) ([]byte, error) {
	want, ok := digests[name]
	if !ok {
		return nil, fmt.Errorf("%s: no pinned digest", name)
	}
	data, err := os.ReadFile(filepath.Join(dir, "patterns", name))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("%s: past %d bytes", name, maxFileBytes)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("%s: digest %s, want %s", name, got, want)
	}
	return data, nil
}

// node is a node of the trie being built.
type node struct {
	children map[rune]*node
	// vec is the digit vector of the pattern ending here, nil for none.
	vec []byte
}

// errSource reports a source file the packer cannot read.
var errSource = errors.New("malformed source")

// pack builds the trie of the patterns and the exception list.
func pack(l language, pats, exc []byte) ([]byte, error) {
	root := &node{children: map[rune]*node{}}
	alphabet := map[rune]bool{}
	for f := range strings.FieldsSeq(string(pats)) {
		var letters []rune
		var vec []byte
		pending := byte(0)
		for _, r := range f {
			if r >= '0' && r <= '9' {
				pending = byte(r - '0')
				continue
			}
			vec = append(vec, pending)
			pending = 0
			letters = append(letters, r)
		}
		vec = append(vec, pending)
		if len(letters) == 0 {
			return nil, fmt.Errorf("pattern %q: %w", f, errSource)
		}
		n := root
		for _, r := range letters {
			if r != unicode.ToLower(r) {
				return nil, fmt.Errorf("pattern %q: upper case: %w", f, errSource)
			}
			alphabet[r] = true
			c := n.children[r]
			if c == nil {
				c = &node{children: map[rune]*node{}}
				n.children[r] = c
			}
			n = c
		}
		if n.vec != nil {
			return nil, fmt.Errorf("pattern %q twice: %w", f, errSource)
		}
		n.vec = vec
	}
	var excs []string
	for f := range strings.FieldsSeq(string(exc)) {
		for _, r := range f {
			if r != '-' {
				alphabet[unicode.ToLower(r)] = true
			}
		}
		if len(f) > maxException {
			return nil, fmt.Errorf("exception %q: %w", f, errSource)
		}
		excs = append(excs, strings.ToLower(f))
	}
	slices.Sort(excs)
	runes := make([]rune, 0, len(alphabet))
	for r := range alphabet {
		runes = append(runes, r)
	}
	slices.Sort(runes)
	if len(runes) > maxSymbols {
		return nil, fmt.Errorf("%d characters: %w", len(runes), errSource)
	}
	code := map[rune]byte{}
	for i, r := range runes {
		code[r] = byte(i + 1) //nolint:gosec // at most maxSymbols, checked above
	}
	// Number the nodes breadth first, each node's children in the order
	// of their codes: the children of a node are then consecutive and
	// first[n+1]-first[n] counts them.
	order := []*node{root}
	labels := []byte{0}
	first := []int{}
	for i := 0; i < len(order); i++ {
		n := order[i]
		first = append(first, len(order))
		keys := make([]rune, 0, len(n.children))
		for r := range n.children {
			keys = append(keys, r)
		}
		slices.SortFunc(keys, func(a, b rune) int { return int(code[a]) - int(code[b]) })
		for _, r := range keys {
			order = append(order, n.children[r])
			labels = append(labels, code[r])
		}
	}
	first = append(first, len(order))
	if len(order) > maxNodes {
		return nil, fmt.Errorf("%d nodes: %w", len(order), errSource)
	}
	opOf := map[string]int{}
	var vecs [][]byte
	ops := make([]int, len(order))
	for i, n := range order {
		if n.vec == nil {
			continue
		}
		k, ok := opOf[string(n.vec)]
		if !ok {
			vecs = append(vecs, n.vec)
			k = len(vecs)
			opOf[string(n.vec)] = k
		}
		if k > maxOps {
			return nil, fmt.Errorf("%d digit vectors: %w", k, errSource)
		}
		ops[i] = k
	}
	// An op index takes one byte when the language has at most 255
	// digit vectors, two when more.
	width := 1
	if len(vecs) > 255 {
		width = 2
	}
	var b bytes.Buffer
	b.WriteString(packedMagic)
	b.WriteByte(packedVersion)
	b.WriteByte(byte(l.left))  //nolint:gosec // a minimum of the languages table, 2 or 3
	b.WriteByte(byte(l.right)) //nolint:gosec // a minimum of the languages table, 2 or 3
	b.WriteByte(byte(width))
	b.WriteByte(byte(len(runes))) //nolint:gosec // at most maxSymbols, checked above
	le := binary.LittleEndian
	for _, r := range runes {
		b.Write(le.AppendUint32(nil, uint32(r))) //nolint:gosec // a rune of the file, valid UTF-8, under 0x110000
	}
	b.Write(le.AppendUint32(nil, uint32(len(order)))) //nolint:gosec // at most maxNodes, checked above
	for _, f := range first {
		b.Write(le.AppendUint16(nil, uint16(f))) //nolint:gosec // at most maxNodes, checked above
	}
	b.Write(labels)
	for _, k := range ops {
		if width == 1 {
			b.WriteByte(byte(k)) //nolint:gosec // width 1 holds at most 255 vectors
		} else {
			b.Write(le.AppendUint16(nil, uint16(k))) //nolint:gosec // at most maxOps, checked above
		}
	}
	b.Write(le.AppendUint16(nil, uint16(len(vecs)))) //nolint:gosec // at most maxOps, checked above
	off := 0
	b.Write(le.AppendUint16(nil, 0))
	for _, v := range vecs {
		off += len(v)
		if off > 1<<16-1 {
			return nil, fmt.Errorf("digit vectors past 65,535 bytes: %w", errSource)
		}
		b.Write(le.AppendUint16(nil, uint16(off))) //nolint:gosec // at most 65,535, checked above
	}
	for _, v := range vecs {
		b.Write(v)
	}
	b.Write(le.AppendUint16(nil, uint16(len(excs)))) //nolint:gosec // a few dozen words, under 65,536
	for _, e := range excs {
		if !utf8.ValidString(e) {
			return nil, fmt.Errorf("exception %q: %w", e, errSource)
		}
		b.WriteByte(byte(len(e))) //nolint:gosec // at most maxException, checked above
		b.WriteString(e)
	}
	return b.Bytes(), nil
}

// sourcesGo writes the Go source that records the commit and the digests.
func sourcesGo() ([]byte, error) {
	names := make([]string, 0, len(digests))
	for n := range digests {
		names = append(names, n)
	}
	slices.Sort(names)
	var b bytes.Buffer
	b.WriteString("// Code generated by cmd/gen-hyphenation; DO NOT EDIT.\n\npackage hyphenation\n\n")
	b.WriteString("// upstreamCommit is the commit of hyphenation/tex-hyphen the files under\n// patterns come from, unmodified.\n")
	fmt.Fprintf(&b, "const upstreamCommit = %q\n\n", upstreamCommit)
	b.WriteString("// sourceDigests are the SHA-256 digests of the files under patterns.\n")
	b.WriteString("var sourceDigests = [...]struct{ name, sha256 string }{\n")
	for _, n := range names {
		fmt.Fprintf(&b, "\t{%q, %q},\n", n, digests[n])
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}
