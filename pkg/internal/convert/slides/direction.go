package slides

import (
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/bidi"
)

// part is a stretch of one run's text that one row of its paragraph
// holds: a left-to-right row for [EmbedLeftToRight], a right-to-left
// row for [EmbedRightToLeft], numbers set as one left-to-right isolate
// inside the right-to-left row when numbers.
type part struct {
	text      string
	embedding Embedding
	numbers   bool
}

// maxUnitParts caps the parts [languageParts] cuts the runs of one
// language into. Anti-DoS guard, not spec-mandated: a run of Hebrew or
// Arabic holds a few Latin words and numbers; past the cap the runs are
// laid whole, each in its right-to-left isolate.
const maxUnitParts = 256

// The kinds of a character of a stretch of right-to-left runs, by the
// row it reads in.
const (
	kindLatin   = iota // a left-to-right row at the paragraph's level
	kindRTL            // the right-to-left row
	kindNumbers        // numbers read left to right in the right-to-left row
)

// The classes [languageParts] sorts a character into (UAX #9, Table 4).
const (
	classNeutral = iota
	classLatin   // L
	classRTL     // R, AL
	classNumber  // EN, with the ES, CS and ET W4 and W5 join to it
	classArabic  // AN
)

// unitChar is a character of a stretch of runs of one right-to-left
// language: its run, its byte offset in the run's text, its UAX #9
// class bc, the class [languageParts] sorts it into, for a number
// whether a left-to-right letter comes before it with no right-to-left
// letter between (W7), and its kind.
type unitChar struct {
	run, off int
	bc       bidi.Class
	class    uint8
	afterL   bool
	kind     uint8
	opening  bool
	closing  bool
}

// languageParts cuts runs, whose texts as laid are texts, into the parts
// PowerPoint lays them in, nil for a run it does not cut: each stretch of
// [EmbedRightToLeft] runs of one language (Run.Style.Lang, compared
// without case) that holds a left-to-right letter reads as one text, its
// left-to-right letters at the paragraph's level, as the paragraph's own
// text reads, and the rest right to left.
//
// In such a stretch, resolved as UAX #9 resolves a right-to-left
// embedding (W1 to W7, N1 and N2, the stretch's ends of the right-to-left
// direction):
//
//   - a left-to-right letter, and a neutral that resolves left to right
//     (between two left-to-right letters, or between one and a number
//     that W7 turns left to right, but for white space after the
//     number), reads in a left-to-right row;
//   - an opening bracket before a left-to-right letter, and a closing
//     bracket after one, read with the letters, and so does a pair of
//     brackets whose opening one does, with what it encloses, when it
//     encloses no right-to-left letter;
//   - the numbers that W7 turns left to right, the neutrals between two
//     of them, and the white space between one and a left-to-right
//     letter after it, read left to right as one group inside the
//     right-to-left row;
//   - every other character (right-to-left letters, numbers before any
//     left-to-right letter, the neutrals at the stretch's ends or beside
//     a right-to-left letter) reads in the right-to-left row, each run an
//     isolate in it.
//
// Runs of two right-to-left languages next to each other are two
// stretches: the left-to-right letters of one turn no number of the
// other left to right. A stretch holding no left-to-right letter is not
// cut.
//
// Not followed: PowerPoint for the web draws the left-to-right letters
// of a stretch that starts with an opening bracket ("(abc) 123",
// "(Hello) world.", "[abc] def") backwards, glyph by glyph, with the
// whole stretch right to left, and the brackets of a lone "(abc)" facing
// outwards; the letters read here as written, the brackets with them, as
// PowerPoint draws a stretch whose pair comes after its first letter
// ("abc (def) 123", "abc (123)").
//
// # Corpus evidence
//
//   - probe, pptx: pptbidi6-runs.pptx, printed by PowerPoint for the web
//     at 16:44 UTC on 6 December 2026, lays in left-to-right paragraphs,
//     after an en-US tag, the he-IL runs "abc: " and "05/12/2026 15:47"
//     as "abc: 05/12/2026 15:47", "abc: " and a he-IL datetime12 field
//     as "abc: 06/12/2026 16:44", "abc" and " 123" as "abc 123", the
//     ar-SA "abc " and "1448" as "abc 1448"; a fa-IR "abc: " before a
//     he-IL "05/12/2026 15:47" as "abc", "15:47 05/12/2026" and the
//     colon at the right; the he-IL runs "Hello 123", "Hello world 123.",
//     "123 abc", ". abc", "abc," and "1. abc" as "Hello 123", "Hello
//     world .123", " 123abc", " .abc", "abc," and " .1abc"; in a
//     paragraph marked rtl="1", "E " (en-US), "abc: " and "05/12/2026
//     15:47" (he-IL) as "05/12/2026 15:47" left of "E abc: ".
//   - probe, pptx: pptbidi5-languages.pptx, printed the same way at
//     08:00 UTC that day, lays a he-IL "Hello world." with its full stop
//     at its right.
//   - probe, pptx: pptbidi7-runs.pptx, printed by PowerPoint for the web
//     at 16:33 UTC on 7 December 2026, lays in paragraphs marked rtl="1",
//     after an en-US tag, the he-IL "abc 123 def" from the left as "def",
//     "123" against it, a space, "D abc "; the he-IL runs "abc: ",
//     "05/12/2026 15:47" and " def" as "def", the date and time, a
//     space, "abc: "; "123 abc" as "abc", a space, "123", "E ".
func languageParts(runs []Run, texts []string) [][]part {
	var out [][]part
	for k := 0; k < len(runs); {
		if !unitRun(&runs[k], texts[k]) {
			k++
			continue
		}
		lang, end := runs[k].Style.Lang, k
		var members []int
		for end < len(runs) {
			r := &runs[end]
			if texts[end] == "" && !r.Break {
				end++
				continue
			}
			if !unitRun(r, texts[end]) || !strings.EqualFold(r.Style.Lang, lang) {
				break
			}
			members = append(members, end)
			end++
		}
		if cut := cutUnit(members, texts); cut != nil {
			if out == nil {
				out = make([][]part, len(runs))
			}
			for i, m := range members {
				out[m] = cut[i]
			}
		}
		k = end
	}
	return out
}

// unitRun reports whether r, laid as text, is a run [languageParts]
// joins to a stretch.
func unitRun(r *Run, text string) bool {
	return r.Embedding == EmbedRightToLeft && !r.Break && r.Formula == nil && text != ""
}

// cutUnit cuts the stretch of runs members, whose texts are texts, into
// parts as [languageParts] states, one slice a member, nil when the
// stretch holds no left-to-right letter or needs more than
// [maxUnitParts] parts.
func cutUnit(members []int, texts []string) [][]part {
	n, latin := 0, false
	for _, m := range members {
		n += utf8.RuneCountInString(texts[m])
	}
	cs := make([]unitChar, 0, n)
	prev := uint8(classNeutral)
	for i, m := range members {
		for off, c := range texts[m] {
			p, _ := bidi.LookupRune(c)
			u := unitChar{run: i, off: off, bc: p.Class()}
			switch u.bc {
			case bidi.L:
				u.class, latin = classLatin, true
			case bidi.R, bidi.AL:
				u.class = classRTL
			case bidi.EN:
				u.class = classNumber
			case bidi.AN:
				u.class = classArabic
			case bidi.NSM:
				u.class = prev
			case bidi.ES, bidi.ET, bidi.CS, bidi.B, bidi.S, bidi.WS, bidi.ON, bidi.BN, bidi.Control,
				bidi.LRO, bidi.RLO, bidi.LRE, bidi.RLE, bidi.PDF, bidi.LRI, bidi.RLI, bidi.FSI, bidi.PDI:
				u.opening, u.closing = p.IsOpeningBracket(), p.IsBracket() && !p.IsOpeningBracket()
			}
			prev = u.class
			cs = append(cs, u)
		}
	}
	if !latin {
		return nil
	}
	joinNumbers(cs)
	// W7: a number after a left-to-right letter, with no right-to-left
	// letter between, reads left to right.
	strong := uint8(classRTL)
	for i := range cs {
		switch cs[i].class {
		case classLatin, classRTL:
			strong = cs[i].class
		case classNumber:
			cs[i].afterL = strong == classLatin
		}
	}
	resolveNeutrals(cs)
	return partsOf(cs, members, texts)
}

// joinNumbers gives the class of a number to the separators and
// terminators UAX #9 joins to one: a single European separator or common
// separator between two numbers (W4), and a sequence of terminators
// beside a number (W5).
func joinNumbers(cs []unitChar) {
	for i := 1; i+1 < len(cs); i++ {
		if (cs[i].bc == bidi.ES || cs[i].bc == bidi.CS) && cs[i-1].class == classNumber && cs[i+1].class == classNumber {
			cs[i].class = classNumber
		}
	}
	for i := 0; i < len(cs); {
		if cs[i].bc != bidi.ET {
			i++
			continue
		}
		j := i
		for j < len(cs) && cs[j].bc == bidi.ET {
			j++
		}
		if (i > 0 && cs[i-1].class == classNumber) || (j < len(cs) && cs[j].class == classNumber) {
			for k := i; k < j; k++ {
				cs[k].class = classNumber
			}
		}
		i = j
	}
}

// leftToRight reports whether c, a character that is not neutral, gives
// the neutrals beside it the left-to-right direction (N1: a number
// counts as right to left unless W7 turned it left to right).
func (c *unitChar) leftToRight() bool {
	return c.class == classLatin || (c.class == classNumber && c.afterL)
}

// resolveNeutrals sets the kind of every character of cs: a run of
// neutrals reads left to right between two characters that give that
// direction and right to left otherwise, the stretch's ends counting as
// right to left (N1, N2); brackets around left-to-right letters read
// with them; a left-to-right neutral between two left-to-right numbers,
// and white space between one and a left-to-right letter, reads with the
// numbers.
func resolveNeutrals(cs []unitChar) {
	for i := range cs {
		switch {
		case cs[i].class == classLatin:
			cs[i].kind = kindLatin
		case cs[i].class == classNumber && cs[i].afterL:
			cs[i].kind = kindNumbers
		case cs[i].class != classNeutral:
			cs[i].kind = kindRTL
		}
	}
	for i := 0; i < len(cs); {
		if cs[i].class != classNeutral {
			i++
			continue
		}
		j := i
		for j < len(cs) && cs[j].class == classNeutral {
			j++
		}
		before, after := i > 0 && cs[i-1].leftToRight(), j < len(cs) && cs[j].leftToRight()
		kind := uint8(kindRTL)
		if before && after {
			kind = kindLatin
			if cs[i-1].class == classNumber && (cs[j].class == classNumber || allSpace(cs[i:j])) {
				kind = kindNumbers
			}
		}
		for k := i; k < j; k++ {
			cs[k].kind = kind
			if kind == kindRTL && ((cs[k].opening && j < len(cs) && cs[j].class == classLatin) || (cs[k].closing && i > 0 && cs[i-1].class == classLatin)) {
				cs[k].kind = kindLatin
			}
		}
		i = j
	}
	pairBrackets(cs)
}

// allSpace reports whether every character of cs is white space, of
// bidi class WS.
func allSpace(cs []unitChar) bool {
	for i := range cs {
		if cs[i].bc != bidi.WS {
			return false
		}
	}
	return true
}

// maxBracketDepth caps the opening brackets [pairBrackets] keeps open,
// as UAX #9 BD16 does with its stack of 63. Anti-DoS guard, not
// spec-mandated beyond that clause: past it the pairing stops, the
// brackets keeping the kind their neighbours gave them.
const maxBracketDepth = 63

// pairBrackets lays a pair of brackets whose opening one reads left to
// right, and what they enclose, in the left-to-right row when they
// enclose no right-to-left letter (BD16, by nesting; N0): "abc (123)"
// keeps its brackets around the number in either paragraph.
func pairBrackets(cs []unitChar) {
	var open []int
	for i := range cs {
		switch {
		case cs[i].opening:
			if len(open) == maxBracketDepth {
				return
			}
			open = append(open, i)
		case cs[i].closing && len(open) > 0:
			o := open[len(open)-1]
			open = open[:len(open)-1]
			if cs[o].kind != kindLatin {
				continue
			}
			inner := cs[o+1 : i]
			if slices.ContainsFunc(inner, func(c unitChar) bool { return c.class == classRTL || c.class == classArabic }) {
				continue
			}
			for k := o + 1; k <= i; k++ {
				cs[k].kind = kindLatin
			}
		}
	}
}

// partsOf groups the characters cs of the stretch members into parts,
// one slice a member, nil past [maxUnitParts].
func partsOf(cs []unitChar, members []int, texts []string) [][]part {
	out := make([][]part, len(members))
	total := 0
	for i := 0; i < len(cs); {
		j := i
		for j < len(cs) && cs[j].run == cs[i].run && cs[j].kind == cs[i].kind {
			j++
		}
		total++
		if total > maxUnitParts {
			return nil
		}
		text := texts[members[cs[i].run]]
		end := len(text)
		if j < len(cs) && cs[j].run == cs[i].run {
			end = cs[j].off
		}
		p := part{text: text[cs[i].off:end], embedding: EmbedRightToLeft}
		switch cs[i].kind {
		case kindLatin:
			p.embedding = EmbedLeftToRight
		case kindNumbers:
			p.numbers = true
		}
		out[cs[i].run] = append(out[cs[i].run], p)
		i = j
	}
	return out
}
