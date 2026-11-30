package office

import (
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

func TestCommentDate_ReadsEveryFormOfXSDDateTime(t *testing.T) {
	cases := []struct {
		in    string
		want  time.Time
		zoned bool
	}{
		{"2026-11-09T10:00:00Z", time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC), true},
		{"2026-11-09T10:00:00+02:00", time.Date(2026, 11, 9, 8, 0, 0, 0, time.UTC), true},
		{"2026-11-09T09:30:00.00", time.Date(2026, 11, 9, 9, 30, 0, 0, time.UTC), false},
		{" 2026-11-09T09:30:00 ", time.Date(2026, 11, 9, 9, 30, 0, 0, time.UTC), false},
		{"2026-11-09", time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), false},
	}
	for _, c := range cases {
		got, zoned := CommentDate(c.in)
		if !got.Equal(c.want) || zoned != c.zoned {
			t.Errorf("CommentDate(%q) = %v, %t; want %v, %t", c.in, got, zoned, c.want, c.zoned)
		}
	}
	if got, _ := CommentDate("yesterday"); !got.IsZero() {
		t.Errorf("an unparsed date reads %v, want none", got)
	}
}

func TestCommentText_CutsAtACharacter(t *testing.T) {
	s := strings.Repeat("é", typeset.MaxCommentText)
	got, cut := CommentText(s)
	if !cut || len(got) > typeset.MaxCommentText || !strings.HasSuffix(got, "é") {
		t.Fatalf("cut %t to %d bytes ending %q", cut, len(got), got[len(got)-2:])
	}
	if got, cut := CommentText("a\xffb"); cut || got != "a�b" {
		t.Errorf("CommentText of invalid UTF-8 = %q, %t", got, cut)
	}
}
