package cff

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// FuzzAddEmptyCIDGlyphs feeds arbitrary bytes and CIDs to [AddEmptyCIDGlyphs],
// which rewrites a CID-keyed CFF font program supplied by an untrusted PDF.
// The contract is crash-freedom, valid output whenever a rewrite succeeds,
// byte determinism, and idempotency on a second pass.
func FuzzAddEmptyCIDGlyphs(f *testing.F) {
	stub := buildTestCIDCFF(testCIDCFFOpts{cidCount: ptrInt(1)})
	f.Add(stub, uint16(65), uint16(9633), float64(500))

	multi := buildTestCIDCFF(testCIDCFFOpts{
		cids:     []uint16{1, 2},
		fdCount:  2,
		fdSelect: []byte{3, 0, 2, 0, 0, 0, 0, 2, 1, 0, 3},
	})
	f.Add(multi, uint16(10), uint16(20), float64(1000))

	omitted := buildTestCIDCFF(testCIDCFFOpts{omitCharset: true})
	f.Add(omitted, uint16(8720), uint16(1), float64(0))

	named := fontbuild.CFF{FontName: "TestSerif", Glyphs: subsetGlyphs()}.Build()
	f.Add(named, uint16(1), uint16(2), float64(500))
	f.Add(stub[:len(stub)/2], uint16(1), uint16(2), float64(500))
	f.Add([]byte{}, uint16(1), uint16(0), float64(0))

	real, err := os.ReadFile(filepath.Join("testdata", "cid_fdarray_matrix.cff"))
	if err != nil {
		f.Fatalf("reading the seed fixture: %v", err)
	}
	f.Add(real, uint16(50000), uint16(60000), float64(600))

	f.Fuzz(func(t *testing.T, data []byte, cidA, cidB uint16, w float64) {
		if len(data) > 1<<20 {
			return
		}
		ctx := context.Background()
		glyphs := []EmptyCIDGlyph{
			{CID: cidA, Width: &w},
			{CID: cidB, Width: nil},
		}
		origCIDs, _ := ValidCIDs(data)
		origWidths, origWErr := CIDWidths(ctx, data)

		out, changed, err := AddEmptyCIDGlyphs(ctx, data, glyphs)
		if err != nil || !changed {
			return
		}

		gotCIDs, err := ValidCIDs(out)
		if err != nil {
			t.Fatalf("ValidCIDs(out): %v", err)
		}
		for cid := range origCIDs {
			if !gotCIDs[cid] {
				t.Errorf("original CID %d lost after rewrite", cid)
			}
		}
		for _, cid := range []uint16{cidA, cidB} {
			if cid != 0 && !gotCIDs[cid] {
				t.Errorf("added CID %d missing from ValidCIDs(out)", cid)
			}
		}

		gotWidths, err := CIDWidths(ctx, out)
		if err != nil {
			t.Fatalf("CIDWidths(out): %v", err)
		}
		if origWErr == nil {
			for cid, want := range origWidths {
				if got := gotWidths[cid]; math.Abs(got-want) > 1e-3 {
					t.Errorf("original CID %d width = %v, want %v", cid, got, want)
				}
			}
		}

		parsedOut, err := readInPlaceSource(ctx, out, ErrUnsupported)
		if err != nil {
			t.Fatalf("readInPlaceSource(out): %v", err)
		}
		maxCID := 0
		for _, cid := range parsedOut.charset {
			if cid > maxCID {
				maxCID = cid
			}
		}
		cidCount := defaultCIDCount
		for _, e := range parsedOut.top {
			if e.op == opCIDCount {
				cidCount = e.intOperand()
			}
		}
		if cidCount <= maxCID {
			t.Errorf("CIDCount %d <= maxCID %d", cidCount, maxCID)
		}

		defaultW, nominalW := fd0Widths(parsedOut.fds[0].private.entries)
		if !math.IsNaN(defaultW) && !math.IsInf(defaultW, 0) && !math.IsNaN(nominalW) && !math.IsInf(nominalW, 0) {
			checkAddedWidth := func(cid uint16, req *float64) {
				want := defaultW
				if req != nil && !math.IsNaN(*req) && !math.IsInf(*req, 0) && math.Abs(*req-defaultW) > 1e-9 {
					delta := *req - nominalW
					if !math.IsNaN(delta) && !math.IsInf(delta, 0) {
						scaled := math.Round(delta * fixed1616Scale)
						if scaled >= math.MinInt32 && scaled <= math.MaxInt32 {
							want = nominalW + scaled/fixed1616Scale
						}
					}
				}
				if want < 0 {
					want = 0
				}
				if got := gotWidths[cid]; math.Abs(got-want) > 1e-3 {
					t.Errorf("added CID %d width = %v, want %v", cid, got, want)
				}
			}
			if cidA != 0 && !origCIDs[cidA] {
				checkAddedWidth(cidA, &w)
			}
			if cidB != 0 && cidB != cidA && !origCIDs[cidB] {
				checkAddedWidth(cidB, nil)
			}
		}

		if _, err := ParseFont(out); err != nil {
			t.Errorf("ParseFont(out): %v", err)
		}

		again, changed2, err := AddEmptyCIDGlyphs(ctx, out, glyphs)
		if err != nil || changed2 || !bytes.Equal(again, out) {
			t.Errorf("second pass not idempotent: changed=%v err=%v", changed2, err)
		}

		repeat, changed3, err := AddEmptyCIDGlyphs(ctx, data, glyphs)
		if err != nil || !changed3 || !bytes.Equal(repeat, out) {
			t.Errorf("repeat call not deterministic: changed=%v err=%v", changed3, err)
		}
	})
}
