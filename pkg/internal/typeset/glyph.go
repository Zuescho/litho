package typeset

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"unicode/utf8"
)

// longText is the length a [Glyph] records for characters of longText
// bytes or more, or of a single byte that is not ASCII: their length is
// then the 4 bytes, most significant first, that come before them in the
// run's text.
const longText = math.MaxUint16

// asciiText holds every ASCII character once, at its own code. It is the
// text of a run whose glyphs each stand for one ASCII character, or for
// none, which then costs the run nothing. The text of any other run holds
// the characters of its glyphs, each ASCII character once.
var asciiText = func() string {
	b := make([]byte, utf8.RuneSelf)
	for i := range b {
		b[i] = byte(i)
	}
	return string(b)
}()

// plainText reports whether s is the text of a run whose glyphs each stand
// for one ASCII character or for none.
func plainText(s string) bool { return s == "" || s == asciiText }

// GlyphText returns the characters glyph i of t stands for, for text
// extraction and search: a cluster's characters on its first glyph, ""
// on a glyph that continues the cluster or stands for nothing.
func (t *Text) GlyphText(i int) string {
	return t.textOf(t.Glyphs[i])
}

// textOf returns the characters g, a glyph of t, stands for.
func (t *Text) textOf(g Glyph) string {
	switch g.n {
	case 0:
		return ""
	case longText:
		h := t.text[g.off : g.off+4]
		n := uint32(h[0])<<24 | uint32(h[1])<<16 | uint32(h[2])<<8 | uint32(h[3])
		return t.text[g.off+4 : g.off+4+n]
	}
	return t.text[g.off : g.off+uint32(g.n)]
}

// HasText reports whether g stands for characters: the first glyph of a
// cluster, not one that continues it or stands for nothing.
func (g Glyph) HasText() bool { return g.n != 0 }

// GlyphY returns the vertical offset of glyph i of t from the run's
// baseline, in points, y downward: the shaper's positioning of a mark, or
// a glyph's place down a column.
func (t *Text) GlyphY(i int) float64 {
	if i < len(t.ys) {
		return t.ys[i]
	}
	return 0
}

// SetGlyphY sets the vertical offset of glyph i of t to y. The offsets
// take memory once one is not zero. Like a write to Glyphs, it writes
// what the runs sharing t's glyphs read: a run that changes the glyphs of
// a copy takes its own first ([Text.CloneGlyphs]).
func (t *Text) SetGlyphY(i int, y float64) {
	if i >= len(t.ys) {
		if y == 0 && !math.Signbit(y) {
			return
		}
		ys := make([]float64, max(i+1, cap(t.Glyphs)))
		copy(ys, t.ys)
		t.ys = ys
	}
	t.ys[i] = y
}

// AddGlyph appends to t a glyph of index gid at x and y standing for the
// characters text. A run of many glyphs builds its text with a [RunText]
// instead: past ASCII, each AddGlyph writes the run's text anew.
func (t *Text) AddGlyph(gid uint16, x, y float64, text string) {
	g := Glyph{GID: gid, X: x}
	ascii := len(text) == 1 && text[0] < utf8.RuneSelf
	switch {
	case text == "":
	case ascii && plainText(t.text):
		t.text = asciiText
		g.n, g.off = 1, uint32(text[0])
	case plainText(t.text):
		// The run's text turns to its characters.
		var r RunText
		gs := make([]Glyph, len(t.Glyphs), max(cap(t.Glyphs), len(t.Glyphs)+1))
		for k, h := range t.Glyphs {
			gs[k] = r.Glyph(h.GID, h.X, t.textOf(h))
		}
		gs = append(gs, r.Glyph(gid, x, text))
		t.Glyphs = gs
		r.Finish(t)
		t.SetGlyphY(len(t.Glyphs)-1, y)
		return
	default:
		if k := strings.IndexByte(t.text, text[0]); ascii && k >= 0 {
			g.n, g.off = 1, uint32(k) //nolint:gosec // see appendText
			break
		}
		var b strings.Builder
		b.Grow(len(t.text) + len(text) + 4)
		b.WriteString(t.text)
		g.n, g.off = appendText(&b, text)
		t.text = b.String()
	}
	t.Glyphs = append(t.Glyphs, g)
	t.SetGlyphY(len(t.Glyphs)-1, y)
}

// AppendGlyphs appends to t glyphs [i, j) of src, their characters and
// vertical offsets included.
func (t *Text) AppendGlyphs(src *Text, i, j int) {
	at := len(t.Glyphs)
	switch {
	case at == 0 || t.text == src.text || plainText(t.text) && plainText(src.text):
		if src.text != "" {
			t.text = src.text
		}
		t.Glyphs = append(t.Glyphs, src.Glyphs[i:j]...)
	default:
		var r RunText
		gs := make([]Glyph, 0, max(cap(t.Glyphs), at+j-i))
		for _, h := range t.Glyphs {
			gs = append(gs, r.Glyph(h.GID, h.X, t.textOf(h)))
		}
		for _, h := range src.Glyphs[i:j] {
			gs = append(gs, r.Glyph(h.GID, h.X, src.textOf(h)))
		}
		t.Glyphs = gs
		r.Finish(t)
	}
	if src.ys == nil && len(t.ys) <= at {
		return
	}
	for k := i; k < j; k++ {
		t.SetGlyphY(at+k-i, src.GlyphY(k))
	}
}

// SliceGlyphs keeps glyphs [i, j) of t alone, their characters and
// vertical offsets with them. The glyphs stay shared with the runs t
// shares them with; an append to them takes new ones.
func (t *Text) SliceGlyphs(i, j int) {
	t.Glyphs = t.Glyphs[i:j:j]
	switch {
	case i >= len(t.ys):
		t.ys = nil
	default:
		e := min(j, len(t.ys))
		t.ys = t.ys[i:e:e]
	}
}

// KeepGlyphs keeps the glyphs of t that keep reports, in order, their
// characters and vertical offsets with them. Like a write to Glyphs, it
// changes what the runs sharing t's glyphs read.
func (t *Text) KeepGlyphs(keep func(i int) bool) {
	n := 0
	for i := range t.Glyphs {
		if !keep(i) {
			continue
		}
		t.Glyphs[n] = t.Glyphs[i]
		if i < len(t.ys) {
			t.ys[n] = t.ys[i]
		} else if n < len(t.ys) {
			t.ys[n] = 0
		}
		n++
	}
	t.Glyphs = t.Glyphs[:n]
	if n < len(t.ys) {
		t.ys = t.ys[:n:n]
	}
}

// DropGlyphs leaves t without glyphs, which [Text.AddGlyph] and
// [Text.AppendGlyphs] then give it anew. The runs t shares its glyphs
// with keep theirs.
func (t *Text) DropGlyphs() {
	t.Glyphs, t.ys = nil, nil
}

// MapGlyphTexts replaces the characters of each glyph of t that stands
// for some by what mapping returns for them. When one changes, t takes
// glyphs of its own first ([Text.CloneGlyphs]): the runs t shares its
// glyphs with keep their characters.
func (t *Text) MapGlyphTexts(mapping func(string) string) {
	changed := false
	for i, g := range t.Glyphs {
		if g.n != 0 {
			if s := t.GlyphText(i); mapping(s) != s {
				changed = true
				break
			}
		}
	}
	if !changed {
		return
	}
	t.CloneGlyphs()
	var r RunText
	for i, g := range t.Glyphs {
		s := t.GlyphText(i)
		if s != "" {
			s = mapping(s)
		}
		t.Glyphs[i] = r.Glyph(g.GID, g.X, s)
	}
	r.Finish(t)
}

// CloneGlyphs gives t glyphs and vertical offsets of its own, which it
// may change without changing the runs it was copied from or to.
func (t *Text) CloneGlyphs() {
	t.Glyphs = append([]Glyph(nil), t.Glyphs...)
	if t.ys != nil {
		t.ys = append([]float64(nil), t.ys...)
	}
}

// SameGlyphs reports whether a and b hold the same glyphs: the same
// indices at the same positions, standing for the same characters.
func SameGlyphs(a, b *Text) bool {
	if len(a.Glyphs) != len(b.Glyphs) {
		return false
	}
	for i := range a.Glyphs {
		if a.Glyphs[i].GID != b.Glyphs[i].GID || a.Glyphs[i].X != b.Glyphs[i].X || a.GlyphY(i) != b.GlyphY(i) || a.GlyphText(i) != b.GlyphText(i) {
			return false
		}
	}
	return true
}

// RunText builds the characters of a run's glyphs as they are made, the
// run's text written once at the end ([RunText.Finish]). Its buffer is
// reused from run to run.
type RunText struct {
	buf []byte
}

// Glyph returns a glyph of index gid at x standing for the characters
// text, which it adds to the run's text.
func (r *RunText) Glyph(gid uint16, x float64, text string) Glyph {
	g := Glyph{GID: gid, X: x}
	switch {
	case text == "":
	case len(text) == 1 && text[0] < utf8.RuneSelf:
		g.n, g.off = 1, uint32(text[0])
	default:
		start := len(r.buf)
		r.buf = append(r.buf, text...)
		g.n, g.off = r.close(start)
	}
	return g
}

// GlyphRunes returns a glyph of index gid at x standing for the
// characters rs, which it adds to the run's text as UTF-8, an invalid
// character as U+FFFD, as a conversion to a string writes them.
func (r *RunText) GlyphRunes(gid uint16, x float64, rs []rune) Glyph {
	g := Glyph{GID: gid, X: x}
	switch {
	case len(rs) == 0:
	case len(rs) == 1 && rs[0] >= 0 && rs[0] < utf8.RuneSelf:
		g.n, g.off = 1, uint32(rs[0]) //nolint:gosec // an ASCII character
	default:
		start := len(r.buf)
		for _, c := range rs {
			r.buf = utf8.AppendRune(r.buf, c)
		}
		g.n, g.off = r.close(start)
	}
	return g
}

// close ends the characters r.buf holds from start, a glyph's, and
// returns the length and offset the glyph records for them: past
// longText, or for a single byte, their length goes before them.
func (r *RunText) close(start int) (uint16, uint32) {
	size := len(r.buf) - start
	off := uint32(start) //nolint:gosec // see appendText
	if size < longText && size != 1 {
		return uint16(size), off //nolint:gosec // under longText
	}
	r.buf = append(r.buf, 0, 0, 0, 0)
	copy(r.buf[start+4:], r.buf[start:start+size])
	n := uint32(size) //nolint:gosec // see appendText
	binary.BigEndian.PutUint32(r.buf[start:], n)
	return longText, off
}

// Finish sets the text of t, whose glyphs r made, and empties r for the
// next run. A run whose glyphs each stand for one ASCII character, or for
// none, takes [asciiText]; any other holds its characters, each ASCII
// character once.
func (r *RunText) Finish(t *Text) {
	if len(r.buf) == 0 {
		t.text = asciiText
		return
	}
	var at [utf8.RuneSelf]int32
	for i := range t.Glyphs {
		g := &t.Glyphs[i]
		if g.n != 1 {
			continue
		}
		c := byte(g.off) //nolint:gosec // an ASCII character's code
		if at[c] == 0 {
			k := bytes.IndexByte(r.buf, c)
			if k < 0 {
				k = len(r.buf)
				r.buf = append(r.buf, c)
			}
			at[c] = int32(k) + 1 //nolint:gosec // see appendText
		}
		g.off = uint32(at[c] - 1) //nolint:gosec // as above
	}
	t.text = string(r.buf)
	r.buf = r.buf[:0]
}

// appendText appends text to b, a run's text, and returns the length and
// offset a glyph records for it. A run's text comes from at most a
// conversion's input, under 4 GiB, so the offsets fit 32 bits.
func appendText(b *strings.Builder, text string) (uint16, uint32) {
	off := uint32(b.Len()) //nolint:gosec // under 4 GiB, as said above
	if len(text) < longText && len(text) != 1 || len(text) == 1 && text[0] < utf8.RuneSelf {
		b.WriteString(text)
		return uint16(len(text)), off //nolint:gosec // under longText
	}
	n := uint32(len(text)) //nolint:gosec // as above
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], n)
	b.Write(h[:])
	b.WriteString(text)
	return longText, off
}
