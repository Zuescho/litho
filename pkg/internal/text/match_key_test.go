package text

import (
	"strings"
	"testing"
)

// TestFamilyKey checks that a family's key folds case and drops spaces
// and tabs whatever the path that builds it, and that an ASCII name costs
// one allocation at most.
func TestFamilyKey(t *testing.T) {
	// Not parallel: testing.AllocsPerRun refuses a parallel test.
	ref := func(name string) string {
		name = strings.TrimSpace(name)
		if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
			name = name[1 : len(name)-1]
		}
		return strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, strings.ToLower(strings.TrimSpace(name)))
	}
	names := []string{
		"", " ", "arial", "Arial", " Noto Sans ", "Liberation\tSans", `"serif"`, `" Sans Serif "`, "DejaVu Sans Mono",
		"Ünïcödé Sans", "ＭＳ 明朝", "İstanbul", strings.Repeat("Long Name ", 12), "a\nb", "\n Courier New \n",
	}
	for _, name := range names {
		if got, want := familyKey(name), ref(name); got != want {
			t.Errorf("familyKey(%q) = %q, want %q", name, got, want)
		}
	}
	if n := testing.AllocsPerRun(100, func() { _ = familyKey("notosans") }); n != 0 {
		t.Errorf("a folded name costs %v allocations, want 0", n)
	}
	if n := testing.AllocsPerRun(100, func() { _ = familyKey("Liberation Sans") }); n > 1 {
		t.Errorf("an ASCII name costs %v allocations, want 1 at most", n)
	}
}
