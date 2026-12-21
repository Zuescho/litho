package text

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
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
// (X5c), each resolved in pieces of [maxBidiRunes]. The time of a
// paragraph eight times shorter is the unit: linear work takes about 8 of
// them, quadratic work 64, so the bound of 24 holds on a slow or emulated
// machine as on a fast one.
func TestResolveLevels_Linear(t *testing.T) {
	t.Parallel()
	if raceEnabled {
		t.Skip("the race detector slows go-text's algorithm thirtyfold")
	}
	const n = MaxLayoutRunes / 4
	resolve := func(unit string, n int) time.Duration {
		text := []rune("א" + strings.Repeat(unit, n/utf8.RuneCountInString(unit)))
		start := time.Now()
		if _, err := resolveLevels(t.Context(), text, identity(len(text)), LeftToRight, separatorReopens); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	for _, tc := range []struct {
		name string
		unit string
	}{
		{"terminators", "#"},
		{"numbers", "1"},
		{"unclosed first strong isolates", string(FSI) + "a"},
	} {
		unit := resolve(tc.unit, n/8)
		if d := resolve(tc.unit, n); d > 24*unit+50*time.Millisecond {
			t.Errorf("%s: the levels of %d characters resolve in %v, %d characters in %v", tc.name, n, d, n/8, unit)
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
	got, err := resolveLevels(t.Context(), text, identity(len(text)), LeftToRight, separatorReopens)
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
	got, err := resolveLevels(t.Context(), text, identity(len(text)), LeftToRight, separatorReopens)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got); got[0] != 1 || got[n-6] != 1 || got[n-2] != 2 || got[n-1] != 2 {
		t.Errorf("levels %d, %d, %d, %d, want 1, 1, 2, 2", got[0], got[n-6], got[n-2], got[n-1])
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := resolveLevels(ctx, text, identity(len(text)), LeftToRight, separatorReopens); !errors.Is(err, context.Canceled) {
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

// TestLevels_ParagraphSeparators pins what the embeddings, overrides and
// isolates in force at a paragraph separator inside a text do after it:
// [Levels] ends them (UAX #9, X8), the paragraph layout closes them before
// the separator and opens them again after it (CSS Writing Modes 3,
// 2.4.2), an FSI as the direction it resolved to (X5c).
func TestLevels_ParagraphSeparators(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		text    string
		ends    string
		reopens string
	}{
		// The override sets abc right to left (X6); after the line feed
		// def is left to right under X8 and right to left again under
		// CSS. The PDF that ends the text takes the paragraph's level
		// (L1).
		{"override", string(RLO) + "abc\ndef" + string(PDF), "011100000", "011101110"},
		// Left-to-right letters in a right-to-left embedding sit one level
		// up (I2).
		{"embedding", string(RLE) + "abc\ndef" + string(PDF), "022200000", "022202220"},
		// The PDI ends the text and takes the paragraph's level (L1).
		{"isolate", string(RLI) + "abc\ndef" + string(PDI), "022200000", "022202220"},
		// The FSI resolves right to left from the Hebrew letter before the
		// separator; reopened as an RLI, its isolate sets the exclamation
		// mark after the Latin letter right to left (N1 with eos R), where
		// an FSI read again would resolve left to right from the letter.
		{"first strong isolate", string(FSI) + "א\na!" + string(PDI), "010000", "010210"},
		// A paragraph separator other than the line feed.
		{"paragraph separator", string(RLO) + "ab cd" + string(PDF), "0110000", "0110110"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			text := []rune(tc.text)
			ends, err := Levels(t.Context(), text, LeftToRight)
			if err != nil {
				t.Fatal(err)
			}
			if s := levelString(ends); s != tc.ends {
				t.Errorf("Levels(%+q) = %s, want %s", tc.text, s, tc.ends)
			}
			reopens, err := resolveLevels(t.Context(), text, identity(len(text)), LeftToRight, separatorReopens)
			if err != nil {
				t.Fatal(err)
			}
			if s := levelString(reopens); s != tc.reopens {
				t.Errorf("levels of %+q in a paragraph's layout = %s, want %s", tc.text, s, tc.reopens)
			}
		})
	}
}

// TestLevels_OverrideAcrossACut checks that an override opened before a
// cut of [maxBidiRunes] holds after it, in both entry points: the cut is
// litho's, not a rule of UAX #9.
func TestLevels_OverrideAcrossACut(t *testing.T) {
	t.Parallel()
	text := []rune(string(RLO) + strings.Repeat("ab ", maxBidiRunes/2) + string(PDF))
	if bidiCut(text, 0, len(text)) == len(text) {
		t.Fatal("the text is resolved in one piece")
	}
	for _, rule := range []separatorRule{separatorEnds, separatorReopens} {
		got, err := resolveLevels(t.Context(), text, identity(len(text)), LeftToRight, rule)
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range text {
			// The white space at the end of each piece takes the
			// paragraph's level (L1), as before.
			if c != ' ' && i > 0 && i < len(text)-1 && got[i] != 1 {
				t.Fatalf("rule %d: character %d %q at level %d, want 1 under the override", rule, i, text[i], got[i])
			}
		}
	}
}

// TestShape_OverrideAcrossAParagraphSeparator orders a line whose
// right-to-left override holds a paragraph separator: the override reads
// right to left on both sides of it (CSS Writing Modes 3, 2.4.2).
func TestShape_OverrideAcrossAParagraphSeparator(t *testing.T) {
	f := newTestFonts(t, sansFamily()...)
	s := style()
	p := shape(t, f, []ParagraphRun{{Text: "x ", Style: s}, {Text: "abc def", Style: s, Override: RightToLeft}, {Text: " y", Style: s}}, ParagraphOptions{Direction: LeftToRight})
	if got, want := spanText(p.Line(0, p.Len(), false)), "x cba fed y"; got != want {
		t.Errorf("visual order %q, want %q", got, want)
	}
}

// TestExplicitState_CarriesAcrossACut checks the prefix that opens a
// piece in the state the text before it leaves: on texts of strong
// letters and explicit controls, nested past the deepest level (BD2) so
// that openers overflow, each letter after a cut resolves to the level it
// takes in the whole text. A strong letter's level depends on its
// explicit level and its direction alone (I1, I2), so no rule that reads
// the neighbours of a cut moves it.
func TestExplicitState_CarriesAcrossACut(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	alphabet := []rune{LRE, RLE, LRO, RLO, LRI, RLI, PDF, PDI, 'a', 'א'}
	levelsOf := func(text []rune, base gobidi.Direction) []int8 {
		var bp gobidi.Paragraph
		res := bp.Segment(text, base)
		out := make([]int8, len(text))
		for i := range res.NumRuns() {
			r := res.Run(i)
			for k := r.Start; k < r.End; k++ {
				out[k] = int8(r.Level)
			}
		}
		return out
	}
	// 62 LREs reach level 124; two more overflow. After the cut a PDF
	// closes one of them, and the RLE that follows still overflows: the
	// prefix holds one overflowing opener more than the piece closes.
	deep := []rune(strings.Repeat(string(LRE), 64) + "|" + string(PDF) + string(RLE) + "a")
	for n := range 401 {
		text := make([]rune, 400)
		cut := 0
		if n == 400 {
			text = slices.Clone(deep)
			cut = slices.Index(text, '|')
			text[cut] = 'a'
		} else {
			for i := range text {
				// Openers first and more often, so the stack overflows.
				if i < 150 && rng.IntN(2) == 0 {
					text[i] = alphabet[rng.IntN(6)]
					continue
				}
				text[i] = alphabet[rng.IntN(len(alphabet))]
			}
			cut = 1 + rng.IntN(len(text)-1)
		}
		base, baseLevel := gobidi.LeftToRight, 0
		if n%2 == 1 {
			base, baseLevel = gobidi.RightToLeft, 1
		}
		whole := levelsOf(text, base)
		var state explicitState
		state.advance(text[:cut], baseLevel)
		input := append(state.prefix(nil, text[cut:]), text[cut:]...)
		skip := len(input) - (len(text) - cut)
		piece := levelsOf(input, base)
		for i := cut; i < len(text); i++ {
			if c := text[i]; (c == 'a' || c == 'א') && piece[skip+i-cut] != whole[i] {
				t.Fatalf("text %+q cut at %d: letter %d at level %d, %d in the whole text", string(text), cut, i, piece[skip+i-cut], whole[i])
			}
		}
	}
}
