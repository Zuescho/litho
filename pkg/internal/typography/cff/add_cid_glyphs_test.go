package cff

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

type testCIDCFFOpts struct {
	cids              []uint16
	charStrings       [][]byte
	omitCharset       bool
	predefinedCharset int
	rawCharset        []byte
	cidCount          *int
	fdCount           int
	fdSelect          []byte
	fd0DefaultWidthX  *float64
	fd0NominalWidthX  *float64
	topFontMatrix     []byte
	fd0FontMatrix     []byte
	sharedPrivate     bool
	rosNotFirst       bool
	uniqueID          bool
}

func ptrFloat(v float64) *float64 { return &v }
func ptrInt(v int) *int           { return &v }

// buildTestCIDCFF builds a valid CID-keyed CFF version 1.0 program for unit
// and fuzz tests.
func buildTestCIDCFF(opts testCIDCFFOpts) []byte {
	numGlyphs := len(opts.cids) + 1
	cs := opts.charStrings
	if len(cs) == 0 {
		cs = make([][]byte, numGlyphs)
		for i := range cs {
			cs[i] = []byte{csEndchar}
		}
	}
	fdCount := max(opts.fdCount, 1)
	fdSelect := opts.fdSelect
	if len(fdSelect) == 0 {
		fdSelect = make([]byte, 1+len(cs))
		fdSelect[0] = 0
	}

	var charset []byte
	switch {
	case len(opts.rawCharset) > 0:
		charset = opts.rawCharset
	case !opts.omitCharset && opts.predefinedCharset == 0:
		charset = []byte{0}
		for _, c := range opts.cids {
			charset = binary.BigEndian.AppendUint16(charset, c)
		}
	}

	privCount := fdCount
	if opts.sharedPrivate {
		privCount = 1
	}
	privates := make([][]byte, privCount)
	for i := range privCount {
		var p []byte
		if i == 0 {
			if opts.fd0DefaultWidthX != nil {
				p = append(p, fiveByteInt(int(*opts.fd0DefaultWidthX))...)
				p = append(p, opDefaultWidthX)
			}
			if opts.fd0NominalWidthX != nil {
				p = append(p, fiveByteInt(int(*opts.fd0NominalWidthX))...)
				p = append(p, opNominalWidthX)
			}
		}
		privates[i] = p
	}

	header := []byte{1, 0, 4, 4}
	nameIndex := writeIndex([][]byte{[]byte("HiddenHorzOCR")})
	stringIndex := writeIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIndex := writeIndex(nil)
	charStringsIndex := writeIndex(cs)

	buildFDArray := func(privOffs []int) []byte {
		dicts := make([][]byte, fdCount)
		for i := range fdCount {
			pIdx := i
			if opts.sharedPrivate {
				pIdx = 0
			}
			var d []byte
			if i == 0 && len(opts.fd0FontMatrix) > 0 {
				d = append(d, opts.fd0FontMatrix...)
			}
			d = append(d, slices.Concat(fiveByteInt(len(privates[pIdx])), fiveByteInt(privOffs[pIdx]), []byte{opPrivate})...)
			dicts[i] = d
		}
		return writeIndex(dicts)
	}

	buildTopDict := func(charsetOff, fdSelectOff, charStringsOff, fdArrayOff int) []byte {
		var d []byte
		ros := slices.Concat(fiveByteInt(391), fiveByteInt(392), fiveByteInt(0), []byte{12, 30})
		if !opts.rosNotFirst {
			// ROS (12 30) must be the first operator in a CID-keyed Top DICT
			// (Adobe Technical Note #5176, section 18).
			d = append(d, ros...)
		}
		if len(opts.topFontMatrix) > 0 {
			d = append(d, opts.topFontMatrix...)
		}
		if opts.uniqueID {
			d = append(d, fiveByteInt(42)...)
			d = append(d, opUniqueID)
			d = append(d, fiveByteInt(1)...)
			d = append(d, opXUID)
		}
		if opts.cidCount != nil {
			d = append(d, fiveByteInt(*opts.cidCount)...)
			d = append(d, dictEntry{op: opCIDCount}.opBytes()...)
		}
		switch {
		case opts.predefinedCharset > 0:
			d = append(d, fiveByteInt(opts.predefinedCharset)...)
			d = append(d, opCharset)
		case !opts.omitCharset || len(opts.rawCharset) > 0:
			d = append(d, fiveByteInt(charsetOff)...)
			d = append(d, opCharset)
		}
		d = append(d, fiveByteInt(fdSelectOff)...)
		d = append(d, dictEntry{op: opFDSelect}.opBytes()...)
		d = append(d, fiveByteInt(charStringsOff)...)
		d = append(d, opCharStrings)
		d = append(d, fiveByteInt(fdArrayOff)...)
		d = append(d, dictEntry{op: opFDArray}.opBytes()...)
		if opts.rosNotFirst {
			d = append(d, ros...)
		}
		return d
	}

	zeroPrivOffs := make([]int, privCount)
	topIndexLen := len(writeIndex([][]byte{buildTopDict(0, 0, 0, 0)}))
	at := len(header) + len(nameIndex) + topIndexLen + len(stringIndex) + len(gsubrIndex)
	charsetOff := at
	at += len(charset)
	fdSelectOff := at
	at += len(fdSelect)
	charStringsOff := at
	at += len(charStringsIndex)
	fdArrayOff := at
	at += len(buildFDArray(zeroPrivOffs))
	privOffs := make([]int, privCount)
	for i, p := range privates {
		privOffs[i] = at
		at += len(p)
	}

	topIndex := writeIndex([][]byte{buildTopDict(charsetOff, fdSelectOff, charStringsOff, fdArrayOff)})
	fdArray := buildFDArray(privOffs)
	out := slices.Concat(header, nameIndex, topIndex, stringIndex, gsubrIndex, charset, fdSelect, charStringsIndex, fdArray)
	for _, p := range privates {
		out = append(out, p...)
	}
	return out
}

func readTestCIDCount(t *testing.T, data []byte) (int, bool) {
	t.Helper()
	src, err := readInPlaceSource(context.Background(), data, ErrUnsupported)
	if err != nil {
		t.Fatalf("readInPlaceSource: %v", err)
	}
	for _, e := range src.top {
		if e.op == opCIDCount {
			return e.intOperand(), true
		}
	}
	return 0, false
}

func TestAddEmptyCIDGlyphs_OneGlyphStub(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	src := buildTestCIDCFF(testCIDCFFOpts{
		cidCount: ptrInt(1),
		uniqueID: true,
	})
	glyphs := []EmptyCIDGlyph{
		{CID: 9633, Width: ptrFloat(1000)},
		{CID: 65, Width: ptrFloat(600)},
		{CID: 3, Width: ptrFloat(500)},
	}

	out, changed, err := AddEmptyCIDGlyphs(ctx, src, glyphs)
	if err != nil {
		t.Fatalf("AddEmptyCIDGlyphs: %v", err)
	}
	if !changed {
		t.Fatal("changed = false, want true")
	}

	valid, err := ValidCIDs(out)
	if err != nil {
		t.Fatalf("ValidCIDs: %v", err)
	}
	for _, cid := range []uint16{0, 3, 65, 9633} {
		if !valid[cid] {
			t.Errorf("CID %d missing from ValidCIDs", cid)
		}
	}
	if len(valid) != 4 {
		t.Errorf("ValidCIDs has %d entries, want 4", len(valid))
	}

	widths, err := CIDWidths(ctx, out)
	if err != nil {
		t.Fatalf("CIDWidths: %v", err)
	}
	wantWidths := map[uint16]float64{0: 0, 3: 500, 65: 600, 9633: 1000}
	if !maps.Equal(widths, wantWidths) {
		t.Errorf("CIDWidths = %v, want %v", widths, wantWidths)
	}

	parsed, err := readInPlaceSource(ctx, out, ErrUnsupported)
	if err != nil {
		t.Fatalf("readInPlaceSource(out): %v", err)
	}
	if len(parsed.top) == 0 || parsed.top[0].op != opROS {
		t.Errorf("first Top DICT op = %v, want opROS (%d)", parsed.top[0].op, opROS)
	}
	for _, e := range parsed.top {
		if e.op == opUniqueID || e.op == opXUID {
			t.Errorf("Top DICT retained op %d, want UniqueID/XUID stripped", e.op)
		}
	}
	if !slices.Equal(parsed.charset, []int{0, 3, 65, 9633}) {
		t.Errorf("charset = %v, want [0 3 65 9633]", parsed.charset)
	}

	cidCount, hasCIDCount := readTestCIDCount(t, out)
	if !hasCIDCount || cidCount != 9634 {
		t.Errorf("CIDCount = (%d, %v), want (9634, true)", cidCount, hasCIDCount)
	}

	font, err := ParseFont(out)
	if err != nil {
		t.Fatalf("ParseFont(out): %v", err)
	}
	for _, tc := range []struct {
		cid uint16
		adv float64
	}{
		{3, 500},
		{65, 600},
		{9633, 1000},
	} {
		gid, ok := font.GlyphForCID(int(tc.cid))
		if !ok {
			t.Fatalf("GlyphForCID(%d): not found", tc.cid)
		}
		g, err := font.Glyph(ctx, gid)
		if err != nil {
			t.Fatalf("Glyph(%d): %v", gid, err)
		}
		if !g.Path.Empty() {
			t.Errorf("Glyph(%d) drew %d path ops, want empty", gid, len(g.Path.Ops))
		}
		if g.Advance != tc.adv {
			t.Errorf("Glyph(%d) advance = %v, want %v", gid, g.Advance, tc.adv)
		}
	}
}

func TestAddEmptyCIDGlyphs_OmittedCharsetAndCIDCount(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("omitted charset and omitted CIDCount below default", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{omitCharset: true})
		out, changed, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: 42, Width: ptrFloat(500)}})
		if err != nil || !changed {
			t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
		}
		valid, err := ValidCIDs(out)
		if err != nil || !valid[42] {
			t.Fatalf("ValidCIDs: valid=%v err=%v", valid, err)
		}
		if _, present := readTestCIDCount(t, out); present {
			t.Error("CIDCount was appended for CID 42 < 8720 when source omitted it")
		}
	})

	t.Run("omitted CIDCount with CID at default threshold", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{omitCharset: true})
		out, changed, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: defaultCIDCount}})
		if err != nil || !changed {
			t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
		}
		cidCount, present := readTestCIDCount(t, out)
		if !present || cidCount != defaultCIDCount+1 {
			t.Errorf("CIDCount = (%d, %v), want (%d, true)", cidCount, present, defaultCIDCount+1)
		}
	})

	t.Run("predefined charset replaced by custom charset", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{predefinedCharset: 1})
		out, changed, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: 500}})
		if err != nil || !changed {
			t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
		}
		parsed, err := readInPlaceSource(ctx, out, ErrUnsupported)
		if err != nil {
			t.Fatalf("readInPlaceSource: %v", err)
		}
		if parsed.charsetOffset <= 2 {
			t.Errorf("charsetOffset = %d, want custom offset > 2", parsed.charsetOffset)
		}
		if !slices.Equal(parsed.charset, []int{0, 500}) {
			t.Errorf("charset = %v, want [0 500]", parsed.charset)
		}
	})

	t.Run("existing large CIDCount is never shrunk", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{cidCount: ptrInt(20000)})
		out, changed, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: 50}})
		if err != nil || !changed {
			t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
		}
		cidCount, present := readTestCIDCount(t, out)
		if !present || cidCount != 20000 {
			t.Errorf("CIDCount = (%d, %v), want (20000, true)", cidCount, present)
		}
	})
}

func TestAddEmptyCIDGlyphs_PartialSubsetAndMultiFD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Existing glyphs: GID 0 (.notdef, FD 0), GID 1 (CID 10, FD 1), GID 2 (CID 20, FD 0).
	existingCS := [][]byte{
		{csEndchar},
		append(appendCharstringNumber(nil, 450), csEndchar),
		append(appendCharstringNumber(nil, 700), csEndchar),
	}
	// Format 3 FDSelect: [0,1)->FD0, [1,2)->FD1, [2,3)->FD0, sentinel=3.
	fmt3 := []byte{
		3, 0, 3,
		0, 0, 0,
		0, 1, 1,
		0, 2, 0,
		0, 3,
	}
	src := buildTestCIDCFF(testCIDCFFOpts{
		cids:        []uint16{10, 20},
		charStrings: existingCS,
		fdCount:     2,
		fdSelect:    fmt3,
	})

	// Add 20 new CIDs so format 3 is smaller than format 0 (1+23 = 24 vs 3+3*3+2 = 14).
	glyphs := make([]EmptyCIDGlyph, 0, 20)
	for i := range 20 {
		glyphs = append(glyphs, EmptyCIDGlyph{
			CID:   uint16(100 + i), //nolint:gosec // G115: 100+i is in [100, 119].
			Width: ptrFloat(500),
		})
	}
	out, changed, err := AddEmptyCIDGlyphs(ctx, src, glyphs)
	if err != nil || !changed {
		t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
	}

	parsed, err := readInPlaceSource(ctx, out, ErrUnsupported)
	if err != nil {
		t.Fatalf("readInPlaceSource: %v", err)
	}
	if len(parsed.charStrings) != 23 {
		t.Fatalf("len(charStrings) = %d, want 23", len(parsed.charStrings))
	}
	for gid := range 3 {
		if !bytes.Equal(parsed.charStrings[gid], existingCS[gid]) {
			t.Errorf("existing GID %d charstring changed", gid)
		}
	}
	if parsed.fdSelect[0] != 3 {
		t.Errorf("FDSelect format = %d, want 3 (more compact than format 0)", parsed.fdSelect[0])
	}
	fds, err := decodeFDSelect(parsed.fdSelect, len(parsed.charStrings), len(parsed.fds))
	if err != nil {
		t.Fatalf("decodeFDSelect(out): %v", err)
	}
	if fds[0] != 0 || fds[1] != 1 || fds[2] != 0 {
		t.Errorf("existing FD assignments = %v, want [0 1 0]", fds[:3])
	}
	for gid := 3; gid < len(fds); gid++ {
		if fds[gid] != 0 {
			t.Errorf("added GID %d assigned to FD %d, want 0", gid, fds[gid])
		}
	}
}

func TestAddEmptyCIDGlyphs_Widths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	src := buildTestCIDCFF(testCIDCFFOpts{
		fd0DefaultWidthX: ptrFloat(1000),
		fd0NominalWidthX: ptrFloat(500),
	})
	glyphs := []EmptyCIDGlyph{
		{CID: 1, Width: nil},             // takes defaultWidthX (1000), 1-byte endchar
		{CID: 2, Width: ptrFloat(1000)},  // matches defaultWidthX, 1-byte endchar
		{CID: 3, Width: ptrFloat(600)},   // nominalWidthX + 100
		{CID: 4, Width: ptrFloat(250.5)}, // fractional 16.16 operand
		{CID: 5, Width: ptrFloat(0)},     // nominalWidthX - 500
		{CID: 6, Width: ptrFloat(math.NaN())},
		{CID: 7, Width: ptrFloat(math.Inf(1))},
		{CID: 8, Width: ptrFloat(1e12)},
	}

	out, changed, err := AddEmptyCIDGlyphs(ctx, src, glyphs)
	if err != nil || !changed {
		t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
	}

	parsed, err := readInPlaceSource(ctx, out, ErrUnsupported)
	if err != nil {
		t.Fatalf("readInPlaceSource: %v", err)
	}
	// GID 1 (CID 1), GID 2 (CID 2), GIDs 6-8 (non-finite/out-of-range) must emit bare endchar.
	for _, gid := range []int{1, 2, 6, 7, 8} {
		if !bytes.Equal(parsed.charStrings[gid], []byte{csEndchar}) {
			t.Errorf("GID %d charstring = %x, want 0e (bare endchar)", gid, parsed.charStrings[gid])
		}
	}

	widths, err := CIDWidths(ctx, out)
	if err != nil {
		t.Fatalf("CIDWidths: %v", err)
	}
	for cid, want := range map[uint16]float64{
		1: 1000,
		2: 1000,
		3: 600,
		4: 250.5,
		5: 0,
		6: 1000,
		7: 1000,
		8: 1000,
	} {
		if got := widths[cid]; math.Abs(got-want) > 1e-3 {
			t.Errorf("CID %d width = %v, want %v", cid, got, want)
		}
	}
}

func TestAddEmptyCIDGlyphs_IgnoresCIDZeroAndPresentCIDs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	src := buildTestCIDCFF(testCIDCFFOpts{cids: []uint16{5, 10}})
	origCopy := bytes.Clone(src)

	out, changed, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: 0}, {CID: 5}, {CID: 10}})
	if err != nil {
		t.Fatalf("AddEmptyCIDGlyphs no-op: %v", err)
	}
	if changed {
		t.Error("changed = true for CID 0 and already-present CIDs, want false")
	}
	if !bytes.Equal(out, origCopy) {
		t.Error("no-op returned different bytes")
	}

	out2, changed2, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{
		{CID: 0},
		{CID: 5},
		{CID: 20, Width: ptrFloat(400)},
		{CID: 20, Width: ptrFloat(999)},
	})
	if err != nil || !changed2 {
		t.Fatalf("AddEmptyCIDGlyphs mixed: changed=%v err=%v", changed2, err)
	}
	if !bytes.Equal(src, origCopy) {
		t.Error("AddEmptyCIDGlyphs mutated caller's input buffer")
	}
	valid, err := ValidCIDs(out2)
	if err != nil {
		t.Fatalf("ValidCIDs: %v", err)
	}
	if len(valid) != 4 || !valid[0] || !valid[5] || !valid[10] || !valid[20] {
		t.Errorf("ValidCIDs = %v, want {0, 5, 10, 20}", valid)
	}
	widths, err := CIDWidths(ctx, out2)
	if err != nil {
		t.Fatalf("CIDWidths: %v", err)
	}
	if widths[20] != 400 {
		t.Errorf("CID 20 width = %v, want 400 (first entry wins)", widths[20])
	}
}

func TestAddEmptyCIDGlyphs_DeterminismAndIdempotency(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	src := buildTestCIDCFF(testCIDCFFOpts{cidCount: ptrInt(1)})
	g1 := []EmptyCIDGlyph{
		{CID: 300, Width: ptrFloat(500)},
		{CID: 10, Width: ptrFloat(250)},
		{CID: 42, Width: ptrFloat(600)},
	}
	g2 := []EmptyCIDGlyph{
		{CID: 42, Width: ptrFloat(600)},
		{CID: 300, Width: ptrFloat(500)},
		{CID: 10, Width: ptrFloat(250)},
	}

	out1, changed1, err := AddEmptyCIDGlyphs(ctx, src, g1)
	if err != nil || !changed1 {
		t.Fatalf("first call: changed=%v err=%v", changed1, err)
	}
	out2, changed2, err := AddEmptyCIDGlyphs(ctx, src, g2)
	if err != nil || !changed2 {
		t.Fatalf("second call: changed=%v err=%v", changed2, err)
	}
	if !bytes.Equal(out1, out2) {
		t.Error("permuted input produced non-deterministic bytes")
	}

	out3, changed3, err := AddEmptyCIDGlyphs(ctx, out1, g1)
	if err != nil {
		t.Fatalf("idempotent call: %v", err)
	}
	if changed3 {
		t.Error("second pass on already-fixed program reported changed=true")
	}
	if !bytes.Equal(out3, out1) {
		t.Error("second pass altered bytes")
	}
}

func TestAddEmptyCIDGlyphs_RejectsInvalidAndUnsupported(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("name-keyed CFF", func(t *testing.T) {
		t.Parallel()
		named := fontbuild.CFF{FontName: "TestSerif", Glyphs: subsetGlyphs()}.Build()
		if _, _, err := AddEmptyCIDGlyphs(ctx, named, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, ErrUnsupported) {
			t.Errorf("err = %v, want ErrUnsupported", err)
		}
	})

	t.Run("multi-font FontSet", func(t *testing.T) {
		t.Parallel()
		header := []byte{1, 0, 4, 4}
		names := writeIndex([][]byte{[]byte("FontA"), []byte("FontB")})
		tops := writeIndex([][]byte{{12, 30}, {12, 30}})
		multiFont := slices.Concat(header, names, tops)
		if _, _, err := AddEmptyCIDGlyphs(ctx, multiFont, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, ErrUnsupported) {
			t.Errorf("multi-font err = %v, want ErrUnsupported", err)
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{})
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, _, err := AddEmptyCIDGlyphs(cctx, src, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	})

	t.Run("truncated and non-v1.0 headers", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{})
		if _, _, err := AddEmptyCIDGlyphs(ctx, src[:len(src)/2], []EmptyCIDGlyph{{CID: 1}}); err == nil {
			t.Error("truncated CFF succeeded, want error")
		}
		if _, _, err := AddEmptyCIDGlyphs(ctx, []byte{2, 0, 5, 0, 0}, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, ErrInvalidCFF) {
			t.Errorf("CFF2 err = %v, want ErrInvalidCFF", err)
		}
		minorOne := bytes.Clone(src)
		minorOne[1] = 1
		if _, _, err := AddEmptyCIDGlyphs(ctx, minorOne, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, ErrInvalidCFF) {
			t.Errorf("CFF 1.1 err = %v, want ErrInvalidCFF", err)
		}
	})

	t.Run("Card16 glyph limit exceeded", func(t *testing.T) {
		t.Parallel()
		// 1 existing glyph (.notdef) + 65535 new glyphs = 65536 > MaxUint16 (65535).
		src := buildTestCIDCFF(testCIDCFFOpts{})
		all := make([]EmptyCIDGlyph, math.MaxUint16)
		for i := range all {
			all[i] = EmptyCIDGlyph{CID: uint16(i + 1)} //nolint:gosec // G115: i+1 is in [1, 65535].
		}
		if _, _, err := AddEmptyCIDGlyphs(ctx, src, all); !errors.Is(err, ErrUnsupported) {
			t.Errorf("overflow err = %v, want ErrUnsupported", err)
		}
	})

	t.Run("ROS not first in Top DICT", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{rosNotFirst: true})
		if _, _, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, ErrInvalidCFF) {
			t.Errorf("err = %v, want ErrInvalidCFF", err)
		}
	})

	t.Run("FDArray exceeds 256 Font DICTs", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{fdCount: maxCIDFontDicts + 1, sharedPrivate: true})
		if _, _, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, ErrInvalidCFF) {
			t.Errorf("err = %v, want ErrInvalidCFF", err)
		}
	})

	t.Run("truncated and malformed charsets", func(t *testing.T) {
		t.Parallel()
		truncAtEOF := buildTruncatedCharsetCIDCFF()
		if _, _, err := AddEmptyCIDGlyphs(ctx, truncAtEOF, []EmptyCIDGlyph{{CID: 10}}); !errors.Is(err, ErrTruncated) {
			t.Errorf("truncated charset err = %v, want ErrTruncated", err)
		}
		rangeOverGlyphs := buildTestCIDCFF(testCIDCFFOpts{
			charStrings: [][]byte{{csEndchar}, {csEndchar}},
			rawCharset:  []byte{1, 0, 10, 5}, // 6 glyphs in range > 1 non-notdef glyph
		})
		if _, _, err := AddEmptyCIDGlyphs(ctx, rangeOverGlyphs, []EmptyCIDGlyph{{CID: 100}}); !errors.Is(err, ErrInvalidCFF) {
			t.Errorf("range overflow glyphs err = %v, want ErrInvalidCFF", err)
		}
		rangeOverCard16 := buildTestCIDCFF(testCIDCFFOpts{
			charStrings: [][]byte{{csEndchar}, {csEndchar}, {csEndchar}},
			rawCharset:  []byte{1, 0xFF, 0xFF, 1}, // 65535 + 1 > MaxUint16
		})
		if _, _, err := AddEmptyCIDGlyphs(ctx, rangeOverCard16, []EmptyCIDGlyph{{CID: 100}}); !errors.Is(err, ErrInvalidCFF) {
			t.Errorf("range overflow Card16 err = %v, want ErrInvalidCFF", err)
		}
		surplusCS := make([][]byte, len(expertSubsetCharsetSIDs)+2)
		for i := range surplusCS {
			surplusCS[i] = []byte{csEndchar}
		}
		predefinedOver := buildTestCIDCFF(testCIDCFFOpts{
			charStrings:       surplusCS,
			predefinedCharset: 2,
		})
		if _, _, err := AddEmptyCIDGlyphs(ctx, predefinedOver, []EmptyCIDGlyph{{CID: 999}}); !errors.Is(err, ErrInvalidCFF) {
			t.Errorf("predefined charset overflow err = %v, want ErrInvalidCFF", err)
		}
		zeroCID := buildTestCIDCFF(testCIDCFFOpts{cids: []uint16{0}})
		if _, _, err := AddEmptyCIDGlyphs(ctx, zeroCID, []EmptyCIDGlyph{{CID: 5}}); !errors.Is(err, ErrInvalidCFF) {
			t.Errorf("non-zero GID mapped to CID 0 err = %v, want ErrInvalidCFF", err)
		}
	})

	t.Run("malformed FDSelect", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			fdSelect []byte
		}{
			{"format 0 out-of-range FD", []byte{0, 1}},
			{"format 3 zero ranges", []byte{3, 0, 0, 0, 1}},
			{"format 3 first not zero", []byte{3, 0, 1, 0, 1, 0, 0, 1}},
			{"format 3 wrong sentinel", []byte{3, 0, 1, 0, 0, 0, 0, 2}},
			{"format 3 out-of-range FD", []byte{3, 0, 1, 0, 0, 5, 0, 1}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				src := buildTestCIDCFF(testCIDCFFOpts{fdSelect: tc.fdSelect})
				if _, _, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, ErrInvalidCFF) {
					t.Errorf("err = %v, want ErrInvalidCFF", err)
				}
			})
		}
	})
}

func TestAddEmptyCIDGlyphs_RealFixture(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	src, err := os.ReadFile(filepath.Join("testdata", "cid_fdarray_matrix.cff"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	origCIDs, err := ValidCIDs(src)
	if err != nil {
		t.Fatalf("ValidCIDs(src): %v", err)
	}
	origWidths, err := CIDWidths(ctx, src)
	if err != nil {
		t.Fatalf("CIDWidths(src): %v", err)
	}

	// Pick two CIDs definitely absent from the fixture.
	add := []EmptyCIDGlyph{
		{CID: 60000, Width: ptrFloat(500)},
		{CID: 60001, Width: ptrFloat(750)},
	}
	out, changed, err := AddEmptyCIDGlyphs(ctx, src, add)
	if err != nil || !changed {
		t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
	}

	newCIDs, err := ValidCIDs(out)
	if err != nil {
		t.Fatalf("ValidCIDs(out): %v", err)
	}
	for cid := range origCIDs {
		if !newCIDs[cid] {
			t.Errorf("original CID %d lost", cid)
		}
	}
	if !newCIDs[60000] || !newCIDs[60001] {
		t.Errorf("added CIDs missing from ValidCIDs")
	}

	newWidths, err := CIDWidths(ctx, out)
	if err != nil {
		t.Fatalf("CIDWidths(out): %v", err)
	}
	for cid, want := range origWidths {
		if got := newWidths[cid]; got != want {
			t.Errorf("original CID %d width = %v, want %v", cid, got, want)
		}
	}
	if newWidths[60000] != 500 || newWidths[60001] != 750 {
		t.Errorf("added widths = (%v, %v), want (500, 750)", newWidths[60000], newWidths[60001])
	}

	if _, err := ParseFont(out); err != nil {
		t.Fatalf("ParseFont(out): %v", err)
	}
	if _, again, err := AddEmptyCIDGlyphs(ctx, out, add); err != nil || again {
		t.Errorf("idempotent re-run: changed=%v err=%v", again, err)
	}
}

// buildTruncatedCharsetCIDCFF builds a CID-keyed CFF whose custom charset sits
// at the very end of the file and is truncated before covering all 3 glyphs.
func buildTruncatedCharsetCIDCFF() []byte {
	header := []byte{1, 0, 4, 4}
	nameIndex := writeIndex([][]byte{[]byte("TruncCharset")})
	stringIndex := writeIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIndex := writeIndex(nil)
	charStringsIndex := writeIndex([][]byte{{csEndchar}, {csEndchar}, {csEndchar}})
	fdSelect := []byte{0, 0, 0, 0}
	fdArray := writeIndex([][]byte{slices.Concat(fiveByteInt(0), fiveByteInt(0), []byte{opPrivate})})
	truncCharset := []byte{0, 0, 5} // format 0 with 1 entry instead of 2

	buildTop := func(charsetOff, fdSelectOff, csOff, fdArrayOff int) []byte {
		return slices.Concat(
			fiveByteInt(391), fiveByteInt(392), fiveByteInt(0), []byte{12, 30},
			fiveByteInt(charsetOff), []byte{opCharset},
			fiveByteInt(fdSelectOff), dictEntry{op: opFDSelect}.opBytes(),
			fiveByteInt(csOff), []byte{opCharStrings},
			fiveByteInt(fdArrayOff), dictEntry{op: opFDArray}.opBytes(),
		)
	}
	topLen := len(writeIndex([][]byte{buildTop(0, 0, 0, 0)}))
	at := len(header) + len(nameIndex) + topLen + len(stringIndex) + len(gsubrIndex)
	fdSelectOff := at
	at += len(fdSelect)
	csOff := at
	at += len(charStringsIndex)
	fdArrayOff := at
	at += len(fdArray)
	charsetOff := at

	topIndex := writeIndex([][]byte{buildTop(charsetOff, fdSelectOff, csOff, fdArrayOff)})
	return slices.Concat(header, nameIndex, topIndex, stringIndex, gsubrIndex, fdSelect, charStringsIndex, fdArray, truncCharset)
}

func TestAddEmptyCIDGlyphs_SharedPrivateDeduplicationAndEmptyPrivate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 256 Font DICTs all referencing one shared Private DICT with defaultWidthX=500.
	src := buildTestCIDCFF(testCIDCFFOpts{
		fdCount:          maxCIDFontDicts,
		sharedPrivate:    true,
		fd0DefaultWidthX: ptrFloat(500),
	})
	out, changed, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: 42, Width: ptrFloat(600)}})
	if err != nil || !changed {
		t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
	}
	parsed, err := readInPlaceSource(ctx, out, ErrUnsupported)
	if err != nil {
		t.Fatalf("readInPlaceSource: %v", err)
	}
	if len(parsed.cidPrivates) != 1 {
		t.Errorf("deduplicated Private blocks = %d, want 1", len(parsed.cidPrivates))
	}

	// Empty CID Private DICT without Subrs emits (0, 0) instead of pointing at EOF.
	emptySrc := buildTestCIDCFF(testCIDCFFOpts{})
	emptyOut, changed, err := AddEmptyCIDGlyphs(ctx, emptySrc, []EmptyCIDGlyph{{CID: 7}})
	if err != nil || !changed {
		t.Fatalf("AddEmptyCIDGlyphs empty private: changed=%v err=%v", changed, err)
	}
	parsedEmpty, err := readInPlaceSource(ctx, emptyOut, ErrUnsupported)
	if err != nil {
		t.Fatalf("readInPlaceSource(emptyOut): %v", err)
	}
	for _, e := range parsedEmpty.fds[0].entries {
		if e.op == opPrivate {
			if len(e.values) != 2 || e.values[0] != 0 || e.values[1] != 0 {
				t.Errorf("empty CID Private operands = %v, want [0 0]", e.values)
			}
		}
	}
}

func TestAddEmptyCIDGlyphs_MaxCID65535(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	src := buildTestCIDCFF(testCIDCFFOpts{cidCount: ptrInt(1)})
	out, changed, err := AddEmptyCIDGlyphs(ctx, src, []EmptyCIDGlyph{{CID: math.MaxUint16, Width: ptrFloat(500)}})
	if err != nil || !changed {
		t.Fatalf("AddEmptyCIDGlyphs: changed=%v err=%v", changed, err)
	}
	cidCount, present := readTestCIDCount(t, out)
	if !present || cidCount != math.MaxUint16+1 {
		t.Errorf("CIDCount = (%d, %v), want (%d, true)", cidCount, present, math.MaxUint16+1)
	}
	valid, err := ValidCIDs(out)
	if err != nil || !valid[math.MaxUint16] {
		t.Fatalf("ValidCIDs: valid[65535]=%v err=%v", valid[math.MaxUint16], err)
	}
	if _, err := ParseFont(out); err != nil {
		t.Fatalf("ParseFont(out): %v", err)
	}
}

func TestFD0UnitsPerEm(t *testing.T) {
	t.Parallel()

	// Real 0.0005 = .0005 EOF -> 0xA0 0x00 0x5F
	// Real 0.001  = .001  EOF -> 0xA0 0x01 0xFF
	// Real 0.5    = .5    EOF -> 0xA5 0xFF
	// Real 1e-9   = 1E-9  EOF -> 0x1C 0x9F
	matIdentity := []byte{
		140, 139, 139, 140, 139, 139, 12, 7, // [1 0 0 1 0 0] FontMatrix
	}
	mat0005 := []byte{
		30, 0xA0, 0x00, 0x5F,
		139, 139,
		30, 0xA0, 0x00, 0x5F,
		139, 139,
		12, 7,
	}
	mat001 := []byte{
		30, 0xA0, 0x01, 0xFF,
		139, 139,
		30, 0xA0, 0x01, 0xFF,
		139, 139,
		12, 7,
	}
	matHalf := []byte{
		30, 0xA5, 0xFF,
		139, 139,
		30, 0xA5, 0xFF,
		139, 139,
		12, 7,
	}
	matTiny := []byte{
		30, 0x1C, 0x9F,
		139, 139,
		30, 0x1C, 0x9F,
		139, 139,
		12, 7,
	}
	matZero := []byte{
		139, 139, 139, 139, 139, 139, 12, 7, // [0 0 0 0 0 0] singular FontMatrix
	}

	t.Run("default 1000 UPM", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{})
		if got, ok := FD0UnitsPerEm(src); !ok || got != 1000 {
			t.Errorf("FD0UnitsPerEm(default) = (%d, %v), want (1000, true)", got, ok)
		}
	})

	t.Run("Top-only FontMatrix", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{topFontMatrix: mat0005})
		if got, ok := FD0UnitsPerEm(src); !ok || got != 2000 {
			t.Errorf("FD0UnitsPerEm(top-only) = (%d, %v), want (2000, true)", got, ok)
		}
	})

	t.Run("FD0-only FontMatrix", func(t *testing.T) {
		t.Parallel()
		src := buildTestCIDCFF(testCIDCFFOpts{fd0FontMatrix: mat0005})
		if got, ok := FD0UnitsPerEm(src); !ok || got != 2000 {
			t.Errorf("FD0UnitsPerEm(fd0-only) = (%d, %v), want (2000, true)", got, ok)
		}
		if got := ReadUnitsPerEm(src); got != 2000 {
			t.Errorf("ReadUnitsPerEm(fd0-only) = %d, want 2000", got)
		}
	})

	t.Run("composed Top and FD0 FontMatrix", func(t *testing.T) {
		t.Parallel()
		topIdentFD2000 := buildTestCIDCFF(testCIDCFFOpts{
			topFontMatrix: matIdentity,
			fd0FontMatrix: mat0005,
		})
		if got, ok := FD0UnitsPerEm(topIdentFD2000); !ok || got != 2000 {
			t.Errorf("FD0UnitsPerEm(Top identity * FD 0.0005) = (%d, %v), want (2000, true)", got, ok)
		}
		top001FDHalf := buildTestCIDCFF(testCIDCFFOpts{
			topFontMatrix: mat001,
			fd0FontMatrix: matHalf,
		})
		if got, ok := FD0UnitsPerEm(top001FDHalf); !ok || got != 2000 {
			t.Errorf("FD0UnitsPerEm(Top 0.001 * FD 0.5) = (%d, %v), want (2000, true)", got, ok)
		}
	})

	t.Run("rejects non-CID, non-CFF, CFF 1.1, singular, and overflow", func(t *testing.T) {
		t.Parallel()
		named := fontbuild.CFF{FontName: "TestSerif", Glyphs: subsetGlyphs()}.Build()
		if got, ok := FD0UnitsPerEm(named); ok || got != 0 {
			t.Errorf("FD0UnitsPerEm(name-keyed) = (%d, %v), want (0, false)", got, ok)
		}
		if got, ok := FD0UnitsPerEm([]byte("not-a-cff")); ok || got != 0 {
			t.Errorf("FD0UnitsPerEm(non-CFF) = (%d, %v), want (0, false)", got, ok)
		}
		minorOne := bytes.Clone(buildTestCIDCFF(testCIDCFFOpts{}))
		minorOne[1] = 1
		if got, ok := FD0UnitsPerEm(minorOne); ok || got != 0 {
			t.Errorf("FD0UnitsPerEm(CFF 1.1) = (%d, %v), want (0, false)", got, ok)
		}
		singular := buildTestCIDCFF(testCIDCFFOpts{fd0FontMatrix: matZero})
		if got, ok := FD0UnitsPerEm(singular); ok || got != 0 {
			t.Errorf("FD0UnitsPerEm(singular) = (%d, %v), want (0, false)", got, ok)
		}
		overflow := buildTestCIDCFF(testCIDCFFOpts{topFontMatrix: matTiny})
		if got, ok := FD0UnitsPerEm(overflow); ok || got != 0 {
			t.Errorf("FD0UnitsPerEm(overflow) = (%d, %v), want (0, false)", got, ok)
		}
	})
}

// buildSharedLocalSubrsCIDCFF builds a CID-keyed CFF with fdCount distinct
// Private DICTs (at distinct offsets) all pointing opSubrs to one shared Local
// Subrs INDEX containing a single subroutine of subrSize bytes.
func buildSharedLocalSubrsCIDCFF(fdCount, subrSize int) []byte {
	header := []byte{1, 0, 4, 4}
	nameIndex := writeIndex([][]byte{[]byte("SharedSubrs")})
	stringIndex := writeIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIndex := writeIndex(nil)
	charStringsIndex := writeIndex([][]byte{{csEndchar}})
	charset := []byte{0}
	fdSelect := []byte{0, 0}
	sharedSubrs := writeIndex([][]byte{bytes.Repeat([]byte{csReturn}, subrSize)})

	const privSize = 6 // 5-byte Subrs offset + 1-byte opSubrs
	buildFDArray := func(privStart int) []byte {
		dicts := make([][]byte, fdCount)
		for i := range fdCount {
			privOff := privStart + i*privSize
			dicts[i] = slices.Concat(fiveByteInt(privSize), fiveByteInt(privOff), []byte{opPrivate})
		}
		return writeIndex(dicts)
	}
	buildTop := func(charsetOff, fdSelectOff, csOff, fdArrayOff int) []byte {
		return slices.Concat(
			fiveByteInt(391), fiveByteInt(392), fiveByteInt(0), []byte{12, 30},
			fiveByteInt(charsetOff), []byte{opCharset},
			fiveByteInt(fdSelectOff), dictEntry{op: opFDSelect}.opBytes(),
			fiveByteInt(csOff), []byte{opCharStrings},
			fiveByteInt(fdArrayOff), dictEntry{op: opFDArray}.opBytes(),
		)
	}

	topLen := len(writeIndex([][]byte{buildTop(0, 0, 0, 0)}))
	at := len(header) + len(nameIndex) + topLen + len(stringIndex) + len(gsubrIndex)
	charsetOff := at
	at += len(charset)
	fdSelectOff := at
	at += len(fdSelect)
	csOff := at
	at += len(charStringsIndex)
	fdArrayOff := at
	at += len(buildFDArray(0))
	privStart := at
	subrsOff := privStart + fdCount*privSize

	privBlock := make([]byte, 0, fdCount*privSize)
	for i := range fdCount {
		relOff := subrsOff - (privStart + i*privSize)
		privBlock = append(privBlock, fiveByteInt(relOff)...)
		privBlock = append(privBlock, opSubrs)
	}

	return slices.Concat(
		header, nameIndex,
		writeIndex([][]byte{buildTop(charsetOff, fdSelectOff, csOff, fdArrayOff)}),
		stringIndex, gsubrIndex, charset, fdSelect, charStringsIndex,
		buildFDArray(privStart), privBlock, sharedSubrs,
	)
}

func TestAddEmptyCIDGlyphs_SharedLocalSubrsAmplificationCap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 256 distinct Private DICTs pointing into one 5 KiB Local Subrs INDEX
	// yields ~1.28 MiB cumulative span (> 1 MiB floor and > 2*len(data)) and
	// must be rejected before reassembly.
	bomb := buildSharedLocalSubrsCIDCFF(maxCIDFontDicts, 5000)
	if _, _, err := AddEmptyCIDGlyphs(ctx, bomb, []EmptyCIDGlyph{{CID: 1}}); !errors.Is(err, ErrInvalidCFF) {
		t.Errorf("AddEmptyCIDGlyphs(bomb) err = %v, want ErrInvalidCFF", err)
	}
	if _, err := SubsetInPlace(ctx, bomb, nil); !errors.Is(err, ErrInvalidCFF) {
		t.Errorf("SubsetInPlace(bomb) err = %v, want ErrInvalidCFF", err)
	}

	// Non-amplifying sharing (2 distinct Private DICTs pointing to the same
	// 5 KiB Local Subrs INDEX) stays well within the cap and succeeds.
	benign := buildSharedLocalSubrsCIDCFF(2, 5000)
	out, changed, err := AddEmptyCIDGlyphs(ctx, benign, []EmptyCIDGlyph{{CID: 42}})
	if err != nil || !changed {
		t.Fatalf("AddEmptyCIDGlyphs(benign): changed=%v err=%v", changed, err)
	}
	valid, err := ValidCIDs(out)
	if err != nil || !valid[42] {
		t.Errorf("ValidCIDs[42] = %v (err=%v), want true", valid[42], err)
	}
}
