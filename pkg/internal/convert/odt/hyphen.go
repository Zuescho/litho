package odt

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/odf"
)

// hyphenation is the automatic hyphenation a text style asks for:
// fo:hyphenate, the fewest characters Writer keeps before and after a
// break (fo:hyphenation-remain-char-count, fo:hyphenation-push-char-count,
// which ODF takes from XSL 1.1, 7.10) and LibreOffice's extensions: the
// fewest characters a word holds (loext:hyphenation-word-char-count), and
// words in capitals and a paragraph's last word kept whole
// (loext:hyphenation-no-caps, loext:hyphenation-no-last-word). A count no
// style sets is 0, Writer's default ([writerHyphenDefaults]).
type hyphenation struct {
	on                 bool
	remain, push, word int
	noCaps, noLastWord bool
}

// The counts Writer takes where no style sets them: two characters before
// and after a break, words of five characters and more.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 prints a
//     paragraph that sets no count as one that sets fo:hyphenation-
//     remain-char-count and fo:hyphenation-push-char-count 2, byte for
//     byte; loext:hyphenation-word-char-count 12 leaves "international"
//     (13 letters) broken and "development" (11) whole.
const (
	writerHyphenRemain = 2
	writerHyphenPush   = 2
	writerHyphenWord   = 5
)

// maxHyphenCount caps a character count of automatic hyphenation.
// Anti-DoS guard, not spec-mandated: a count past the longest word the
// hyphenator reads (hyphenation.MaxWord) leaves every word whole, as the
// cap does.
const maxHyphenCount = 255

// maxHyphenLadder caps fo:hyphenation-ladder-count. Anti-DoS guard, not
// spec-mandated: a ladder longer than a page's lines limits nothing, and
// the style holds it in a byte.
const maxHyphenLadder = 255

// fold returns h with the text properties of layer laid over it.
func (h hyphenation) fold(layer odf.Props) hyphenation {
	count := func(name string, cur *int) {
		if v, ok := layer.Lookup(name); ok {
			if n, err := intconv.Atoi32(v); err == nil && n >= 0 {
				*cur = min(n, maxHyphenCount)
			}
		}
	}
	if v, ok := layer.Lookup("fo:hyphenate"); ok {
		h.on = v == "true"
	}
	count("fo:hyphenation-remain-char-count", &h.remain)
	count("fo:hyphenation-push-char-count", &h.push)
	count("loext:hyphenation-word-char-count", &h.word)
	if v, ok := layer.Lookup("loext:hyphenation-no-caps"); ok {
		h.noCaps = v == "true"
	}
	if v, ok := layer.Lookup("loext:hyphenation-no-last-word"); ok {
		h.noLastWord = v == "true"
	}
	return h
}

// apply sets on st the automatic hyphenation h asks for: hyphens: auto
// with Writer's counts and a line ending with U+002D HYPHEN-MINUS, or
// hyphens: manual, which breaks words at their soft hyphens alone.
//
// # Corpus evidence
//
//   - probe, odt: LibreOffice of gotenberg/gotenberg:9.10.3 ends each
//     line it hyphenates with U+002D in Liberation Serif, which also
//     draws U+2010.
//   - libreoffice/odt: of the 19 documents that turn fo:hyphenate on, the
//     references of five break a word at a line end by hyphenation, 34
//     breaks; the patterns hold every break of the 8 in English and
//     German (layout/tdf121658 "la-bor", "of-ficers"; odfexport/tdf121658
//     "Hafenvier-tel", "zahl-losen", "abge-wartet", "Auffor-derung";
//     layout/tdf123898 "ei-nem"; layout/Hyphenated-link "hyphen-ate"),
//     the other 26 being Czech (layout/fdo56797-2-min).
func (h hyphenation) apply(st *css.Style) {
	st.Hyphens = css.HyphensManual
	st.HyphenateLimitChars = css.HyphenateLimitChars{}
	st.HyphenateNoCaps, st.HyphenateNoLastWord = false, false
	if !h.on {
		return
	}
	st.Hyphens = css.HyphensAuto
	lim := css.HyphenateLimitChars{Word: uint8(h.word), Before: uint8(h.remain), After: uint8(h.push)} //nolint:gosec // at most maxHyphenCount, 255
	if lim.Word == 0 {
		lim.Word = writerHyphenWord
	}
	if lim.Before == 0 {
		lim.Before = writerHyphenRemain
	}
	if lim.After == 0 {
		lim.After = writerHyphenPush
	}
	st.HyphenateLimitChars = lim
	st.HyphenateNoCaps, st.HyphenateNoLastWord = h.noCaps, h.noLastWord
	st.HyphenateCharacter = css.HyphenateCharacter{Given: true, Text: "-"}
}
