package cff

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

func TestAddBlankGlyphs(t *testing.T) {
	t.Parallel()
	// 100.999999 and 100.0000001 round to exact integers in Type 2 16.16
	// fixed-point and must emit canonical integer operands so drawsNothing
	// accepts them.
	widths := map[uint16]float64{1: 1000, 42: 100.0000001, 66: 550.5, 67: 100.999999, 9633: 0, math.MaxUint16: 20}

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
	stub := fontbuild.CIDStub([]byte{csEndchar})
	noCharsetStub := rawCFF{
		cid:         true,
		fdSelect:    []byte{0, 0},
		charStrings: [][]byte{{csEndchar}},
		fdBuild:     defaultCIDFD,
	}.build()

	for name, tc := range map[string]struct {
		data   []byte
		widths map[uint16]float64
	}{
		// 0 0 rmoveto 10 hlineto endchar.
		"a .notdef that draws":                 {fontbuild.CIDStub([]byte{139, 139, 21, 149, 6, csEndchar}), one},
		"a .notdef of a seac accent":           {fontbuild.CIDStub([]byte{139, 139, 200, 201, csEndchar}), one},
		"a program that holds glyphs":          {held, one},
		"a name-keyed program":                 {fontbuild.CFF{FontName: "TestSerif", Glyphs: subsetGlyphs()}.Build(), one},
		"a CID stub without custom charset":    {noCharsetStub, one},
		"no glyph to add":                      {stub, nil},
		"CID 0 (.notdef)":                      {stub, map[uint16]float64{0: 500}},
		"a NaN advance":                        {stub, map[uint16]float64{65: math.NaN()}},
		"an infinite advance":                  {stub, map[uint16]float64{65: math.Inf(1)}},
		"an advance past Type 2 range":         {stub, map[uint16]float64{65: 32768}},
		"a negative advance past Type 2 range": {stub, map[uint16]float64{65: -32769}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := AddBlankGlyphs(tc.data, tc.widths); !errors.Is(err, ErrSubsetUnsupported) {
				t.Errorf("AddBlankGlyphs = %v, want ErrSubsetUnsupported", err)
			}
		})
	}

	// Multi-operand nominalWidthX takes the last operand, matching parsePrivateDict
	// and readOutlinePrivate.
	multiNominalStub := rawCFF{
		cid:         true,
		charset:     []byte{0},
		fdSelect:    []byte{0, 0},
		charStrings: [][]byte{{csEndchar}},
		fdBuild: func(tailAt int) ([][]byte, []byte) {
			priv := []byte{139, 139 + 100, opNominalWidthX}
			fd := slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate})
			return [][]byte{fd}, priv
		},
	}.build()
	outMulti, err := AddBlankGlyphs(multiNominalStub, map[uint16]float64{65: 550})
	if err != nil {
		t.Fatalf("multi-operand nominalWidthX: AddBlankGlyphs: %v", err)
	}
	gotMulti, err := CIDWidths(context.Background(), outMulti)
	if err != nil {
		t.Fatalf("CIDWidths: %v", err)
	}
	if gotMulti[65] != 550 {
		t.Errorf("CID 65 width = %v, want 550", gotMulti[65])
	}

	// Non-finite nominalWidthX (9e308 -> +Inf) in the font's Private DICT is a
	// corrupt program (ErrInvalidCFF).
	infNominalStub := rawCFF{
		cid:         true,
		charset:     []byte{0},
		fdSelect:    []byte{0, 0},
		charStrings: [][]byte{{csEndchar}},
		fdBuild: func(tailAt int) ([][]byte, []byte) {
			priv := []byte{139, 30, 0x9b, 0x30, 0x8f, opNominalWidthX}
			fd := slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate})
			return [][]byte{fd}, priv
		},
	}.build()
	if _, err := AddBlankGlyphs(infNominalStub, one); !errors.Is(err, ErrInvalidCFF) {
		t.Errorf("non-finite nominalWidthX: AddBlankGlyphs = %v, want ErrInvalidCFF", err)
	}
}

func TestAppendCharstringNumber(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		v       float64
		wantLen int
		want    float64
	}{
		{0, 1, 0},
		{107, 1, 107},
		{-107, 1, -107},
		{108, 2, 108},
		{1131, 2, 1131},
		{-108, 2, -108},
		{-1131, 2, -1131},
		{32767, 3, 32767},
		{-32768, 3, -32768},
		{100.0000001, 1, 100},
		{100.999999, 1, 101},
		{550.5, 5, 550.5},
		{math.NaN(), 1, 0},
		{math.Inf(1), 5, float64(math.MaxInt32) / fixed1616Scale},
		{40000, 5, float64(math.MaxInt32) / fixed1616Scale},
		{math.Inf(-1), 3, -32768},
		{-40000, 3, -32768},
	} {
		enc := appendCharstringNumber(nil, tc.v)
		if len(enc) != tc.wantLen {
			t.Errorf("appendCharstringNumber(%v): %d bytes (% x), want %d", tc.v, len(enc), enc, tc.wantLen)
		}
		cs := append(enc, csEndchar)
		if !drawsNothing(cs) {
			t.Errorf("appendCharstringNumber(%v) = % x is not canonical", tc.v, enc)
		}
		w, settled := charstringWidth(cs, nil, nil)
		if !settled || w == nil || *w != tc.want {
			t.Errorf("decoded %v (%v), want %v", w, settled, tc.want)
		}
	}
}
