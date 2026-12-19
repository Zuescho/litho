package docx

import "testing"

// TestWordSlot follows Word's table of Unicode blocks (MS-OI29500,
// 2.1.88): Basic Latin in the ASCII slot, ideographs, CJK punctuation,
// fullwidth forms and characters past the Basic Multilingual Plane in the
// East Asian one, the shared blocks in the high ANSI one unless the hint
// sends them East Asian, some Latin letters only in a Chinese run.
func TestWordSlot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		r             rune
		hint, chinese bool
		want          fontSlot
	}{
		{' ', true, true, slotASCII},
		{'1', true, false, slotASCII},
		{' ', true, true, slotHAnsi},
		{'°', false, false, slotHAnsi},
		{'°', true, false, slotEastAsia},
		{'é', true, false, slotHAnsi},
		{'é', true, true, slotEastAsia},
		{'ā', true, false, slotHAnsi},
		{'ā', true, true, slotEastAsia},
		{'α', false, false, slotHAnsi},
		{'α', true, false, slotEastAsia},
		{'ϐ', true, false, slotHAnsi},
		{'ж', true, false, slotEastAsia},
		{'א', true, false, slotASCII},
		{'“', false, false, slotHAnsi},
		{'“', true, false, slotEastAsia},
		{'①', true, false, slotEastAsia},
		{'─', false, false, slotHAnsi},
		{'、', false, false, slotEastAsia},
		{'中', false, false, slotEastAsia},
		{'한', false, false, slotEastAsia},
		{'Ａ', false, false, slotEastAsia},
		{'\U00020000', false, false, slotEastAsia},
		{'ﬁ', false, false, slotHAnsi},
		{'ﬁ', true, false, slotEastAsia},
		{'שׁ', true, false, slotASCII},
	} {
		if got := wordSlot(tc.r, tc.hint, tc.chinese); got != tc.want {
			t.Errorf("%U hint %v chinese %v: %d, want %d", tc.r, tc.hint, tc.chinese, got, tc.want)
		}
	}
}

// TestRunSlots_OneSlotAllocatesNothing finds the slots of a Latin run
// without allocating.
func TestRunSlots_OneSlotAllocatesNothing(t *testing.T) {
	s := slotsOf(runProps{fonts: fontSpec{ascii: "Calibri", hAnsi: "Calibri", eastAsia: "SimSun"}})
	text := "The quick brown fox, 42 times."
	if n := testing.AllocsPerRun(100, func() {
		if sl, n := s.span(text); sl != slotASCII || n != len(text) {
			t.Fatalf("span %d %d", sl, n)
		}
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// TestLabelSlots_OneSlotAllocatesNothing finds a label of one slot, under
// an East Asian language and with no East Asian typeface, without
// allocating.
func TestLabelSlots_OneSlotAllocatesNothing(t *testing.T) {
	lang := "ja-JP"
	props := runProps{fonts: fontSpec{ascii: "Calibri", hAnsi: "Calibri"}, langEastAsia: &lang}
	if n := testing.AllocsPerRun(100, func() {
		s := labelSlots(props, "decimal")
		if sl, n := s.span("12."); sl != slotASCII || n != 3 {
			t.Fatalf("span %d %d", sl, n)
		}
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// TestRunSlots_ClustersKept keeps a combining mark, a joiner and a
// variation selector in the slot of the character before them.
func TestRunSlots_ClustersKept(t *testing.T) {
	t.Parallel()
	s := slotsOf(runProps{fonts: fontSpec{ascii: "Calibri", hAnsi: "Cambria", eastAsia: "SimSun"}})
	for _, tc := range []struct {
		text string
		want fontSlot
		n    int
	}{
		{"éx", slotASCII, len("éx")},
		{"\U0001f468‍\U0001f469️ a", slotEastAsia, len("\U0001f468‍\U0001f469️")},
		{"中︀文a", slotEastAsia, len("中︀文")},
	} {
		if sl, n := s.span(tc.text); sl != tc.want || n != tc.n {
			t.Errorf("%q: slot %d over %d bytes, want %d over %d", tc.text, sl, n, tc.want, tc.n)
		}
	}
}
