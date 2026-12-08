package text

import "github.com/go-text/typesetting/di"

// separatorRule says what the explicit embeddings, overrides and isolates
// in force at a paragraph separator inside a text do after it.
type separatorRule uint8

const (
	// separatorEnds ends them all (UAX #9, X8): each paragraph of the text
	// starts with none. [Levels] resolves a text by it.
	separatorEnds separatorRule = iota
	// separatorReopens closes them before the separator and opens them
	// again after it (CSS Writing Modes 3, 2.4.2): a forced paragraph
	// break inside an inline box keeps the box's direction on both sides.
	// A paragraph's layout resolves its text by it.
	separatorReopens
)

// explicitEntry is one valid entry of the directional status stack (UAX
// #9, X1): the opener that pushed it, an FSI written as the LRI or RLI it
// resolved to, and the embedding level it set.
type explicitEntry struct {
	opener rune
	level  int
}

// explicitState is the directional status stack of UAX #9, X1 to X8, at a
// point of a text: its valid entries above the paragraph's level, and the
// overflow counters of the openers past the deepest level (BD2). A text
// that go-text resolves in pieces carries it from the end of one piece to
// the start of the next as a prefix of openers ([explicitState.prefix]),
// so that a cut of litho's, or a paragraph separator under
// [separatorReopens], leaves the explicit levels and overrides as the
// whole text sets them.
type explicitState struct {
	stack                      []explicitEntry
	overflowIsolates, overflow int
}

// top returns the embedding level in force: that of the last valid entry,
// base when there is none.
func (s *explicitState) top(base int) int {
	if len(s.stack) == 0 {
		return base
	}
	return s.stack[len(s.stack)-1].level
}

// validIsolates counts the isolates of the stack.
func (s *explicitState) validIsolates() int {
	n := 0
	for _, e := range s.stack {
		if isIsolateOpener(e.opener) {
			n++
		}
	}
	return n
}

// isIsolateOpener reports an isolate initiator.
func isIsolateOpener(r rune) bool { return r == LRI || r == RLI || r == FSI }

// advance applies X2 to X7 to the characters of piece, a piece of the
// text that starts in state s, in a paragraph of level base. An FSI takes
// the direction of the first strong character of piece up to its PDI
// (X5c), the text go-text reads for it. A paragraph separator changes
// nothing here: the caller ends or keeps the state by its
// [separatorRule].
//
// The work is linear in piece but for the FSIs that open, each read up to
// its PDI: at most [maxDepth] of them are open at once, so the reading is
// bounded by maxDepth times the piece.
func (s *explicitState) advance(piece []rune, base int) {
	for i, c := range piece {
		switch c {
		case LRE, RLE, LRO, RLO, LRI, RLI, FSI:
			isolate := isIsolateOpener(c)
			rtl := c == RLE || c == RLO || c == RLI
			counting := s.overflowIsolates == 0 && s.overflow == 0
			if c == FSI && counting {
				rtl = paragraphDirection(isolated(piece[i+1:])) == di.DirectionRTL
			}
			opener := c
			if c == FSI {
				opener = LRI
				if rtl {
					opener = RLI
				}
			}
			l := nextEven(s.top(base))
			if rtl {
				l = nextOdd(s.top(base))
			}
			if l <= maxDepth && counting {
				s.stack = append(s.stack, explicitEntry{opener: opener, level: l})
				continue
			}
			if isolate {
				s.overflowIsolates++
			} else if s.overflowIsolates == 0 {
				s.overflow++
			}
		case PDI:
			switch {
			case s.overflowIsolates > 0:
				s.overflowIsolates--
			case s.validIsolates() == 0:
			default:
				s.overflow = 0
				for !isIsolateOpener(s.stack[len(s.stack)-1].opener) {
					s.stack = s.stack[:len(s.stack)-1]
				}
				s.stack = s.stack[:len(s.stack)-1]
			}
		case PDF:
			switch {
			case s.overflowIsolates > 0:
			case s.overflow > 0:
				s.overflow--
			case len(s.stack) > 0 && !isIsolateOpener(s.stack[len(s.stack)-1].opener):
				s.stack = s.stack[:len(s.stack)-1]
			}
		}
	}
}

// prefix appends to out the openers that put a paragraph in state s, for go-text to read before next, the piece that follows: each
// valid entry's opener, then as many overflowing embedding openers and
// overflowing isolate initiators as next can close, and one more of each
// kind, so that the counters stay above zero in next wherever they do in
// the whole text (X5a to X7). An opener overflows only from level 124 or
// 125, and no entry is popped while a counter is above zero, so the first
// overflowing opener, a left-to-right one, goes past [maxDepth] as the
// one it stands for did. The prefix holds at most maxDepth valid openers
// and two more than next holds PDFs and PDIs.
func (s *explicitState) prefix(out, next []rune) []rune {
	for _, e := range s.stack {
		out = append(out, e.opener)
	}
	if s.overflow == 0 && s.overflowIsolates == 0 {
		return out
	}
	pdfs, pdis := 0, 0
	for _, c := range next {
		switch c {
		case PDF:
			pdfs++
		case PDI:
			pdis++
		}
	}
	for range min(s.overflow, pdfs+1) {
		out = append(out, LRE)
	}
	for range min(s.overflowIsolates, pdis+1) {
		out = append(out, LRI)
	}
	return out
}

// reset ends every embedding, override and isolate (X8).
func (s *explicitState) reset() {
	s.stack = s.stack[:0]
	s.overflowIsolates, s.overflow = 0, 0
}

// nextEven and nextOdd return the least even and odd levels above l.
func nextEven(l int) int { return l + 2 - l%2 }
func nextOdd(l int) int  { return l + 1 + l%2 }

// isolated returns text up to the PDI that matches an isolate initiator
// just before it, for the direction of an FSI (UAX #9, X5c).
func isolated(text []rune) []rune {
	depth := 0
	for i, c := range text {
		switch c {
		case RLI, LRI, FSI:
			depth++
		case PDI:
			if depth == 0 {
				return text[:i]
			}
			depth--
		}
	}
	return text
}
