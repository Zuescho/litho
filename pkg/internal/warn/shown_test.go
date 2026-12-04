package warn

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestShown_CutsOnACharacter keeps a short string whole and cuts a long
// one to MaxShown bytes on a character boundary, marked as cut.
func TestShown_CutsOnACharacter(t *testing.T) {
	t.Parallel()
	if got := Shown("Calibri"); got != "Calibri" {
		t.Errorf("short: %q", got)
	}
	long := "a" + strings.Repeat("é", MaxShown)
	got := Shown(long)
	if !strings.HasSuffix(got, "...") || len(got) > MaxShown || !utf8.ValidString(got) || !strings.HasPrefix(long, strings.TrimSuffix(got, "...")) {
		t.Errorf("long: %d bytes %q", len(got), got)
	}
	if got := Message(strings.Repeat("x", 1<<20)); len(got) != MaxMessage {
		t.Errorf("message: %d bytes, want %d", len(got), MaxMessage)
	}
}
