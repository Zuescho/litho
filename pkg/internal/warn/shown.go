package warn

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxShown bounds the bytes of a caller's or a document's string that a
// warning or an error message shows: a name, a URL, a tag, a part. Memory
// guard, not spec-mandated: a message names what it is about, and a log
// line or a report must not grow with the input; the names real documents
// and callers give are a few dozen bytes.
const MaxShown = 256

// MaxMessage bounds the bytes of one warning's message as a conversion
// reports it, whatever the strings it quotes. Memory guard, not
// spec-mandated: a message is a sentence or two, quoting at most a few
// strings of [MaxShown] bytes.
const MaxMessage = 4 << 10

// MaxReported bounds the warnings a conversion reports: past it, one
// more warning counts the warnings left out. Memory guard, not
// spec-mandated: a converter reports each kind of construct once, or once
// a name the source gives, so a document of many names would otherwise
// make a report as long as itself; a real document reports a few dozen.
const MaxReported = 1024

// Shown returns s as a message shows it: whole up to [MaxShown] bytes,
// else cut on a character boundary and followed by "...", [MaxShown]
// bytes in all. Format it with %q or %s as the message reads.
func Shown(s string) string {
	return cut(s, MaxShown, "...")
}

// MaxShownData bounds the bytes of a data: URL a message shows: its scheme,
// its media type and the first bytes of its payload, enough to tell which
// source it is, not the document's bytes it carries.
const MaxShownData = 64

// ShownURL returns the URL u as a message shows it: whole up to
// [MaxShownData] bytes for a data: URL and [MaxShown] for any other, else
// its first bytes cut on a character boundary, followed by "..." and the
// URL's length, as in "data:image/png;base64,iVBO... (1048576 bytes)".
func ShownURL(u string) string {
	n := MaxShown
	if len(u) >= 5 && strings.EqualFold(u[:5], "data:") {
		n = MaxShownData
	}
	if len(u) <= n {
		return u
	}
	return cut(u, n, "...") + " (" + strconv.Itoa(len(u)) + " bytes)"
}

// Message returns the message msg as a report shows it: whole up to
// [MaxMessage] bytes, else cut on a character boundary and followed by
// "...", [MaxMessage] bytes in all.
func Message(msg string) string {
	return cut(msg, MaxMessage, "...")
}

// cut returns s whole up to n bytes, else its first bytes, cut on a
// character boundary, followed by tail, n bytes at most in all.
func cut(s string, n int, tail string) string {
	if len(s) <= n {
		return s
	}
	n -= len(tail)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + tail
}
