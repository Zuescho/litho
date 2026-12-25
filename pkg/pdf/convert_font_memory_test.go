package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// heavyFace returns a face of family with glyphs outlined glyphs and an
// SVG table of pad bytes, which the text stack keeps as it is: the shape of
// a pan-CJK face, whose outlines are most of its file.
func heavyFace(family string, glyphs, pad int) []byte {
	set := []fontbuild.Glyph{{Name: "space", Unicode: ' ', Advance: 250, Empty: true}}
	for i := range glyphs {
		set = append(set, fontbuild.Glyph{Name: "g", Unicode: rune(0x4E00 + i), Advance: 600})
	}
	table := make([]byte, pad)
	r := rand.New(rand.NewPCG(uint64(pad), 1))
	for i := 0; i+8 < pad; i += 64 {
		table[i] = byte(r.Uint32())
	}
	return fontbuild.TrueType{
		PostScriptName: strings.ReplaceAll(family, " ", ""), Family: family, Subfamily: "Regular", NotdefAdvance: 500,
		Glyphs: set, Extra: map[string][]byte{"SVG ": table},
	}.Build()
}

// heavyFonts writes a font directory of faces faces, "Heavy 0" on, perFile
// to a file, and returns it with a page of one paragraph a face. The faces
// of a file share their outlines and their SVG table.
func heavyFonts(t *testing.T, faces, perFile, glyphs, pad int) (dir, page string) {
	t.Helper()
	dir = t.TempDir()
	var body strings.Builder
	var file [][]byte
	for i := range faces {
		family := fmt.Sprintf("Heavy %d", i)
		file = append(file, heavyFace(family, glyphs, pad+i/perFile))
		fmt.Fprintf(&body, "<p style=\"font-family:'%s'\">一丁丂七</p>", family)
		if len(file) < perFile && i < faces-1 {
			continue
		}
		name, data := fmt.Sprintf("heavy%02d.ttf", i), file[0]
		if perFile > 1 {
			name, data = fmt.Sprintf("heavy%02d.ttc", i), fontbuild.Collection(file...)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
		file = nil
	}
	return dir, body.String()
}

// convertAccounted converts page with the fonts of dir under limit bytes, 0
// for the default, and returns its file and the peak of its account.
func convertAccounted(dir, page string, limit int64) (string, int64, error) {
	var log, out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	_, err := FromHTML(strings.NewReader(page), WithConvertFontDirs(dir), WithConvertLogger(logger),
		WithConvertLimits(models.Limits{MaxConvertMemoryBytes: limit})).WriteTo(context.Background(), &out)
	var peak int64
	if m := regexp.MustCompile(`convert: memory account" peak=(\d+)`).FindStringSubmatch(log.String()); m != nil {
		peak, _ = strconv.ParseInt(m[1], 10, 64) // digits alone; an account past int64 is no account
	}
	return out.String(), peak, err
}

// TestConvert_InstalledFontsInTheBudget pins that the fonts of the machine
// a page draws with are charged to its budget: a page that names thirty
// heavy faces, a few hundred bytes of HTML, is refused under a budget they
// do not fit, before it holds them, and its account holds them otherwise.
func TestConvert_InstalledFontsInTheBudget(t *testing.T) {
	t.Parallel()
	const faces, pad = 30, 1 << 20
	dir, page := heavyFonts(t, faces, 1, 4, pad)
	out, _, err := convertAccounted(dir, page, 8<<20)
	if !errors.Is(err, ErrConvertMemoryBudget) || !strings.Contains(err.Error(), "installed fonts") || out != "" {
		t.Errorf("under 8 MiB: %v and %d bytes, want ErrConvertMemoryBudget naming the installed fonts", err, len(out))
	}
	_, peak, err := convertAccounted(dir, page, 0)
	if err != nil || peak < faces*pad {
		t.Errorf("under the default budget: an account of %d bytes, %v, want at least the %d of the fonts", peak, err, faces*pad)
	}
	// The faces of a collection share their outlines, held and charged
	// once: thirty of them fit where thirty files do not.
	dir, page = heavyFonts(t, faces, 10, 4, pad)
	if _, peak, err = convertAccounted(dir, page, 8<<20); err != nil || peak < 3*pad {
		t.Errorf("three collections of ten faces under 8 MiB: an account of %d bytes, %v", peak, err)
	}
}

// TestConvert_InstalledFontsHeapFollowsTheAccount holds the live heap of a
// page of thirty heavy faces to the account of its conversion: the account
// says what the conversion keeps, whatever the index caches.
func TestConvert_InstalledFontsHeapFollowsTheAccount(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector holds memory of its own beside the heap")
	}
	// The live heap is measured by collections: they run often enough to
	// see the peak.
	defer debug.SetGCPercent(debug.SetGCPercent(20))
	for name, perFile := range map[string]int{"files": 1, "collections": 10} {
		dir, page := heavyFonts(t, 30, perFile, 2000, 4<<20)
		// The index and the converter's tables are built before the
		// measure.
		if _, _, err := convertAccounted(dir, "<p> </p>", 0); err != nil {
			t.Fatal(err)
		}
		sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
		runtime.GC()
		metrics.Read(sample)
		before := sample[0].Value.Uint64()
		var live atomic.Uint64
		done, sampled := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(sampled)
			s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
			tick := time.NewTicker(time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-done:
					return
				case <-tick.C:
					metrics.Read(s)
					live.Store(max(live.Load(), s[0].Value.Uint64()))
				}
			}
		}()
		_, peak, err := convertAccounted(dir, page, 0)
		close(done)
		<-sampled
		if err != nil {
			t.Fatal(err)
		}
		grown := int64(live.Load()) - int64(before)
		t.Logf("%s: %d MiB of live heap for an account of %d MiB", name, grown>>20, peak>>20)
		// The live heap of a conversion stays within its account and the
		// scratch of the moment; a quarter covers it.
		if bound := peak + peak/4 + 8<<20; grown > bound {
			t.Errorf("%s: the live heap grew %d MiB for an account of %d MiB, past %d MiB", name, grown>>20, peak>>20, bound>>20)
		}
	}
}

// TestConvert_ConversionsShareInstalledFonts converts pages that draw with
// the same faces at the same time: each writes the file it writes alone,
// and is charged and refused as it is alone, with the fonts cached or not.
func TestConvert_ConversionsShareInstalledFonts(t *testing.T) {
	t.Parallel()
	dir, page := heavyFonts(t, 12, 4, 40, 1<<16)
	want, account, err := convertAccounted(dir, page, 0)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if i%4 == 3 {
				if _, _, err := convertAccounted(dir, page, account-1); !errors.Is(err, ErrConvertMemoryBudget) {
					t.Errorf("under a byte less than its account: %v, want ErrConvertMemoryBudget", err)
				}
				return
			}
			got, peak, err := convertAccounted(dir, page, 0)
			if err != nil || got != want || peak != account {
				t.Errorf("beside others: %v, the same file %v, an account of %d bytes, want %d", err, got == want, peak, account)
			}
		})
	}
	wg.Wait()
}
