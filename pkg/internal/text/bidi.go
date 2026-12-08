package text

import (
	"context"
	"unicode"

	gobidi "github.com/go-text/typesetting/bidi"
	"golang.org/x/text/unicode/bidi"
)

// The explicit directional formatting characters of UAX #9, 2.
const (
	LRE = '\u202a'
	RLE = '\u202b'
	PDF = '\u202c'
	LRO = '\u202d'
	RLO = '\u202e'
	LRI = '\u2066'
	RLI = '\u2067'
	FSI = '\u2068'
	PDI = '\u2069'
)

// maxBidiControls caps the explicit formatting characters one run opens
// or closes: 8. CSS opens at most two per inline box (isolate-override),
// and UAX #9 caps the embedding depth at 125 anyway (BD2). Anti-DoS
// guard, not spec-mandated.
const maxBidiControls = 8

// isOpener reports an explicit formatting character that opens an
// embedding, an override or an isolate.
func isOpener(r rune) bool {
	switch r {
	case LRE, RLE, LRO, RLO, LRI, RLI, FSI:
		return true
	}
	return false
}

// bidiInput returns the text the embedding levels resolve on: text with
// the explicit formatting characters each run opens and closes around its
// characters, an override run's LRO or RLO and PDF among them, and the
// index of every character of text in it.
func bidiInput(runs []ParagraphRun, text []rune, runOf []uint16) ([]rune, []int) {
	out := make([]rune, 0, len(text))
	at := make([]int, len(text))
	for i, c := range text {
		r := -1
		if i < len(runOf) {
			r = int(runOf[i])
		}
		first := i == 0 || i-1 < len(runOf) && int(runOf[i-1]) != r
		last := i == len(text)-1 || i+1 < len(runOf) && int(runOf[i+1]) != r
		if first && r >= 0 && r < len(runs) {
			out = appendControls(out, runs[r].Open, true)
			switch runs[r].Override {
			case LeftToRight:
				out = append(out, LRO)
			case RightToLeft:
				out = append(out, RLO)
			case DirectionAuto:
			}
		}
		at[i] = len(out)
		if r >= 0 && r < len(runs) && runs[r].Object != nil && runs[r].Object.Tab {
			c = '\t'
		}
		out = append(out, c)
		if last && r >= 0 && r < len(runs) {
			if runs[r].Override != DirectionAuto {
				out = append(out, PDF)
			}
			out = appendControls(out, runs[r].Close, false)
		}
	}
	return out, at
}

// appendControls appends the openers, or the closers, of cs to out, at
// most maxBidiControls of them.
func appendControls(out, cs []rune, open bool) []rune {
	for i, c := range cs {
		if i >= maxBidiControls {
			break
		}
		if isOpener(c) == open && (open || c == PDF || c == PDI) {
			out = append(out, c)
		}
	}
	return out
}

// maxDepth is the deepest embedding level of UAX #9 (BD2).
const maxDepth = 125

// maxBidiRunes caps the characters litho hands go-text's bidi algorithm
// in one call. Anti-DoS guard, not spec-mandated: go-text's
// bidi.Paragraph.Segment takes no context and is quadratic on some runs,
// a run of terminators (W5), of European numbers after a right-to-left
// letter (W7) or of numbers and separators, and of bracket pairs (N0). At
// 32,768 characters the worst of them takes under a second, so the time
// grows with the text's length, not its square, and a context check comes
// between two pieces. The value holds the longest text Excel lets a cell
// hold, 32,767 characters, in one piece. A paragraph of no
// right-to-left character and no explicit formatting character, nearly
// every one, never calls the algorithm for its levels.
//
// A longer text is resolved, and itemized, in pieces of at most
// maxBidiRunes characters, each cut after a space of its last
// [bidiCutSlack] characters when it has one: each piece is a paragraph of
// its own to the implicit rules (UAX #9, W1 to I2), so a character next
// to a cut may take another direction than in the whole paragraph, and
// shaping restarts at each cut. The embeddings, overrides and isolates in
// force at a cut stay in force after it.
//
// # Corpus evidence
//
//   - probe, txt: a Hebrew letter then 100,000 European digits took 4.5 s
//     in Segment; 80,000 characters of "1," after a Hebrew letter took
//     2.7 s, of "(a)" 0.76 s; 100,000 characters of Hebrew words took
//     8 ms (Apple silicon).
//   - probe, txt: at 32,768 characters the digits took 0.72 s, "1," 0.68 s,
//     "#" 0.28 s, "(a)" 0.23 s on a loaded machine; the levels of 2^20
//     characters of "(a)" after a Hebrew letter took 5.2 s in pieces.
//   - litho/xlsx: text_overflow holds a cell of 32,767 characters, which
//     pieces of 16,384 cut.
const maxBidiRunes = 1 << 15

// bidiCutSlack is how far back from [maxBidiRunes] a cut looks for a
// space.
const bidiCutSlack = 1024

// bidiCut returns the end of the piece of text[start:end] that starts at
// start: end when the rest fits [maxBidiRunes], else just after the last
// space of the piece's last [bidiCutSlack] characters, else before the
// character that starts a grapheme closest to maxBidiRunes.
func bidiCut(text []rune, start, end int) int {
	if end-start <= maxBidiRunes {
		return end
	}
	limit := start + maxBidiRunes
	for i := limit - 1; i >= limit-bidiCutSlack; i-- {
		if unicode.IsSpace(text[i]) {
			return i + 1
		}
	}
	cut := limit
	for cut > start+1 && continuesGrapheme(text[cut]) {
		cut--
	}
	return cut
}

// paragraphEnd returns the end of the first paragraph of text[start:end]:
// just after its first character of class B (UAX #9, Table 4, and P1),
// end when it holds none. go-text resolves the text up to the first
// paragraph separator alone, so each paragraph is resolved apart.
func paragraphEnd(text []rune, start, end int) int {
	for i := start; i < end; i++ {
		if paragraphSeparator(text[i]) {
			return i + 1
		}
	}
	return end
}

// paragraphSeparator reports a character of bidi class B (UAX #9, Table
// 4).
func paragraphSeparator(r rune) bool {
	switch r {
	case '\n', '\r', '\u001c', '\u001d', '\u001e', '\u0085', '\u2029':
		return true
	}
	return false
}

// needsBidi reports whether the paragraph text of base direction base
// may hold a level other than 0: a right-to-left base, a character of
// class R, AL or AN, or an explicit embedding, override or isolate.
// Without one every character resolves to level 0 (UAX #9, X1 to I2), and
// go-text's algorithm has nothing to say.
func needsBidi(text []rune, base Direction) bool {
	if base == RightToLeft {
		return true
	}
	for _, c := range text {
		if isOpener(c) {
			return true
		}
		if c < 0x0590 {
			// Below Hebrew no character is of class R, AL or AN.
			continue
		}
		p, _ := bidi.LookupRune(c)
		if cl := p.Class(); cl == bidi.R || cl == bidi.AL || cl == bidi.AN {
			return true
		}
	}
	return false
}

// resolveLevels resolves the embedding level of each character of the
// paragraph (UAX #9, X1 to I2, and L1 but for the white space at the end
// of a line) whose base direction is base, from the bidi text bidiInput
// built and the index of each character in it, the embeddings, overrides
// and isolates in force at a paragraph separator ended or reopened after
// it by rule. ctx's error stops it between two pieces of [maxBidiRunes].
//
// The levels are go-text's: its algorithm resolves the weak and neutral
// types of each isolating run sequence (BD13, X10), so a number or a
// neutral after an isolate looks past the isolate's content to the text
// before it. go-text gives a character that X9 removes the level of the
// character before it.
func resolveLevels(ctx context.Context, bidiText []rune, at []int, base Direction, rule separatorRule) ([]int8, error) {
	levels, _, err := resolveLevelsAndBoundaries(ctx, bidiText, at, base, rule)
	return levels, err
}

// resolveLevelsAndBoundaries is [resolveLevels], with the level of the
// isolate controls before each character: bounds[i] is the lowest
// resolved level of the isolate initiators and PDIs (UAX #9, X5a to X6a)
// that bidiText holds between character i-1 and character i, -1 where it
// holds none. bounds is nil when bidiText holds no isolate control.
//
// The controls are not characters of the paragraph's text, but L2 orders
// them as characters of their level: an initiator or a PDI takes the
// level of the embedding around its isolate, and as a neutral (class NI)
// is resolved like one, one level up where W1 to I2 give it the other
// direction. Between the isolate's content and what follows it, that
// level breaks the sequences L2 reverses. The controls of embeddings and
// overrides need no such level: X9 removes them, and L2 orders the
// characters left.
//
// go-text applies L1 to each piece it resolves as to one line: a segment
// separator, a tab among them, takes the paragraph's level, and so does
// the white space before it, so that the text on either side of it orders
// as separate segments; so do the white space and isolate controls at the
// end of the paragraph. The white space at the end of the other lines
// hangs or is removed as CSS Text 3, 4.1 says.
//
// go-text starts each piece it resolves with no embedding, override or
// isolate open. The state at the end of a piece ([explicitState]) is
// opened again before the next as a prefix of openers, whose levels are
// dropped: across a cut of [maxBidiRunes], which no rule of UAX #9 makes,
// always; across a paragraph separator under [separatorReopens]. A text
// of one piece, nearly every one, builds no state.
func resolveLevelsAndBoundaries(ctx context.Context, bidiText []rune, at []int, base Direction, rule separatorRule) ([]int8, []int8, error) {
	def := gobidi.LeftToRight
	var baseLevel int8
	if base == RightToLeft {
		def, baseLevel = gobidi.RightToLeft, 1
	}
	levels := make([]int8, len(bidiText))
	for i := range levels {
		levels[i] = baseLevel
	}
	if needsBidi(bidiText, base) {
		var (
			bp    gobidi.Paragraph
			state explicitState
			input []rune
		)
		for start := 0; start < len(bidiText); {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			end := paragraphEnd(bidiText, start, bidiCut(bidiText, start, len(bidiText)))
			piece := bidiText[start:end]
			input = state.prefix(input[:0], piece)
			skip := len(input)
			if skip > 0 {
				input = append(input, piece...)
			} else {
				input = piece
			}
			res := bp.Segment(input, def)
			for i := range res.NumRuns() {
				r := res.Run(i)
				lv := int8(min(max(int(r.Level), 0), maxDepth+1)) //nolint:gosec // at most 126
				for k := max(r.Start, skip); k < min(r.End, len(input)); k++ {
					levels[start+k-skip] = lv
				}
			}
			if end < len(bidiText) {
				if rule == separatorEnds && paragraphSeparator(bidiText[end-1]) {
					state.reset()
				} else {
					state.advance(piece, int(baseLevel))
				}
			}
			if skip == 0 {
				input = nil
			}
			start = end
		}
	}
	out := make([]int8, len(at))
	for i, k := range at {
		if k >= 0 && k < len(bidiText) {
			out[i] = levels[k]
		}
	}
	return out, isolateBounds(bidiText, at, levels), nil
}

// isolateBounds returns, for each character of bidiText at its index in
// at, the lowest resolved level of the isolate controls just before it
// ([resolveLevelsAndBoundaries]), nil when bidiText holds none. levels is
// the resolved level of each character of bidiText.
func isolateBounds(bidiText []rune, at []int, levels []int8) []int8 {
	var bounds []int8
	prev := 0
	for i, k := range at {
		if k < 0 || k >= len(bidiText) {
			continue
		}
		lowest := int8(-1)
		for j := prev; j < k; j++ {
			switch bidiText[j] {
			case LRI, RLI, FSI, PDI:
				if lowest < 0 || levels[j] < lowest {
					lowest = levels[j]
				}
			}
		}
		prev = k + 1
		if lowest < 0 {
			continue
		}
		if bounds == nil {
			bounds = make([]int8, len(at))
			for b := range bounds {
				bounds[b] = -1
			}
		}
		bounds[i] = lowest
	}
	return bounds
}
