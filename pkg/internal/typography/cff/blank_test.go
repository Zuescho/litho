package cff

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

func TestAddBlankGlyphs(t *testing.T) {
	t.Parallel()
	widths := map[uint16]float64{1: 1000, 66: 550.5, 9633: 0, math.MaxUint16: 20}

	for name, notdef := range map[string][]byte{
		"a bare endchar":        {csEndchar},
		"a width, then endchar": {139 + 50, csEndchar},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, err := AddBlankGlyphs(fontbuild.CIDStub(notdef), maps.Clone(widths))
			if err != nil {
				t.Fatalf("AddBlankGlyphs: %v", err)
			}
			got, err := CIDWidths(context.Background(), out)
			if err != nil {
				t.Fatalf("CIDWidths: %v", err)
			}
			for cid, want := range widths {
				if math.Abs(got[cid]-want) > 0.01 {
					t.Errorf("advance of CID %d = %v, want %v", cid, got[cid], want)
				}
			}
			src, err := readInPlaceSource(out)
			if err != nil {
				t.Fatalf("reading the output: %v", err)
			}
			if len(src.charStrings) != len(widths)+1 || !bytes.Equal(src.charStrings[0], notdef) {
				t.Errorf("%d glyphs with .notdef % x, want %d with % x", len(src.charStrings), src.charStrings[0], len(widths)+1, notdef)
			}
			for gid, cs := range src.charStrings {
				if !drawsNothing(cs) {
					t.Errorf("glyph %d draws: % x", gid, cs)
				}
			}
		})
	}
}

func TestAddBlankGlyphs_Refuses(t *testing.T) {
	t.Parallel()
	held, err := os.ReadFile(filepath.Join("testdata", "cid_fdarray_matrix.cff"))
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	one := map[uint16]float64{65: 500}

	for name, tc := range map[string]struct {
		data   []byte
		widths map[uint16]float64
	}{
		// 0 0 rmoveto 10 hlineto endchar.
		"a .notdef that draws":        {fontbuild.CIDStub([]byte{139, 139, 21, 149, 6, csEndchar}), one},
		"a .notdef of a seac accent":  {fontbuild.CIDStub([]byte{139, 139, 200, 201, csEndchar}), one},
		"a program that holds glyphs": {held, one},
		"a name-keyed program":        {fontbuild.CFF{FontName: "TestSerif", Glyphs: subsetGlyphs()}.Build(), one},
		"no glyph to add":             {fontbuild.CIDStub([]byte{csEndchar}), nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := AddBlankGlyphs(tc.data, tc.widths); !errors.Is(err, ErrSubsetUnsupported) {
				t.Errorf("AddBlankGlyphs = %v, want ErrSubsetUnsupported", err)
			}
		})
	}
}
