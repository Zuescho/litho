package text

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// sharedCollection returns a collection of n faces, "Shared 0" on, that
// share their outlines and space words by 500 units and 100 more a face.
func sharedCollection(n int) []byte {
	faces := make([][]byte, n)
	for i := range faces {
		name := fmt.Sprintf("Shared %d", i)
		faces[i] = fontbuild.TrueType{
			PostScriptName: fmt.Sprintf("Shared-%d", i), Family: name, Subfamily: "Regular", NotdefAdvance: 500,
			Glyphs: []fontbuild.Glyph{
				{Name: "space", Unicode: ' ', Advance: uint16(500 + 100*i), Empty: true}, //nolint:gosec // a few faces
				{Name: "A", Unicode: 'A', Advance: 500},
			},
		}.Build()
	}
	return fontbuild.Collection(faces...)
}

// budget returns a context charged to a budget of limit bytes.
func budget(t *testing.T, limit int64) (context.Context, *limits.Budget) {
	t.Helper()
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: limit})
	t.Cleanup(done)
	return ctx, mem
}

// TestFonts_CollectionFacesShareOneImage pins that the faces of a
// collection that share their outlines are read once, together, and
// charged so: the bytes for the first face, its parsed form alone for each
// other, and nothing for a face named by a local() source already drawn.
func TestFonts_CollectionFacesShareOneImage(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, fontFile{name: "shared.ttc", data: sharedCollection(3)})
	ctx, mem := budget(t, 1<<30)
	conv := f.ForConversion()
	want := f.faces[0].group.size
	for i := range 3 {
		s := Style{Families: []string{fmt.Sprintf("Shared %d", i)}, Size: 10}
		fc := f.Match(s)
		if fc.group != f.faces[0].group {
			t.Fatalf("face %d is read apart from the first", i)
		}
		want += fc.parsedCost
		lines, _, err := conv.Layout(limits.WithLayoutRuns(ctx), []Run{{Text: "A A", Style: s}}, 100, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if w := float64(15 + i); !near(lines[0].Width, w) {
			t.Errorf("face %d: width %v, want %v", i, lines[0].Width, w)
		}
		local, err := conv.LocalFace(ctx, fmt.Sprintf("Shared-%d", i), FaceDescriptor{Family: "X"})
		if err != nil {
			t.Fatal(err)
		}
		if tf, err := local.Typeset(ctx); err != nil || tf != lines[0].Runs[0].Face {
			t.Errorf("face %d: local() reads a program of its own (%v)", i, err)
		}
		if mem.Held() != want {
			t.Errorf("face %d: held %d bytes, want %d", i, mem.Held(), want)
		}
	}
}

// TestFonts_RefusalIsNoFaultOfTheFace pins that a face one conversion's
// budget refuses still draws for the next.
func TestFonts_RefusalIsNoFaultOfTheFace(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, sansFamily()...)
	run := []Run{{Text: "AB", Style: style()}}
	charge := faceCharge(f.Match(style()))
	for _, limit := range []int64{f.Match(style()).group.size - 1, charge - 1} {
		ctx, _ := budget(t, limit)
		if _, _, err := f.ForConversion().Layout(ctx, run, 100, Options{}); err == nil {
			t.Errorf("under %d bytes: laid out, want a refusal", limit)
		}
		if err := limits.BudgetFrom(ctx).Err(); !errors.Is(err, limits.ErrMemoryBudget) {
			t.Errorf("under %d bytes: the budget ends with %v", limit, err)
		}
	}
	lines, _ := layout(t, f, "AB", style(), 100, Collapse)
	if lineText(lines[0]) != "AB" || !near(lines[0].Width, 11) {
		t.Errorf("after the refusals: %q, width %v", lineText(lines[0]), lines[0].Width)
	}
}

// TestFonts_KitsLeaveNoUncachedImage pins that the shaping state one
// conversion hands to the next holds no image the cache let go, nor a
// document's own font: the next one would hold it without being charged.
func TestFonts_KitsLeaveNoUncachedImage(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, sansFamily()...)
	f.maxLoaded = 1
	bold := style()
	bold.Weight = 700
	conv := f.ForConversion()
	layout(t, conv, "AB", style(), 100, Collapse)
	layout(t, conv, "AB", bold, 100, Collapse)
	k := f.ForConversion().takeKit()
	if !k.cached() {
		t.Error("another conversion takes a kit that holds an image the cache dropped")
	}
	doc, err := LoadFace(t.Context(), testDigits(), FaceDescriptor{Family: "Doc"})
	if err != nil {
		t.Fatal(err)
	}
	conv = f.WithFaces(NewFaceSet([]*Face{doc}))
	layout(t, conv, "D", Style{Families: []string{"Doc"}, Size: 10}, 100, Collapse)
	if k := f.ForConversion().takeKit(); len(k.faces) > 0 && !k.cached() {
		t.Error("another conversion takes a kit that holds a document's font")
	}
}

// TestFonts_ConversionKeepsNoFontOfAnother pins that a conversion that
// holds a face of a collection does not keep the fonts another conversion
// parsed from it, which it is not charged for, once the cache let them go.
func TestFonts_ConversionKeepsNoFontOfAnother(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "shared.ttc", data: sharedCollection(2)})...)
	f.maxLoaded = 1
	first, second := f.Match(Style{Families: []string{"Shared 0"}}), f.Match(Style{Families: []string{"Shared 1"}})
	ctx, mem := budget(t, 1<<30)
	ft, img, err := f.loadFont(limits.BudgetFrom(ctx), first)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.loadFont(nil, second); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.loadFont(nil, f.Match(style())); err != nil {
		t.Fatal(err)
	}
	live := func(fc *Face) bool {
		img.mu.Lock()
		defer img.mu.Unlock()
		return img.parsed[fc.index].Value() != nil
	}
	for range 100 {
		if runtime.GC(); !live(second) {
			break
		}
	}
	if live(second) {
		t.Error("the font of a face the conversion does not draw with stays")
	}
	if again, _, err := f.loadFont(mem, first); err != nil || again != ft {
		t.Errorf("the font the conversion holds is parsed again (%v)", err)
	}
	runtime.KeepAlive(mem)
}

// TestFonts_ConversionsShareAnImage lays out with the faces of one
// collection in many conversions at once, under a cache that keeps one
// image, so the race detector sees images read, parsed, shared and dropped.
func TestFonts_ConversionsShareAnImage(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, append(sansFamily(), fontFile{name: "shared.ttc", data: sharedCollection(4)})...)
	f.maxLoaded = 1
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 20 {
				k := (g + i) % 4
				ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
				conv := f.ForConversion()
				for _, s := range []Style{{Families: []string{fmt.Sprintf("Shared %d", k)}, Size: 10}, style()} {
					lines, _, err := conv.Layout(limits.WithLayoutRuns(ctx), []Run{{Text: "A A", Style: s}}, 100, Options{})
					if want := 15 + float64(k); err != nil || s.Families[0] != "Test Sans" && !near(lines[0].Width, want) {
						t.Errorf("face %d: %v", k, err)
					}
				}
				shared := f.byFamily[familyKey(fmt.Sprintf("Shared %d", k))][0]
				if got, want := mem.Held(), faceCharge(shared)+faceCharge(f.Match(style())); got != want {
					t.Errorf("held %d bytes, want %d", got, want)
				}
				done()
			}
		})
	}
	wg.Wait()
}
