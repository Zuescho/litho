package typeset_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// placed is one glyph of a hand-made run: its glyph name in markFace, its
// place and the characters it stands for.
type placed struct {
	glyph string
	x, y  float64
	text  string
}

// clusterRuns returns runs of the glyphs a shaper makes off the baseline
// and for clusters of several characters: a ligature, vowelled Arabic
// whose marks sit above and below the baseline, an emoji ZWJ sequence, an
// upright column of CJK, a glyph at -0, a cluster past 64 KiB and a glyph
// that stands for nothing. add builds each run.
func clusterRuns(t *testing.T, add func(run *typeset.Text, gids map[string]uint16, gs []placed)) []typeset.Fragment {
	face, gids := markFace(t)
	long := strings.Repeat("ab", 33_000)
	runs := []struct {
		upright bool
		glyphs  []placed
	}{
		{glyphs: []placed{{"a", 0, 0, "ffi"}, {"b", 5, 0, "b"}, {"c", 10, 0, "c"}}},
		{glyphs: []placed{{"a", 0, 0, "بِ"}, {"́", 0, 2.5, ""}, {"b", 5, 0, "سْ"}, {"alt", 5, -3.25, ""}, {"c", 10, 0, "م"}}},
		{glyphs: []placed{{"alt", 0, 0, "👩‍💻"}, {"a", 12, 0, "a"}, {"space", 17, 0, " "}, {"b", 19.5, 0, "👍🏽"}}},
		{upright: true, glyphs: []placed{{"a", 0, 5, "日"}, {"b", 10, 5.5, "本"}, {"c", 20, 6, "語"}, {"alt", 30, 5, "、"}}},
		{glyphs: []placed{{"a", 0, math.Copysign(0, -1), "a"}, {"b", 5, 0, "b"}}},
		{glyphs: []placed{{"a", 0, 0, long}, {"b", 5, 0, ""}, {"c", 10, 1, "c"}}},
		{glyphs: []placed{{"alt", 0, 0, ""}}},
	}
	var out []typeset.Fragment
	for i, r := range runs {
		run := &typeset.Text{Face: face, Size: 10, Color: typeset.Black, Origin: typeset.Point{X: 20, Y: 20 + 30*float64(i)}, Upright: r.upright}
		add(run, gids, r.glyphs)
		out = append(out, run)
	}
	return out
}

// TestWriteGlyphsOffTheBaselineAndClusters locks the content stream, the
// file and the extracted text of runs whose glyphs sit off the baseline
// and stand for clusters of several characters, however the runs are
// built: glyph by glyph, by a [typeset.RunText], or joined from two runs.
func TestWriteGlyphsOffTheBaselineAndClusters(t *testing.T) {
	t.Parallel()
	const (
		wantContent = "d7db3ea80bf22b9ce0230a29e4ce8307a62d3290e4fdd35406d596dac04b1bdc"
		wantFile    = "8164186db8db0ae83806dd10829f8d910a996b050c45c7764ba613c5400d742d"
		wantText    = "975d7ae343e9b81ed06060cb78a7fd490095bffc8003178e810b50202de7ae0a"
	)
	builds := map[string]func(run *typeset.Text, gids map[string]uint16, gs []placed){
		"glyph by glyph": func(run *typeset.Text, gids map[string]uint16, gs []placed) {
			for _, g := range gs {
				run.AddGlyph(gids[g.glyph], g.x, g.y, g.text)
			}
		},
		"run text": func(run *typeset.Text, gids map[string]uint16, gs []placed) {
			var rt typeset.RunText
			run.Glyphs = make([]typeset.Glyph, len(gs))
			for i, g := range gs {
				run.Glyphs[i] = rt.Glyph(gids[g.glyph], g.x, g.text)
			}
			rt.Finish(run)
			for i, g := range gs {
				run.SetGlyphY(i, g.y)
			}
		},
		"joined": func(run *typeset.Text, gids map[string]uint16, gs []placed) {
			var head, tail typeset.Text
			for i, g := range gs {
				part := &head
				if i >= len(gs)/2 {
					part = &tail
				}
				part.AddGlyph(gids[g.glyph], g.x, g.y, g.text)
			}
			run.AppendGlyphs(&head, 0, len(head.Glyphs))
			run.AppendGlyphs(&tail, 0, len(tail.Glyphs))
		},
	}
	for name, build := range builds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			page := &typeset.Page{Width: 300, Height: 250, Content: clusterRuns(t, build)}
			out := write(t, &typeset.Document{Pages: []*typeset.Page{page}})
			text, err := open(t, out).ExtractText(context.Background(), 1)
			if err != nil {
				t.Fatalf("ExtractText: %v", err)
			}
			content := sha256.Sum256(inflated(t, out))
			file := sha256.Sum256(out)
			read := sha256.Sum256([]byte(text))
			if got := hex.EncodeToString(content[:]); got != wantContent {
				t.Errorf("content stream %s, want %s", got, wantContent)
			}
			if got := hex.EncodeToString(file[:]); got != wantFile {
				t.Errorf("file %s, want %s", got, wantFile)
			}
			if got := hex.EncodeToString(read[:]); got != wantText {
				t.Errorf("text %s, want %s", got, wantText)
			}
		})
	}
}

// TestText_GlyphTextKeepsTheCharacters pins that a glyph reads back the
// characters it was given, however its run was built: none, one ASCII
// character, a byte that is not UTF-8, a cluster of several characters
// and one past 64 KiB.
func TestText_GlyphTextKeepsTheCharacters(t *testing.T) {
	t.Parallel()
	texts := []string{"", "a", "\x80", "é", "a", "fi", "👩‍💻", strings.Repeat("é", 40_000), " "}
	var added, built, joined typeset.Text
	var rt typeset.RunText
	for i, s := range texts {
		added.AddGlyph(uint16(i), float64(i), 0, s)
		built.Glyphs = append(built.Glyphs, rt.Glyph(uint16(i), float64(i), s))
	}
	rt.Finish(&built)
	var head typeset.Text
	for i, s := range texts[:3] {
		head.AddGlyph(uint16(i), float64(i), 0, s)
	}
	joined.AppendGlyphs(&head, 0, len(head.Glyphs))
	joined.AppendGlyphs(&added, 3, len(added.Glyphs))
	for name, run := range map[string]*typeset.Text{"added": &added, "built": &built, "joined": &joined} {
		for i, want := range texts {
			if got := run.GlyphText(i); got != want {
				t.Errorf("%s: glyph %d reads %q, want %q", name, i, got[:min(len(got), 16)], want[:min(len(want), 16)])
			}
		}
	}
}
