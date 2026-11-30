package office

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// CommentText returns s as a comment holds it, valid UTF-8 cut to
// [typeset.MaxCommentText] bytes at a character boundary, and whether it
// cut: the converter warns of a cut.
func CommentText(s string) (string, bool) {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= typeset.MaxCommentText {
		return s, false
	}
	cut := typeset.MaxCommentText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// CommentDate reads the date of a comment, an xsd:dateTime (XML Schema
// Part 2, 3.2.7), the type every Office format writes it in: with its
// offset from UTC when it states one, zoned, else as its clock reads,
// fractions of a second allowed; a date alone reads as its midnight. A
// date that does not parse is none.
func CommentDate(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, true
	}
	for _, layout := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, false
		}
	}
	return time.Time{}, false
}
