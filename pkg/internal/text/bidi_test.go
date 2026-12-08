package text

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	gobidi "github.com/go-text/typesetting/bidi"
	"github.com/go-text/typesetting/di"
)

func TestShape_ExplicitEmbeddings(t *testing.T) {
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "hebrew.ttf", data: testHebrew()})...)
	s := style()
	tests := []struct {
		name string
		runs []ParagraphRun
		base Direction
		want string
	}{
		// Without an isolate, the Hebrew and the A that follows it in a
		// right-to-left context reorder together.
		{"embedding", []ParagraphRun{{Text: "C ", Style: s}, {Text: "אב A", Style: s, Open: []rune{RLE}, Close: []rune{PDF}}}, LeftToRight, "C A בא"},
		{"isolate", []ParagraphRun{{Text: "C ", Style: s}, {Text: "אב A", Style: s, Open: []rune{RLI}, Close: []rune{PDI}}}, LeftToRight, "C A בא"},
		{"override", []ParagraphRun{{Text: "AB ", Style: s}, {Text: "BC", Style: s, Open: []rune{RLO}, Close: []rune{PDF}}}, LeftToRight, "AB CB"},
		{"left-to-right isolate in right-to-left", []ParagraphRun{{Text: "א ", Style: s}, {Text: "AB C", Style: s, Open: []rune{LRI}, Close: []rune{PDI}}}, RightToLeft, "AB C א"},
		{"first strong isolate", []ParagraphRun{{Text: "AB ", Style: s}, {Text: "אב", Style: s, Open: []rune{FSI}, Close: []rune{PDI}}}, LeftToRight, "AB בא"},
		{"number after right-to-left letters", []ParagraphRun{{Text: "AB אב 12", Style: s}}, LeftToRight, "AB 12 בא"},
		{"number in a right-to-left isolate", []ParagraphRun{{Text: "AB ", Style: s}, {Text: "1,2 אב", Style: s, Open: []rune{RLI}, Close: []rune{PDI}}, {Text: " C", Style: s}}, LeftToRight, "AB בא 1,2 C"},
		{"number after left-to-right letters", []ParagraphRun{{Text: "אב AB 12", Style: s}}, RightToLeft, "AB 12 בא"},
		{"unclosed and stray controls", []ParagraphRun{{Text: "AB", Style: s, Close: []rune{PDI, 'x'}}, {Text: "C", Style: s, Open: []rune{'y', RLI}}}, LeftToRight, "ABC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := shape(t, f, tt.runs, ParagraphOptions{Direction: tt.base})
			if got := spanText(p.Line(0, p.Len(), false)); got != tt.want {
				t.Errorf("visual order %q, want %q", got, tt.want)
			}
		})
	}
}

// TestShape_IsolateBoundariesSeparate locks that an isolate's initiator
// and its PDI order as characters of the level around the isolate (UAX
// #9, X5a to X6a and L2): an isolate followed by an embedding of the
// other direction at a deeper level reads apart from it, not reversed
// with it, though neither control is drawn.
func TestShape_IsolateBoundariesSeparate(t *testing.T) {
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "hebrew.ttf", data: testHebrew()})...)
	s := style()
	tests := []struct {
		name string
		runs []ParagraphRun
		base Direction
		want string
	}{
		// Levels: the isolate's content 2, its controls 1, the
		// embedding's content 3 and its digits 4. L2 reverses the line at
		// level 1 with the PDI in it, which keeps the isolate at the
		// right.
		{"left-to-right isolate, then a right-to-left embedding", []ParagraphRun{
			{Text: "AB: ", Style: s, Open: []rune{LRI}, Close: []rune{PDI}},
			{Text: "1 2", Style: s, Open: []rune{RLE}, Close: []rune{PDF}},
		}, RightToLeft, "2 1AB: "},
		// Levels: the isolate's content 1, its controls 0, the
		// embedding's content 2.
		{"right-to-left isolate, then a left-to-right embedding", []ParagraphRun{
			{Text: "אב: ", Style: s, Open: []rune{RLI}, Close: []rune{PDI}},
			{Text: "A B", Style: s, Open: []rune{LRE}, Close: []rune{PDF}},
		}, LeftToRight, " :באA B"},
		// Two left-to-right isolates in a row read as two pieces of the
		// right-to-left paragraph, the first at the right, though they
		// shape as one item.
		{"two left-to-right isolates in a row", []ParagraphRun{
			{Text: "AB", Style: s, Open: []rune{LRI}, Close: []rune{PDI}},
			{Text: "C", Style: s, Open: []rune{LRI}, Close: []rune{PDI}},
		}, RightToLeft, "CAB"},
		// The controls of an embedding are removed (X9): the embeddings
		// beside each other at levels 2 and 3 reverse together.
		{"left-to-right embedding, then a right-to-left embedding", []ParagraphRun{
			{Text: "AB: ", Style: s, Open: []rune{LRE}, Close: []rune{PDF}},
			{Text: "1 2", Style: s, Open: []rune{RLE}, Close: []rune{PDF}},
		}, RightToLeft, "AB: 2 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := shape(t, f, tt.runs, ParagraphOptions{Direction: tt.base})
			if got := spanText(p.Line(0, p.Len(), false)); got != tt.want {
				t.Errorf("visual order %q, want %q", got, tt.want)
			}
		})
	}
}

func TestShape_IsolateSkippedForBaseDirection(t *testing.T) {
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "hebrew.ttf", data: testHebrew()})...)
	p := shape(t, f, []ParagraphRun{{Text: "אב", Style: style(), Open: []rune{LRI}, Close: []rune{PDI}}, {Text: " A", Style: style()}}, ParagraphOptions{})
	if p.Direction() != LeftToRight {
		t.Errorf("direction %d, want left to right: an isolate's characters do not set it (UAX #9, P2)", p.Direction())
	}
}

// TestResolveLevels_Linear pins that the levels of a paragraph cost time
// linear in its length when it holds long runs of the characters whose
// rules look past themselves: European terminators (W5) and European
// numbers (W7) after a right-to-left letter, and first strong isolates
// (X5c), each resolved in pieces of [maxBidiRunes].
func TestResolveLevels_Linear(t *testing.T) {
	t.Parallel()
	if raceEnabled {
		t.Skip("the race detector slows go-text's algorithm thirtyfold")
	}
	const n = MaxLayoutRunes / 4
	for _, tc := range []struct {
		name string
		unit string
	}{
		{"terminators", "#"},
		{"numbers", "1"},
		{"unclosed first strong isolates", string(FSI) + "a"},
	} {
		text := []rune("א" + strings.Repeat(tc.unit, n/utf8.RuneCountInString(tc.unit)))
		start := time.Now()
		if _, err := resolveLevels(t.Context(), text, identity(len(text)), LeftToRight); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: the levels of %d characters resolve in %v", tc.name, len(text), d)
		}
	}
}

// TestLevels_Terminators pins rule W5 of UAX #9 on sequences of European
// terminators after a right-to-left letter in a left-to-right paragraph:
// a sequence next to a European number on either side joins it (W5) and
// sits two levels up with it (W7, I1); one between other characters turns
// to a neutral (W6) and takes the direction around it (N1, N2).
func TestLevels_Terminators(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text string
		want string
	}{
		{"א##1", "1222"},
		{"א1##", "1222"},
		{"א#a#", "1000"},
		{"א#1#ב##1", "12221222"},
		{"א1#,#", "12200"},
		{"א##", "100"},
	} {
		got, err := Levels(t.Context(), []rune(tc.text), LeftToRight)
		if err != nil {
			t.Fatal(err)
		}
		if s := levelString(got); s != tc.want {
			t.Errorf("Levels(%q) = %s, want %s", tc.text, s, tc.want)
		}
	}
}

// identity returns the index of each of n characters in a bidi text that
// holds them alone.
func identity(n int) []int {
	at := make([]int, n)
	for i := range at {
		at[i] = i
	}
	return at
}

// TestNeedsBidi pins the paragraphs whose levels go-text's algorithm
// resolves: a right-to-left base, letter or Arabic number, or an explicit
// embedding, override or isolate of either direction; not terminators,
// numbers or brackets alone.
func TestNeedsBidi(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text string
		base Direction
		want bool
	}{
		{"abc #1, (x) % ε ж", LeftToRight, false},
		{string(LRE) + "12" + string(PDF), LeftToRight, true},
		{string(LRI) + "ab" + string(PDI), LeftToRight, true},
		{"abc", RightToLeft, true},
		{"abc ש", LeftToRight, true},
		{"abc ع", LeftToRight, true},
		{"abc ١", LeftToRight, true},
		{"abc ‏", LeftToRight, true},
		{string(RLI) + "a" + string(PDI), LeftToRight, true},
	} {
		if got := needsBidi([]rune(tc.text), tc.base); got != tc.want {
			t.Errorf("needsBidi(%q, %v) = %v, want %v", tc.text, tc.base, got, tc.want)
		}
	}
}

// TestResolveLevels_LeftToRightSkipsTheAlgorithm checks that a paragraph
// needsBidi passes resolves as go-text resolves it: every character at
// level 0, terminators, numbers and brackets included.
func TestResolveLevels_LeftToRightSkipsTheAlgorithm(t *testing.T) {
	t.Parallel()
	text := []rune("a #1, (b) c 2% d")
	if needsBidi(text, LeftToRight) {
		t.Fatalf("needsBidi(%q) = true", string(text))
	}
	got, err := resolveLevels(t.Context(), text, identity(len(text)), LeftToRight)
	if err != nil {
		t.Fatal(err)
	}
	var bp gobidi.Paragraph
	res := bp.Segment(text, gobidi.LeftToRight)
	for i := range res.NumRuns() {
		r := res.Run(i)
		for k := r.Start; k < r.End; k++ {
			if int(got[k]) != int(r.Level) {
				t.Errorf("character %d %q at level %d, go-text %d", k, text[k], got[k], r.Level)
			}
		}
	}
}

// TestBidiCut checks the pieces a long text is resolved in: none longer
// than maxBidiRunes, each ending after a space when its last characters
// hold one, together the whole text.
func TestBidiCut(t *testing.T) {
	t.Parallel()
	text := []rune(strings.Repeat("abcdefg ", 3*maxBidiRunes/8) + strings.Repeat("x", 2*maxBidiRunes))
	start := 0
	for start < len(text) {
		end := bidiCut(text, start, len(text))
		if end <= start || end-start > maxBidiRunes {
			t.Fatalf("piece [%d, %d)", start, end)
		}
		if end < len(text) && end-start > maxBidiRunes-bidiCutSlack && text[end-1] != ' ' && strings.ContainsRune(string(text[end-bidiCutSlack:end]), ' ') {
			t.Errorf("piece [%d, %d) ends on %q with a space in its last characters", start, end, text[end-1])
		}
		start = end
	}
	if start != len(text) {
		t.Errorf("the pieces end at %d of %d", start, len(text))
	}
}

// TestResolveLevels_Pieces checks a right-to-left paragraph longer than
// maxBidiRunes: Hebrew words then European digits resolve in pieces, the
// letters at level 1 and the digits at level 2 as in one paragraph, and a
// cancelled context stops the resolution with its error.
func TestResolveLevels_Pieces(t *testing.T) {
	t.Parallel()
	text := []rune(strings.Repeat("שלום ", maxBidiRunes/2) + "12")
	got, err := resolveLevels(t.Context(), text, identity(len(text)), LeftToRight)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got); got[0] != 1 || got[n-6] != 1 || got[n-2] != 2 || got[n-1] != 2 {
		t.Errorf("levels %d, %d, %d, %d, want 1, 1, 2, 2", got[0], got[n-6], got[n-2], got[n-1])
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := resolveLevels(ctx, text, identity(len(text)), LeftToRight); !errors.Is(err, context.Canceled) {
		t.Errorf("resolveLevels on a cancelled context = %v, want context.Canceled", err)
	}
}

// levelString writes each level of levels as a digit.
func levelString(levels []int8) string {
	var b strings.Builder
	for _, l := range levels {
		b.WriteByte(byte('0' + l))
	}
	return b.String()
}

// TestLevels_IsolatingRunSequences pins the rules of UAX #9 that read
// across an isolate: the text before and after an isolate is one
// isolating run sequence (BD13, X10), which skips the isolate's content,
// so the weak, bracket and neutral rules look past the isolate, and an
// isolate's own sequence starts from the level around it. The isolate
// controls are characters of the outer sequence, of class NI.
func TestLevels_IsolatingRunSequences(t *testing.T) {
	t.Parallel()
	const (
		lri = string(LRI)
		rli = string(RLI)
		pdi = string(PDI)
	)
	for _, tc := range []struct {
		name string
		text string
		base Direction
		want string
	}{
		// W7 finds the Hebrew letter before the isolate, not the Latin
		// letter in it: the digit stays a European number, two levels up
		// (I1). The neutrals beside the isolate sit between two
		// right-to-left types (N1).
		{"W7 past a left-to-right isolate", "א " + lri + "a" + pdi + " 1", LeftToRight, "1112112"},
		// In a right-to-left paragraph W7 finds the Latin letter before a
		// right-to-left isolate: the digit turns left to right.
		{"W7 past a right-to-left isolate", "a " + rli + "א" + pdi + " 1", RightToLeft, "2223222"},
		// W2 finds the Arabic letter before the isolate: the digits are
		// Arabic numbers, which W4 joins only by a common separator, so
		// the plus sign is a neutral between them (N1).
		{"W2 and W4 past an isolate", "ع " + lri + "a" + pdi + " 1+2", LeftToRight, "111211212"},
		// A European number after a Hebrew letter joins a plus sign
		// between two of them (W4).
		{"W4 after a Hebrew letter past an isolate", "א " + lri + "a" + pdi + " 1+2", LeftToRight, "111211222"},
		// W1: a nonspacing mark after a PDI is a neutral, not the type of
		// the isolate's last letter.
		{"W1 after a PDI", "א " + lri + "a" + pdi + "\u0300", RightToLeft, "111211"},
		// N0: a bracket pair around an isolate holds no strong type of the
		// sequence, so N1 resolves the brackets with the other neutrals.
		{"N0 skips the isolate's content", "א (" + lri + "a" + pdi + ") 1", LeftToRight, "111121112"},
		// An isolate with no PDI ends the outer sequence, whose eos then
		// comes from the paragraph level (X10); the isolate's sequence
		// starts at its own level (sos left to right), so W7 turns its
		// digit left to right.
		{"unclosed isolate", "א " + lri + "1", LeftToRight, "1002"},
		// An embedding with no content leaves no level run (X9): the digit
		// after it follows the Hebrew letter before it.
		{"empty embedding", "א" + string(LRE) + string(PDF) + " 1", LeftToRight, "11112"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Levels(t.Context(), []rune(tc.text), tc.base)
			if err != nil {
				t.Fatal(err)
			}
			if s := levelString(got); s != tc.want {
				t.Errorf("Levels(%+q) = %s, want %s", tc.text, s, tc.want)
			}
		})
	}
}

// TestLevels_Conformance checks the levels of a sample of Unicode's
// conformance data for the algorithm (testdata/bidi-conformance.txt),
// weighted to isolates: every character's level but those X9 removes,
// the paragraph's direction found by P2 and P3 where the case asks for it.
func TestLevels_Conformance(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("testdata", "bidi-conformance.txt"))
	if err != nil {
		t.Fatal(err)
	}
	cases := 0
	for n, line := range strings.Split(string(data), "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		fields := strings.Split(line, ";")
		if len(fields) != 3 {
			t.Fatalf("line %d: %d fields", n+1, len(fields))
		}
		var text []rune
		for _, h := range strings.Fields(fields[0]) {
			v, err := strconv.ParseUint(h, 16, 32)
			if err != nil {
				t.Fatalf("line %d: %v", n+1, err)
			}
			text = append(text, rune(v))
		}
		base := LeftToRight
		switch fields[1] {
		case "1":
			base = RightToLeft
		case "2":
			if paragraphDirection(text) == di.DirectionRTL {
				base = RightToLeft
			}
		}
		want := strings.Fields(fields[2])
		got, err := Levels(t.Context(), text, base)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) != len(got) {
			t.Fatalf("line %d: %d levels for %d characters", n+1, len(want), len(got))
		}
		for i, w := range want {
			if w != "x" && w != strconv.Itoa(int(got[i])) {
				t.Errorf("line %d (%s): levels %v", n+1, line, got)
				break
			}
		}
		cases++
	}
	if cases < 200 {
		t.Errorf("%d cases read", cases)
	}
}
