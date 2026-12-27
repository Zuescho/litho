package cff

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// FuzzAddBlankGlyphs feeds arbitrary bytes to [AddBlankGlyphs], which rewrites
// a program a document embeds. The contract is crash-freedom, and an output
// that reads, holds the glyphs asked for and draws nothing.
func FuzzAddBlankGlyphs(f *testing.F) {
	stub := fontbuild.CIDStub([]byte{csEndchar})
	f.Add(stub, uint16(65), uint16(9633), 550.0)
	f.Add(stub, uint16(65), uint16(66), 100.999999)
	f.Add(stub, uint16(1), uint16(2), 32768.0)
	f.Add(stub, uint16(0), uint16(1), math.Inf(1))
	f.Add(stub[:len(stub)/2], uint16(1), uint16(2), 0.0)

	f.Fuzz(func(t *testing.T, data []byte, a, b uint16, width float64) {
		if len(data) > 1<<20 {
			return
		}
		out, err := AddBlankGlyphs(data, map[uint16]float64{a: width, b: width})
		if err != nil {
			return
		}
		src, err := readInPlaceSource(out)
		if err != nil {
			t.Fatalf("reading the output: %v", err)
		}
		held := make(map[int]bool)
		for gid, cs := range src.charStrings {
			held[src.charset[gid]] = true
			if !drawsNothing(cs) {
				t.Errorf("glyph %d draws: % x", gid, cs)
			}
		}
		if !held[int(a)] || !held[int(b)] {
			t.Errorf("CIDs %v, want %d and %d among them", src.charset, a, b)
		}
	})
}
