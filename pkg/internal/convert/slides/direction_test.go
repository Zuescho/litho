package slides

import (
	"strings"
	"testing"
)

// TestLanguageParts locks the parts a stretch of right-to-left runs of
// one language is cut into.
func TestLanguageParts(t *testing.T) {
	he := RunStyle{Lang: "he-IL"}
	rtl := func(texts ...string) []Run {
		out := make([]Run, len(texts))
		for i, s := range texts {
			out[i] = Run{Text: s, Style: he, Embedding: EmbedRightToLeft}
		}
		return out
	}
	show := func(cut [][]part) string {
		var b strings.Builder
		for i, ps := range cut {
			if i > 0 {
				b.WriteString(" | ")
			}
			for _, p := range ps {
				switch {
				case p.numbers:
					b.WriteString("N")
				case p.embedding == EmbedLeftToRight:
					b.WriteString("L")
				default:
					b.WriteString("R")
				}
				b.WriteString("[" + p.text + "]")
			}
		}
		return b.String()
	}
	for _, tc := range []struct {
		name string
		runs []Run
		want string
	}{
		{"label and date", rtl("abc: ", "05/12/2026 15:47"), "L[abc: ] | N[05/12/2026 15:47]"},
		{"number then letters", rtl("123 abc"), "R[123 ]L[abc]"},
		{"full stop after a number", rtl("Hello world 123."), "L[Hello world ]N[123]R[.]"},
		{"brackets", rtl("(abc) 123"), "L[(abc) ]N[123]"},
		{"bracketed number", rtl("abc (123)"), "L[abc (123)]"},
		{"percent", rtl("abc 50%."), "L[abc ]N[50%]R[.]"},
		{"space after a number", rtl("abc 123 def"), "L[abc ]N[123 ]L[def]"},
		{"space after a number, next run", rtl("abc: ", "05/12/2026 15:47", " def"), "L[abc: ] | N[05/12/2026 15:47] | N[ ]L[def]"},
		{"comma after a number", rtl("abc 123, def"), "L[abc ]N[123]L[, def]"},
		{"Hebrew between", rtl("abc שלום 12"), "L[abc]R[ שלום 12]"},
		{"no Latin letter", rtl("05/12/2026 15:47"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			texts := make([]string, len(tc.runs))
			for i := range tc.runs {
				texts[i] = tc.runs[i].Text
			}
			cut := languageParts(tc.runs, texts)
			if got := show(cut); got != tc.want {
				t.Errorf("parts %s, want %s", got, tc.want)
			}
		})
	}
	t.Run("two languages", func(t *testing.T) {
		fa := he
		fa.Lang = "fa-IR"
		runs := []Run{{Text: "abc: ", Style: fa, Embedding: EmbedRightToLeft}, {Text: "05/12/2026 15:47", Style: he, Embedding: EmbedRightToLeft}}
		if got, want := show(languageParts(runs, []string{runs[0].Text, runs[1].Text})), "L[abc]R[: ] | "; got != want {
			t.Errorf("parts %s, want %s", got, want)
		}
	})
	t.Run("cap", func(t *testing.T) {
		s := strings.Repeat("a 1 ", maxUnitParts)
		if cut := languageParts(rtl(s), []string{s}); cut != nil {
			t.Errorf("%d parts past the cap, want the run left whole", len(cut[0]))
		}
		s = strings.Repeat("a 1 ", maxUnitParts/4)
		if cut := languageParts(rtl(s), []string{s}); cut == nil {
			t.Error("no parts under the cap")
		}
	})
}

// FuzzLanguageParts checks that the parts of any text join to the text.
func FuzzLanguageParts(f *testing.F) {
	f.Add("abc: ", "05/12/2026 15:47")
	f.Add("(abc) 1", "2")
	f.Fuzz(func(t *testing.T, a, b string) {
		he := RunStyle{Lang: "he-IL"}
		runs := []Run{{Text: a, Style: he, Embedding: EmbedRightToLeft}, {Text: b, Style: he, Embedding: EmbedRightToLeft}}
		cut := languageParts(runs, []string{a, b})
		for i, s := range []string{a, b} {
			if cut == nil || cut[i] == nil {
				continue
			}
			var j strings.Builder
			for _, p := range cut[i] {
				if p.text == "" {
					t.Fatalf("empty part in %q", s)
				}
				j.WriteString(p.text)
			}
			if j.String() != s {
				t.Fatalf("parts %q, want %q", j.String(), s)
			}
		}
	})
}
