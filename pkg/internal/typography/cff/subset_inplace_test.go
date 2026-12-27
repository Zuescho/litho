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

// checkInPlace asserts that out keeps every glyph ID of src, with its name or
// CID, its encoding codes and Font DICT, that the glyphs kept carry the
// charstrings src gave them, that every other glyph is its width operand and
// endchar, and that every glyph keeps its advance.
func checkInPlace(t *testing.T, src, out []byte, kept map[int]bool) {
	t.Helper()
	ctx := context.Background()
	before, err := readInPlaceSource(src)
	if err != nil {
		t.Fatalf("reading the source: %v", err)
	}
	after, err := readInPlaceSource(out)
	if err != nil {
		t.Fatalf("reading the subset: %v", err)
	}
	if len(after.charStrings) != len(before.charStrings) {
		t.Fatalf("%d glyphs, source %d", len(after.charStrings), len(before.charStrings))
	}
	for gid, cs := range after.charStrings {
		switch {
		case kept[gid] && !bytes.Equal(cs, before.charStrings[gid]):
			t.Errorf("kept glyph %d changed its charstring", gid)
		case !kept[gid] && (len(cs) > 6 || cs[len(cs)-1] != csEndchar):
			// The width operand takes five bytes at most (Adobe Technical
			// Note #5177, 3.2), and endchar one.
			t.Errorf("glyph %d keeps a charstring of %d bytes", gid, len(cs))
		}
	}
	for _, widths := range []func(context.Context, []byte) (map[uint16]float64, error){GlyphWidths, CIDWidths} {
		want, err := widths(ctx, src)
		if err != nil {
			t.Fatalf("widths of the source: %v", err)
		}
		if got, err := widths(ctx, out); err != nil || !maps.Equal(got, want) {
			t.Errorf("widths %v (%v), source %v", got, err, want)
		}
	}
	if !slices.Equal(after.charset, before.charset) {
		t.Errorf("charset %v, source %v", after.charset, before.charset)
	}
	if !bytes.Equal(after.fdSelect, before.fdSelect) || len(after.fds) != len(before.fds) {
		t.Errorf("FDSelect or FDArray changed")
	}
	srcNames, _ := GlyphNames(ctx, src)
	outNames, _ := GlyphNames(ctx, out)
	if !maps.Equal(outNames, srcNames) {
		t.Errorf("glyph names %v, source %v", outNames, srcNames)
	}
	if got, want := ExtractEncoding(out), ExtractEncoding(src); !maps.Equal(got, want) {
		t.Errorf("encoding %v, source %v", got, want)
	}
	srcCIDs, _ := ValidCIDs(src)
	outCIDs, _ := ValidCIDs(out)
	if !maps.Equal(outCIDs, srcCIDs) {
		t.Errorf("%d CIDs, source %d", len(outCIDs), len(srcCIDs))
	}
	info, err := ReadInfo(out)
	if err != nil {
		t.Fatalf("ReadInfo(out): %v", err)
	}
	srcInfo, _ := ReadInfo(src)
	if info.FontName != srcInfo.FontName || info.BBox != srcInfo.BBox {
		t.Errorf("info %+v, source %+v", info, srcInfo)
	}
	again, err := SubsetInPlace(ctx, out, keys(kept))
	if err != nil || !bytes.Equal(again, out) {
		t.Errorf("a second pass changed the program: %v", err)
	}
}

func keys(kept map[int]bool) []uint16 {
	out := make([]uint16, 0, len(kept))
	for gid := range kept {
		out = append(out, uint16(gid)) //nolint:gosec // G115: test glyph IDs are small.
	}
	return out
}

func TestSubsetInPlace_NameKeyed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		src  []byte
	}{
		{"standard encoding with subrs", fontbuild.CFF{FontName: "TestSerif", Glyphs: subsetGlyphs(), Subrs: true}.Build()},
		{"custom encoding", fontbuild.CFF{
			FontName: "TestSerif",
			Glyphs:   subsetGlyphs(),
			Encoding: map[byte]string{0x41: "A", 0x42: "B", 0x61: "A", 0x43: "C"},
		}.Build()},
		{"extended header", rawCFF{
			hdrSize:     8,
			charset:     []byte{0, 0, 1, 0, 2, 0, 3, 0, 4, 0, 5},
			charStrings: [][]byte{{csEndchar}, {139 + 10, csEndchar}, {139 + 20, csEndchar}, {139 + 30, csEndchar}, {139 + 40, csEndchar}, {139 + 50, csEndchar}},
			privBuild:   defaultNamePriv,
		}.build()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Aacute (5) draws A (2) and acute (4) through seac in subsetGlyphs().
			out, err := SubsetInPlace(context.Background(), tc.src, []uint16{3, 5})
			if err != nil {
				t.Fatalf("SubsetInPlace: %v", err)
			}
			wantKept := map[int]bool{0: true, 3: true, 5: true}
			if tc.name != "extended header" {
				wantKept[2], wantKept[4] = true, true
			}
			checkInPlace(t, tc.src, out, wantKept)
		})
	}
}

func TestSubsetInPlace_RealPrograms(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"frutiger_subr_width.cff", "g5.cff", "cid_fdarray_matrix.cff"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			src, err := os.ReadFile(filepath.Join("testdata", file))
			if err != nil {
				t.Fatalf("reading %s: %v", file, err)
			}
			ctx := context.Background()
			out, err := SubsetInPlace(ctx, src, []uint16{1, 3})
			if err != nil {
				t.Fatalf("SubsetInPlace: %v", err)
			}
			if len(out) >= len(src) {
				t.Errorf("subset of %d bytes, source %d", len(out), len(src))
			}
			parsed, err := readInPlaceSource(src)
			if err != nil {
				t.Fatalf("reading the source: %v", err)
			}
			kept := map[int]bool{0: true, 1: true, 3: true}
			if parsed.fdSelect == nil {
				named, err := readSubsetSource(src)
				if err != nil {
					t.Fatalf("readSubsetSource: %v", err)
				}
				flags, _, err := named.keptGlyphs(ctx, []uint16{1, 3})
				if err != nil {
					t.Fatalf("keptGlyphs: %v", err)
				}
				for gid, k := range flags {
					if k {
						kept[gid] = true
					}
				}
			}
			checkInPlace(t, src, out, kept)

			all := make([]uint16, len(parsed.charStrings))
			for gid := range all {
				all[gid] = uint16(gid) //nolint:gosec // G115: a CharStrings INDEX is Card16-counted.
			}
			whole, err := SubsetInPlace(ctx, src, all)
			if err != nil {
				t.Fatalf("SubsetInPlace of every glyph: %v", err)
			}
			wantWidths, _ := GlyphWidths(ctx, src)
			if got, _ := GlyphWidths(ctx, whole); !maps.Equal(got, wantWidths) {
				t.Errorf("widths changed keeping every glyph")
			}
			wantCIDWidths, _ := CIDWidths(ctx, src)
			if got, _ := CIDWidths(ctx, whole); !maps.Equal(got, wantCIDWidths) {
				t.Errorf("CID widths changed keeping every glyph")
			}
		})
	}
}

func TestSubsetInPlace_Refuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	src := fontbuild.CFF{FontName: "TestSerif", Glyphs: subsetGlyphs()}.Build()
	if _, err := SubsetInPlace(ctx, src, []uint16{6}); !errors.Is(err, ErrInvalidCFF) {
		t.Errorf("glyph past the CharStrings: %v", err)
	}
	if _, err := SubsetInPlace(ctx, src[:len(src)/2], nil); err == nil {
		t.Error("a truncated program subset")
	}
	if _, err := SubsetInPlace(ctx, []byte{1, 0, 4, 1, 0, 0}, nil); err == nil {
		t.Error("a program without fonts subset")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	for name, prog := range map[string][]byte{
		"name-keyed": src,
		"cid-keyed":  fontbuild.CIDStub([]byte{csEndchar}),
		"malformed":  {0},
	} {
		t.Run("canceled "+name, func(t *testing.T) {
			t.Parallel()
			if _, err := SubsetInPlace(canceled, prog, []uint16{0}); !errors.Is(err, context.Canceled) {
				t.Errorf("SubsetInPlace = %v, want context.Canceled", err)
			}
		})
	}

	// 15-byte CFF whose 1-entry Name INDEX ends at math.MaxInt32: must return
	// an error without panicking from pos+2 signed overflow on 32-bit platforms.
	overflow32 := []byte{1, 0, 4, 4, 0, 1, 4, 0, 0, 0, 1, 0x7f, 0xff, 0xff, 0xf1}
	if _, err := SubsetInPlace(ctx, overflow32, nil); err == nil {
		t.Error("32-bit INDEX overflow accepted by SubsetInPlace")
	}
	if _, _, err := Charset(overflow32); err == nil {
		t.Error("32-bit INDEX overflow accepted by Charset")
	}
	if _, err := AddBlankGlyphs(overflow32, nil); err == nil {
		t.Error("32-bit INDEX overflow accepted by AddBlankGlyphs")
	}

	// Exponential local-subr call DAG (~450 bytes, 20^10 calls if unbounded):
	// widthScanner must hit maxCharstringOps and return promptly.
	const fanout = 20
	bombSubrs := make([][]byte, maxSubrNesting)
	bombSubrs[0] = []byte{csReturn}
	for k := 1; k < len(bombSubrs); k++ {
		var s []byte
		for range fanout {
			s = append(s, byte(32+k-1), csCallsubr) //nolint:gosec // G115: k < maxSubrNesting (10).
		}
		bombSubrs[k] = append(s, csReturn)
	}
	var bombGlyph []byte
	for range fanout {
		bombGlyph = append(bombGlyph, byte(32+len(bombSubrs)-1), csCallsubr) //nolint:gosec // G115: len(bombSubrs) == 10.
	}
	bombGlyph = append(bombGlyph, csEndchar)
	subrBomb := rawCFF{
		charset:     []byte{0, 0, 1},
		charStrings: [][]byte{{csEndchar}, bombGlyph},
		privBuild: func(tailAt int) ([]byte, []byte) {
			priv := append(fiveByteInt(6), opSubrs)
			return slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate}),
				slices.Concat(priv, writeIndex(bombSubrs))
		},
	}.build()
	if _, err := SubsetInPlace(ctx, subrBomb, nil); err != nil {
		t.Errorf("SubsetInPlace(subr bomb) = %v, want prompt completion", err)
	}
	if _, err := GlyphWidths(ctx, subrBomb); err != nil {
		t.Errorf("GlyphWidths(subr bomb) = %v, want prompt completion", err)
	}
}

// rawCFF assembles synthetic name-keyed and CID-keyed CFF programs with
// five-byte DICT offsets so individual tables and DICT entries can be varied
// directly in tests.
type rawCFF struct {
	hdrSize      byte
	cid          bool
	ros          []byte
	topPrefix    []byte
	topExtra     []byte
	charsetOff   int
	charset      []byte
	tailCharset  []byte
	tailEncoding []byte
	fdSelect     []byte
	tailFDSelect []byte
	charStrings  [][]byte
	fdBuild      func(tailAt int) (fds [][]byte, tail []byte)
	privBuild    func(tailAt int) (topPrivate, tail []byte)
}

func (r rawCFF) build() []byte {
	hdrLen := max(int(r.hdrSize), 4)
	header := make([]byte, hdrLen)
	header[0], header[2], header[3] = 1, byte(hdrLen), 4 //nolint:gosec // G115: small test header length.
	nameIndex := writeIndex([][]byte{[]byte("TestCFF")})
	stringIndex := writeIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIndex := writeIndex(nil)
	charStringsIndex := writeIndex(r.charStrings)

	topAt := func(charsetAt, encodingAt, fdSelectAt, csAt, fdArrayAt int, topPrivate []byte) []byte {
		var d []byte
		d = append(d, r.topPrefix...)
		if r.cid {
			if r.ros != nil {
				d = append(d, r.ros...)
			} else {
				d = slices.Concat(d, fiveByteInt(391), fiveByteInt(392), fiveByteInt(0), []byte{12, 30})
			}
		}
		if r.charset != nil || r.tailCharset != nil {
			d = append(append(d, fiveByteInt(charsetAt)...), opCharset)
		} else if r.charsetOff != 0 {
			d = append(append(d, fiveByteInt(r.charsetOff)...), opCharset)
		}
		if r.tailEncoding != nil {
			d = append(append(d, fiveByteInt(encodingAt)...), opEncoding)
		}
		d = append(append(d, fiveByteInt(csAt)...), opCharStrings)
		if r.cid {
			d = append(append(d, fiveByteInt(fdArrayAt)...), 12, 36)
			d = append(append(d, fiveByteInt(fdSelectAt)...), 12, 37)
		}
		d = append(d, topPrivate...)
		d = append(d, r.topExtra...)
		return writeIndex([][]byte{d})
	}

	var dummyPriv []byte
	if r.privBuild != nil {
		dummyPriv, _ = r.privBuild(0)
	}
	var dummyFDArray []byte
	if r.fdBuild != nil {
		fds, _ := r.fdBuild(0)
		dummyFDArray = writeIndex(fds)
	}
	top0 := topAt(0, 0, 0, 0, 0, dummyPriv)
	at := len(header) + len(nameIndex) + len(top0) + len(stringIndex) + len(gsubrIndex)
	charsetAt := at
	at += len(r.charset)
	fdSelectAt := at
	at += len(r.fdSelect)
	csAt := at
	at += len(charStringsIndex)
	fdArrayAt := at
	at += len(dummyFDArray)
	tailAt := at

	var topPrivate, tail []byte
	if r.privBuild != nil {
		topPrivate, tail = r.privBuild(tailAt)
	}
	var fdArray []byte
	if r.fdBuild != nil {
		fds, fdTail := r.fdBuild(tailAt)
		fdArray = writeIndex(fds)
		tail = append(tail, fdTail...)
	}
	eofAt := tailAt + len(tail)
	if r.tailCharset != nil {
		charsetAt = eofAt
	}
	encodingAt := eofAt
	if r.tailFDSelect != nil {
		fdSelectAt = eofAt
	}
	top := topAt(charsetAt, encodingAt, fdSelectAt, csAt, fdArrayAt, topPrivate)
	return slices.Concat(header, nameIndex, top, stringIndex, gsubrIndex,
		r.charset, r.fdSelect, charStringsIndex, fdArray, tail,
		r.tailCharset, r.tailEncoding, r.tailFDSelect)
}

func defaultNamePriv(tailAt int) ([]byte, []byte) {
	priv := []byte{139, opDefaultWidthX, 139, opNominalWidthX}
	return slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate}), priv
}

func defaultCIDFD(tailAt int) ([][]byte, []byte) {
	priv := []byte{139, opDefaultWidthX, 139, opNominalWidthX}
	fd := slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate})
	return [][]byte{fd}, priv
}

func TestSubsetInPlace_SharedAndEmptyPrivates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("shared private with local subrs and empty privates", func(t *testing.T) {
		t.Parallel()
		const totalFDs = 64
		// Local subr 0 pushes 400 and returns; subr 1 holds 4 KiB of padding so
		// duplicating the shared Private+Subrs block across 62 Font DICTs would
		// amplify the ~4.5 KiB input to over 250 KiB.
		subr0 := append(appendCharstringNumber(nil, 400), csReturn)
		subr1 := append(bytes.Repeat([]byte{139}, 4096), csReturn)
		localSubrs := writeIndex([][]byte{subr0, subr1})

		// GID 1 and GID 3 call local subr 0 (biased index -107 -> byte 32).
		cs0 := []byte{csEndchar}
		cs1 := []byte{32, csCallsubr, 139, 139, csRmoveto, csEndchar}
		cs2 := append(appendCharstringNumber(nil, 250), 139, 139, csRmoveto, csEndchar)
		cs3 := []byte{32, csCallsubr, 139, 139, csRmoveto, csEndchar}
		cs4 := append(appendCharstringNumber(nil, 350), 139, 139, csRmoveto, csEndchar)

		src := rawCFF{
			cid:         true,
			charset:     []byte{2, 0, 1, 0, 3},
			fdSelect:    []byte{0, 0, 15, 1, 31, 2},
			charStrings: [][]byte{cs0, cs1, cs2, cs3, cs4},
			fdBuild: func(tailAt int) ([][]byte, []byte) {
				base := slices.Concat(fiveByteInt(200), []byte{opDefaultWidthX}, fiveByteInt(100), []byte{opNominalWidthX})
				priv := slices.Concat(base, fiveByteInt(len(base)+6), []byte{opSubrs})
				sharedFD := slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate})
				fds := make([][]byte, totalFDs)
				for i := range fds {
					fds[i] = sharedFD
				}
				// FD 1 and FD 2 carry empty Private DICTs at distinct offsets;
				// both must normalize to (0, 0) rather than an EOF offset.
				fds[1] = slices.Concat(fiveByteInt(0), fiveByteInt(0), []byte{opPrivate})
				fds[2] = slices.Concat(fiveByteInt(0), fiveByteInt(tailAt), []byte{opPrivate})
				return fds, slices.Concat(priv, localSubrs)
			},
		}.build()

		out, err := SubsetInPlace(ctx, src, []uint16{3})
		if err != nil {
			t.Fatalf("SubsetInPlace: %v", err)
		}
		if len(out) >= len(src) {
			t.Errorf("shared Private DICT amplified output to %d bytes from %d", len(out), len(src))
		}
		after, err := readInPlaceSource(out)
		if err != nil {
			t.Fatalf("readInPlaceSource(out): %v", err)
		}
		privOf := func(idx int) [2]int {
			for _, e := range after.fds[idx].entries {
				if e.op == opPrivate {
					sz, off, ok := privateOperands(e)
					if !ok {
						t.Fatalf("FD %d: invalid rewritten opPrivate", idx)
					}
					return [2]int{sz, off}
				}
			}
			t.Fatalf("FD %d: missing opPrivate", idx)
			return [2]int{}
		}
		if p0, p15, p31 := privOf(0), privOf(15), privOf(31); p0[0] == 0 || p0 != p15 || p0 != p31 {
			t.Errorf("shared FDs took Private %v, %v, %v; want one shared non-empty block", p0, p15, p31)
		}
		if p1, p2 := privOf(1), privOf(2); p1 != [2]int{0, 0} || p2 != [2]int{0, 0} {
			t.Errorf("empty FDs took Private %v and %v, want (0, 0)", p1, p2)
		}
		if _, err := ParseFont(out); err != nil {
			t.Errorf("ParseFont(out): %v", err)
		}
		checkInPlace(t, src, out, map[int]bool{0: true, 3: true})
	})

	t.Run("all empty CID privates", func(t *testing.T) {
		t.Parallel()
		src := rawCFF{
			cid:      true,
			charset:  []byte{0, 0, 1},
			fdSelect: []byte{0, 0, 1},
			charStrings: [][]byte{
				{csEndchar},
				{139 + 50, 139, 139, csRmoveto, csEndchar},
			},
			fdBuild: func(_ int) ([][]byte, []byte) {
				empty := slices.Concat(fiveByteInt(0), fiveByteInt(0), []byte{opPrivate})
				return [][]byte{empty, empty}, nil
			},
		}.build()

		out, err := SubsetInPlace(ctx, src, nil)
		if err != nil {
			t.Fatalf("SubsetInPlace: %v", err)
		}
		after, err := readInPlaceSource(out)
		if err != nil {
			t.Fatalf("readInPlaceSource(out): %v", err)
		}
		for i, fd := range after.fds {
			for _, e := range fd.entries {
				if e.op == opPrivate {
					if sz, off, ok := privateOperands(e); !ok || sz != 0 || off != 0 {
						t.Errorf("FD %d opPrivate = (%d, %d, ok=%v), want (0, 0)", i, sz, off, ok)
					}
				}
			}
		}
		if _, err := ParseFont(out); err != nil {
			t.Errorf("ParseFont(out): %v", err)
		}
		checkInPlace(t, src, out, map[int]bool{0: true})
	})

	t.Run("empty name-keyed private and repeated Subrs last-wins", func(t *testing.T) {
		t.Parallel()
		emptyName := rawCFF{
			charset: []byte{0, 0, 1},
			charStrings: [][]byte{
				{csEndchar},
				{139 + 50, 139, 139, csRmoveto, csEndchar},
			},
			privBuild: func(_ int) ([]byte, []byte) {
				return slices.Concat(fiveByteInt(0), fiveByteInt(0), []byte{opPrivate}), nil
			},
		}.build()
		out, err := SubsetInPlace(ctx, emptyName, nil)
		if err != nil {
			t.Fatalf("SubsetInPlace(empty name-keyed): %v", err)
		}
		afterEmpty, err := readInPlaceSource(out)
		if err != nil {
			t.Fatalf("readInPlaceSource(empty name-keyed): %v", err)
		}
		if afterEmpty.private.subrs != nil {
			t.Errorf("empty name-keyed private synthesized Subrs INDEX")
		}
		for _, e := range afterEmpty.top {
			if e.op == opPrivate {
				if sz, off, ok := privateOperands(e); !ok || sz != 0 || off != 0 {
					t.Errorf("empty name-keyed opPrivate = (%d, %d, ok=%v), want (0, 0)", sz, off, ok)
				}
			}
		}
		checkInPlace(t, emptyName, out, map[int]bool{0: true})

		// A Private DICT repeating opSubrs resolves the last Subrs offset once.
		repeatedSubrs := rawCFF{
			charset: []byte{0, 0, 1},
			charStrings: [][]byte{
				{csEndchar},
				{32, csCallsubr, csEndchar},
			},
			privBuild: func(tailAt int) ([]byte, []byte) {
				priv := slices.Concat(fiveByteInt(99999), []byte{opSubrs}, fiveByteInt(12), []byte{opSubrs})
				subrs := writeIndex([][]byte{append(appendCharstringNumber(nil, 45), csReturn)})
				return slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate}), slices.Concat(priv, subrs)
			},
		}.build()
		if _, err := ParseFont(repeatedSubrs); err != nil {
			t.Errorf("ParseFont(repeated Subrs): %v", err)
		}
		outSubrs, err := SubsetInPlace(ctx, repeatedSubrs, nil)
		if err != nil {
			t.Fatalf("SubsetInPlace(repeated Subrs): %v", err)
		}
		checkInPlace(t, repeatedSubrs, outSubrs, map[int]bool{0: true})
	})
}

func TestSubsetInPlace_FDArrayLimits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// maxFDArray (256) Font DICTs sharing one Private DICT succeeds without
	// duplicating the Private block 256 times.
	valid256 := rawCFF{
		cid:         true,
		charset:     []byte{0, 0, 1},
		fdSelect:    []byte{0, 0, byte(maxFDArray - 1)},
		charStrings: [][]byte{{csEndchar}, {139 + 40, csEndchar}},
		fdBuild: func(tailAt int) ([][]byte, []byte) {
			priv := []byte{139, opDefaultWidthX}
			subrs := writeIndex([][]byte{append(bytes.Repeat([]byte{139}, 512), csReturn)})
			priv = slices.Concat(priv, fiveByteInt(len(priv)+6), []byte{opSubrs})
			fd := slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate})
			fds := make([][]byte, maxFDArray)
			for i := range fds {
				fds[i] = fd
			}
			return fds, slices.Concat(priv, subrs)
		},
	}.build()
	out256, err := SubsetInPlace(ctx, valid256, []uint16{1})
	if err != nil {
		t.Fatalf("SubsetInPlace with %d shared FDs: %v", maxFDArray, err)
	}
	if len(out256) > len(valid256)+512 {
		t.Errorf("256 shared FDs grew from %d to %d bytes", len(valid256), len(out256))
	}

	// More than maxFDArray (257) Font DICTs is refused.
	tooManyFDs := rawCFF{
		cid:         true,
		charset:     []byte{0},
		fdSelect:    []byte{0, 0},
		charStrings: [][]byte{{csEndchar}},
		fdBuild: func(tailAt int) ([][]byte, []byte) {
			priv := []byte{139, opDefaultWidthX}
			fd := slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate})
			fds := make([][]byte, maxFDArray+1)
			for i := range fds {
				fds[i] = fd
			}
			return fds, priv
		},
	}.build()
	if _, err := SubsetInPlace(ctx, tooManyFDs, nil); !errors.Is(err, ErrInvalidCFF) {
		t.Errorf("FDArray > maxFDArray: SubsetInPlace = %v, want ErrInvalidCFF", err)
	}
	if _, _, err := Charset(tooManyFDs); !errors.Is(err, ErrInvalidCFF) {
		t.Errorf("FDArray > maxFDArray: Charset = %v, want ErrInvalidCFF", err)
	}

	// Distinct overlapping Private DICTs (with no Subrs) exceeding
	// maxPrivateSpanFactor * len(data) are refused before parsing the DICT.
	overlappingPrivates := rawCFF{
		cid:         true,
		charset:     []byte{0},
		fdSelect:    []byte{0, 0},
		charStrings: [][]byte{{csEndchar}},
		fdBuild: func(tailAt int) ([][]byte, []byte) {
			const n = 16
			const blockLen = 1024
			block := bytes.Repeat([]byte{139, opDefaultWidthX}, blockLen/2)
			fds := make([][]byte, n)
			for i := range n {
				fds[i] = slices.Concat(fiveByteInt(blockLen-2*i), fiveByteInt(tailAt+2*i), []byte{opPrivate})
			}
			return fds, block
		},
	}.build()
	if _, err := SubsetInPlace(ctx, overlappingPrivates, nil); !errors.Is(err, ErrInvalidCFF) {
		t.Errorf("overlapping Private DICTs: SubsetInPlace = %v, want ErrInvalidCFF", err)
	}
	if _, _, err := Charset(overlappingPrivates); !errors.Is(err, ErrInvalidCFF) {
		t.Errorf("overlapping Private DICTs: Charset = %v, want ErrInvalidCFF", err)
	}

	// Distinct Private DICTs aliasing one Subrs INDEX (either large body or
	// many empty entries) past maxPrivateSpanFactor * len(data) are refused.
	for name, sharedSubrs := range map[string][]byte{
		"large body Subrs": writeIndex([][]byte{append(bytes.Repeat([]byte{139}, 2048), csReturn)}),
		"many empty Subrs": writeIndex(make([][]byte, 2000)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bomb := rawCFF{
				cid:         true,
				charset:     []byte{0},
				fdSelect:    []byte{0, 0},
				charStrings: [][]byte{{csEndchar}},
				fdBuild: func(tailAt int) ([][]byte, []byte) {
					const n = 32
					const privLen = 6
					subrsRelBase := n * privLen
					fds := make([][]byte, n)
					var tail []byte
					for i := range n {
						off := i * privLen
						priv := append(fiveByteInt(subrsRelBase-off), opSubrs)
						tail = append(tail, priv...)
						fds[i] = slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt+off), []byte{opPrivate})
					}
					tail = append(tail, sharedSubrs...)
					return fds, tail
				},
			}.build()
			if _, err := SubsetInPlace(ctx, bomb, nil); !errors.Is(err, ErrInvalidCFF) {
				t.Errorf("SubsetInPlace = %v, want ErrInvalidCFF", err)
			}
			if _, _, err := Charset(bomb); !errors.Is(err, ErrInvalidCFF) {
				t.Errorf("Charset = %v, want ErrInvalidCFF", err)
			}
		})
	}
}

func TestSubsetInPlace_Charsets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fourGlyphs := [][]byte{
		{csEndchar},
		{139 + 10, csEndchar},
		{139 + 20, csEndchar},
		{139 + 30, csEndchar},
	}

	for name, tc := range map[string]struct {
		id    int
		want2 int
	}{
		"ISOAdobe":     {0, 2},
		"Expert":       {1, expertCharsetSIDs[2]},
		"ExpertSubset": {2, expertSubsetCharsetSIDs[2]},
	} {
		t.Run("valid "+name, func(t *testing.T) {
			t.Parallel()
			src := rawCFF{
				charsetOff:  tc.id,
				charStrings: fourGlyphs,
				privBuild:   defaultNamePriv,
			}.build()
			sids, cidKeyed, err := Charset(src)
			if err != nil || cidKeyed || len(sids) != len(fourGlyphs) || sids[2] != tc.want2 {
				t.Fatalf("Charset = (%v, %v, %v), want GID 2 SID %d", sids, cidKeyed, err, tc.want2)
			}
			out, err := SubsetInPlace(ctx, src, []uint16{2})
			if err != nil {
				t.Fatalf("SubsetInPlace: %v", err)
			}
			checkInPlace(t, src, out, map[int]bool{0: true, 2: true})
		})
	}

	nGlyphs := func(n int) [][]byte {
		cs := make([][]byte, n)
		for i := range cs {
			cs[i] = []byte{csEndchar}
		}
		return cs
	}

	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"truncated format 0": {
			data: rawCFF{tailCharset: []byte{0, 0, 1, 0, 2}, charStrings: fourGlyphs, privBuild: defaultNamePriv}.build(),
			want: ErrTruncated,
		},
		"truncated format 1": {
			data: rawCFF{tailCharset: []byte{1, 0, 1, 0}, charStrings: fourGlyphs, privBuild: defaultNamePriv}.build(),
			want: ErrTruncated,
		},
		"truncated format 2": {
			data: rawCFF{tailCharset: []byte{2, 0, 1, 0, 1}, charStrings: fourGlyphs, privBuild: defaultNamePriv}.build(),
			want: ErrTruncated,
		},
		"format 1 Card16 wrap": {
			data: rawCFF{charset: []byte{1, 0xFF, 0xFF, 2}, charStrings: fourGlyphs, privBuild: defaultNamePriv}.build(),
			want: ErrInvalidCFF,
		},
		"format 2 Card16 wrap": {
			data: rawCFF{charset: []byte{2, 0xFF, 0xFA, 0, 10}, charStrings: fourGlyphs, privBuild: defaultNamePriv}.build(),
			want: ErrInvalidCFF,
		},
		"unknown charset format": {
			data: rawCFF{charset: []byte{9, 0, 1, 0, 2, 0, 3}, charStrings: fourGlyphs, privBuild: defaultNamePriv}.build(),
			want: ErrInvalidCFF,
		},
		"charset offset in header": {
			data: rawCFF{hdrSize: 8, charsetOff: 6, charStrings: fourGlyphs, privBuild: defaultNamePriv}.build(),
			want: ErrInvalidCFF,
		},
		"oversized ISOAdobe": {
			data: rawCFF{charsetOff: 0, charStrings: nGlyphs(isoAdobeCharsetLen + 1), privBuild: defaultNamePriv}.build(),
			want: ErrInvalidCFF,
		},
		"oversized Expert": {
			data: rawCFF{charsetOff: 1, charStrings: nGlyphs(len(expertCharsetSIDs) + 1), privBuild: defaultNamePriv}.build(),
			want: ErrInvalidCFF,
		},
		"oversized ExpertSubset": {
			data: rawCFF{charsetOff: 2, charStrings: nGlyphs(len(expertSubsetCharsetSIDs) + 1), privBuild: defaultNamePriv}.build(),
			want: ErrInvalidCFF,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := SubsetInPlace(ctx, tc.data, nil); !errors.Is(err, tc.want) {
				t.Errorf("SubsetInPlace = %v, want %v", err, tc.want)
			}
			if _, _, err := Charset(tc.data); !errors.Is(err, tc.want) {
				t.Errorf("Charset = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestSubsetInPlace_MalformedDictsAndBounds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	twoGlyphs := [][]byte{{csEndchar}, {139 + 40, csEndchar}}
	cidCharset := []byte{0, 0, 1}
	cidFDSelect := []byte{0, 0, 0}

	// Nibble-encoded real numbers: 10.5 (0x10 0xa5 0xff) and 9e308 (+Inf: 0x9b 0x30 0x8f).
	realHalf := []byte{30, 0x10, 0xa5, 0xff}
	realInf := []byte{30, 0x9b, 0x30, 0x8f}

	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"non-integer Private size": {
			data: rawCFF{
				charStrings: twoGlyphs,
				privBuild: func(tailAt int) ([]byte, []byte) {
					return slices.Concat(realHalf, fiveByteInt(tailAt), []byte{opPrivate}), make([]byte, 16)
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"infinite Private offset": {
			data: rawCFF{
				charStrings: twoGlyphs,
				privBuild: func(_ int) ([]byte, []byte) {
					return slices.Concat(fiveByteInt(2), realInf, []byte{opPrivate}), make([]byte, 16)
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"one-operand Private in name-keyed Top DICT": {
			data: rawCFF{
				charStrings: twoGlyphs,
				privBuild: func(_ int) ([]byte, []byte) {
					return append(fiveByteInt(4), opPrivate), nil
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"missing Private in name-keyed Top DICT": {
			data: rawCFF{
				charStrings: twoGlyphs,
			}.build(),
			want: ErrInvalidCFF,
		},
		"non-empty Private at offset 0": {
			data: rawCFF{
				charStrings: twoGlyphs,
				privBuild: func(_ int) ([]byte, []byte) {
					return slices.Concat(fiveByteInt(4), fiveByteInt(0), []byte{opPrivate}), nil
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"non-empty Private inside extended header": {
			data: rawCFF{
				hdrSize:     8,
				charStrings: twoGlyphs,
				privBuild: func(_ int) ([]byte, []byte) {
					return slices.Concat(fiveByteInt(2), fiveByteInt(4), []byte{opPrivate}), nil
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"CID Font DICT missing Private": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild: func(_ int) ([][]byte, []byte) {
					return [][]byte{{}}, nil
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"CID Font DICT non-empty Private at offset 0": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild: func(_ int) ([][]byte, []byte) {
					fd := slices.Concat(fiveByteInt(4), fiveByteInt(0), []byte{opPrivate})
					return [][]byte{fd}, nil
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"CID second empty Private offset past EOF": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild: func(_ int) ([][]byte, []byte) {
					fd0 := slices.Concat(fiveByteInt(0), fiveByteInt(0), []byte{opPrivate})
					fd1 := slices.Concat(fiveByteInt(0), fiveByteInt(999999), []byte{opPrivate})
					return [][]byte{fd0, fd1}, nil
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"CID Top DICT with malformed Private": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
				topExtra:    append(fiveByteInt(10), opPrivate),
			}.build(),
			want: ErrInvalidCFF,
		},
		"CID Top DICT with negative Private": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
				topExtra:    []byte{139 + 10, 139 - 5, opPrivate},
			}.build(),
			want: ErrInvalidCFF,
		},
		"CID Top DICT with valid Private": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
				topExtra:    slices.Concat(fiveByteInt(0), fiveByteInt(0), []byte{opPrivate}),
			}.build(),
			want: ErrSubsetUnsupported,
		},
		"ROS not first in Top DICT": {
			data: rawCFF{
				cid:         true,
				topPrefix:   []byte{139, 139, 139, 139, opFontBBox},
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"ROS with two operands": {
			data: rawCFF{
				cid:         true,
				ros:         slices.Concat(fiveByteInt(391), fiveByteInt(392), []byte{12, 30}),
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"ROS Registry SID past String INDEX": {
			data: rawCFF{
				cid:         true,
				ros:         slices.Concat(fiveByteInt(500), fiveByteInt(392), fiveByteInt(0), []byte{12, 30}),
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"ROS Ordering SID past String INDEX": {
			data: rawCFF{
				cid:         true,
				ros:         slices.Concat(fiveByteInt(391), fiveByteInt(500), fiveByteInt(0), []byte{12, 30}),
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"ROS with infinite supplement": {
			data: rawCFF{
				cid:         true,
				ros:         slices.Concat(fiveByteInt(391), fiveByteInt(392), realInf, []byte{12, 30}),
				charset:     cidCharset,
				fdSelect:    cidFDSelect,
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"name-keyed malformed FDArray": {
			data: rawCFF{
				charStrings: twoGlyphs,
				privBuild:   defaultNamePriv,
				topExtra:    []byte{12, 36},
			}.build(),
			want: ErrInvalidCFF,
		},
		"name-keyed negative Encoding": {
			data: rawCFF{
				charStrings: twoGlyphs,
				privBuild:   defaultNamePriv,
				topExtra:    []byte{134, opEncoding},
			}.build(),
			want: ErrInvalidCFF,
		},
		"name-keyed Encoding offset in header": {
			data: rawCFF{
				hdrSize:     8,
				charStrings: twoGlyphs,
				privBuild:   defaultNamePriv,
				topExtra:    append(fiveByteInt(4), opEncoding),
			}.build(),
			want: ErrInvalidCFF,
		},
		"truncated Encoding format 1": {
			data: rawCFF{
				charStrings:  twoGlyphs,
				privBuild:    defaultNamePriv,
				tailEncoding: []byte{1, 200},
			}.build(),
			want: ErrTruncated,
		},
		"truncated Encoding supplement": {
			data: rawCFF{
				charStrings:  twoGlyphs,
				privBuild:    defaultNamePriv,
				tailEncoding: []byte{0x80, 1, 0x41, 2, 0x42, 0, 1},
			}.build(),
			want: ErrTruncated,
		},
		"invalid earlier Subrs operand before valid Subrs": {
			data: rawCFF{
				charStrings: twoGlyphs,
				privBuild: func(tailAt int) ([]byte, []byte) {
					priv := slices.Concat(fiveByteInt(0), []byte{opSubrs}, fiveByteInt(12), []byte{opSubrs})
					subrs := writeIndex([][]byte{{csReturn}})
					return slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate}), slices.Concat(priv, subrs)
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"Subrs offset MaxInt32 overflow": {
			data: rawCFF{
				charStrings: twoGlyphs,
				privBuild: func(tailAt int) ([]byte, []byte) {
					priv := append(fiveByteInt(math.MaxInt32), opSubrs)
					return slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate}), priv
				},
			}.build(),
			want: ErrInvalidCFF,
		},
		"FDSelect format 0 truncated": {
			data: rawCFF{
				cid:          true,
				charset:      cidCharset,
				tailFDSelect: []byte{0, 0},
				charStrings:  twoGlyphs,
				fdBuild:      defaultCIDFD,
			}.build(),
			want: ErrTruncated,
		},
		"FDSelect format 0 index past FDArray": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    []byte{0, 0, 1},
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"FDSelect format 3 truncated": {
			data: rawCFF{
				cid:          true,
				charset:      cidCharset,
				tailFDSelect: []byte{3, 0, 5, 0, 0, 0},
				charStrings:  twoGlyphs,
				fdBuild:      defaultCIDFD,
			}.build(),
			want: ErrTruncated,
		},
		"FDSelect format 3 zero ranges": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    []byte{3, 0, 0, 0, 2},
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"FDSelect format 3 index past FDArray": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    []byte{3, 0, 1, 0, 0, 1, 0, 2},
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"FDSelect format 3 empty range": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    []byte{3, 0, 2, 0, 0, 0, 0, 0, 0, 0, 2},
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"FDSelect format 3 unsorted ranges": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    []byte{3, 0, 2, 0, 0, 0, 0, 2, 0, 0, 1},
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
		"FDSelect format 3 range past numGlyphs": {
			data: rawCFF{
				cid:         true,
				charset:     cidCharset,
				fdSelect:    []byte{3, 0, 2, 0, 0, 0, 0, 5, 0, 0, 2},
				charStrings: twoGlyphs,
				fdBuild:     defaultCIDFD,
			}.build(),
			want: ErrInvalidCFF,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := SubsetInPlace(ctx, tc.data, nil); !errors.Is(err, tc.want) {
				t.Errorf("SubsetInPlace = %v, want %v", err, tc.want)
			}
			if _, _, err := Charset(tc.data); !errors.Is(err, tc.want) {
				t.Errorf("Charset = %v, want %v", err, tc.want)
			}
		})
	}

	// ParseFont shares readPrivateBlock and must also refuse header-overlapping
	// Private DICTs and malformed Subrs offsets directly.
	for name, prog := range map[string][]byte{
		"header-overlapping Private": rawCFF{
			hdrSize:     8,
			charStrings: twoGlyphs,
			privBuild: func(_ int) ([]byte, []byte) {
				return slices.Concat(fiveByteInt(2), fiveByteInt(4), []byte{opPrivate}), nil
			},
		}.build(),
		"Subrs offset MaxInt32": rawCFF{
			charStrings: twoGlyphs,
			privBuild: func(tailAt int) ([]byte, []byte) {
				priv := append(fiveByteInt(math.MaxInt32), opSubrs)
				return slices.Concat(fiveByteInt(len(priv)), fiveByteInt(tailAt), []byte{opPrivate}), priv
			},
		}.build(),
	} {
		t.Run("ParseFont "+name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseFont(prog); !errors.Is(err, ErrInvalidCFF) {
				t.Errorf("ParseFont = %v, want ErrInvalidCFF", err)
			}
		})
	}
}

// TestSubsetInPlace_ToleratedCIDPrograms checks the CID-keyed programs that
// bend the format where FreeType still reads one meaning: they subset, and
// each glyph keeps its CID and its Font DICT.
func TestSubsetInPlace_ToleratedCIDPrograms(t *testing.T) {
	t.Parallel()
	twoGlyphs := [][]byte{{csEndchar}, {139 + 40, csEndchar}}
	for name, tc := range map[string]struct {
		prog rawCFF
		fds  []byte
	}{
		"ISOAdobe charset":                 {rawCFF{fdSelect: []byte{0, 0, 1}}, []byte{0, 1}},
		"predefined encoding":              {rawCFF{charset: []byte{0, 0, 1}, fdSelect: []byte{0, 0, 1}, topExtra: []byte{139, opEncoding}}, []byte{0, 1}},
		"FDSelect from glyph 1":            {rawCFF{charset: []byte{0, 0, 1}, fdSelect: []byte{3, 0, 1, 0, 1, 1, 0, 2}}, []byte{0, 1}},
		"FDSelect short of the last glyph": {rawCFF{charset: []byte{0, 0, 1}, fdSelect: []byte{3, 0, 1, 0, 0, 1, 0, 1}}, []byte{1, 0}},
		"FDSelect past the last glyph":     {rawCFF{charset: []byte{0, 0, 1}, fdSelect: []byte{3, 0, 1, 0, 0, 1, 0, 9}}, []byte{1, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			prog := tc.prog
			prog.cid, prog.charStrings = true, twoGlyphs
			prog.fdBuild = func(tailAt int) ([][]byte, []byte) {
				fds, tail := defaultCIDFD(tailAt)
				return append(fds, fds[0]), tail
			}
			out, err := SubsetInPlace(context.Background(), prog.build(), nil)
			if err != nil {
				t.Fatalf("SubsetInPlace: %v", err)
			}
			src, err := readInPlaceSource(out)
			if err != nil {
				t.Fatalf("reading the subset: %v", err)
			}
			if !slices.Equal(src.charset, []int{0, 1}) || !bytes.Equal(src.fdForGID, tc.fds) {
				t.Errorf("CIDs %v, Font DICTs %v; want [0 1], %v", src.charset, src.fdForGID, tc.fds)
			}
		})
	}
}

func TestSubsetInPlace_DoesNotMutateKeep(t *testing.T) {
	t.Parallel()
	// Glyph 2 calls an out-of-range local subr, leaving its width scan
	// unsettled so SubsetInPlace appends it internally.
	src := rawCFF{
		charStrings: [][]byte{
			{csEndchar},
			{139 + 20, csEndchar},
			{139, csCallsubr, csEndchar},
		},
		privBuild: defaultNamePriv,
	}.build()

	backing := []uint16{1, 99, 99}
	if _, err := SubsetInPlace(context.Background(), src, backing[:1]); err != nil {
		t.Fatalf("SubsetInPlace: %v", err)
	}
	if backing[1] != 99 || backing[2] != 99 {
		t.Errorf("caller keep backing array mutated: %v", backing)
	}
}
