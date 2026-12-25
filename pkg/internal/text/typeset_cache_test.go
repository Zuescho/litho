package text

import (
	"bytes"
	"runtime"
	"sync"
	"testing"
)

// TestFace_TypesetEvictsPastTheByteCap locks the bound of the cached
// programs: past it the least recently used one leaves and the one just read
// stays. A program that left stays the one its holders share, is freed once
// they let it go, and is read again, equal to the first.
func TestFace_TypesetEvictsPastTheByteCap(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, sansFamily()...)
	f.maxLoadedBytes = 1
	bold := style()
	bold.Weight = 700
	regular, heavy := f.Match(style()), f.Match(bold)
	first, err := regular.Typeset(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := regular.Typeset(t.Context()); again != first { // the first call succeeded on the same file
		t.Error("a cached program is read again")
	}
	if _, err := heavy.Typeset(t.Context()); err != nil {
		t.Fatal(err)
	}
	if evicted, kept := !cachedImage(t, regular), cachedImage(t, heavy); !evicted || !kept {
		t.Errorf("evicted %v, kept %v: want the older program out and the newer in", evicted, kept)
	}
	f.mu.Lock()
	held := f.loadedBytes
	f.mu.Unlock()
	if held != heavy.group.size {
		t.Errorf("cache holds %d bytes, want the last program's %d", held, heavy.group.size)
	}
	if again, _ := regular.Typeset(t.Context()); again != first { // the first call succeeded on the same file
		t.Error("a program a document holds is read again after it left the cache")
	}
	key, program := first.Key, bytes.Clone(first.Program)
	first = nil
	for range 100 {
		if runtime.GC(); regular.group.live.Value() == nil {
			break
		}
	}
	if regular.group.live.Value() != nil {
		t.Fatal("a program nothing holds stays in memory")
	}
	back, err := regular.Typeset(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if back.Key != key || !bytes.Equal(back.Program, program) {
		t.Error("a program read again differs")
	}
}

// cachedImage reports whether the index caches the image of fc.
func cachedImage(t *testing.T, fc *Face) bool {
	t.Helper()
	img := fc.group.live.Value()
	return img != nil && img.cached.Load()
}

// TestFace_TypesetConcurrent typesets and lays out with the faces of one
// index from many goroutines, under a cap that evicts on every call, so
// the race detector sees the cache and the shaping kits shared.
func TestFace_TypesetConcurrent(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, sansFamily()...)
	f.maxLoadedBytes = 1
	f.maxLoaded = 1
	bold, italic := style(), style()
	bold.Weight = 700
	italic.Italic = true
	styles := []Style{style(), bold, italic}
	want := make([][]Line, len(styles))
	for i, s := range styles {
		want[i], _ = layout(t, f, "AB BA", s, 100, Collapse)
	}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := range 8 {
		wg.Go(func() {
			for i := range 30 {
				k := (g + i) % len(styles)
				fc := f.Match(styles[k])
				cf, err := fc.Typeset(t.Context())
				if err != nil || cf.Key != fc.Key() {
					errs <- "typeset " + fc.Key()
				}
				lines, _, err := f.Layout(t.Context(), []Run{{Text: "AB BA", Style: styles[k]}}, 100, Options{})
				if err != nil || len(lines) != 1 || lines[0].Width != want[k][0].Width || lineText(lines[0]) != lineText(want[k][0]) {
					errs <- "layout " + fc.Key()
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// faceCharge returns what a conversion that draws with fc, alone in its
// file, is charged for it.
func faceCharge(fc *Face) int64 { return fc.group.size + fc.parsedCost }

// TestFonts_TrimKeepsWhatIsUsed pins that a trim drops the least recently
// used of what the cache alone keeps, down to the room given, and leaves
// alone what a conversion holds: dropping it frees nothing.
func TestFonts_TrimKeepsWhatIsUsed(t *testing.T) {
	t.Parallel()
	f := newTestFonts(t, sansFamily()...)
	bold, italic := style(), style()
	bold.Weight, italic.Italic = 700, true
	faces := []*Face{f.Match(style()), f.Match(bold), f.Match(italic)}
	var used *fontImage
	for i, fc := range faces {
		if _, err := fc.Typeset(t.Context()); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			used = fc.group.live.Value()
		}
	}
	isUsed := func(key any) bool { return key == any(used) }
	room := faces[2].group.size
	if left := f.Trim(room, isUsed); left != room {
		t.Errorf("the cache keeps %d bytes in %d", left, room)
	}
	for i, want := range []bool{true, false, true} {
		if got := cachedImage(t, faces[i]); got != want {
			t.Errorf("face %d cached: %t, want %t", i, got, want)
		}
	}
	if left := f.Trim(0, isUsed); left != 0 || !cachedImage(t, faces[0]) || cachedImage(t, faces[2]) {
		t.Errorf("the cache keeps %d bytes in none", left)
	}
}
