package pdf

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/models"
)

// pooledSources returns documents that hold a few MiB each at most and draw with
// shared fonts, by name, as the conversions that read them.
func pooledSources(dir, heavy string) map[string]func(wrap func(*strings.Reader) io.Reader) *Conversion {
	para := strings.Repeat("Some words of a paragraph that fills a line and then another. ", 6)
	html := heavy + strings.Repeat("<h2>Part</h2><p>"+para+"</p><table><tr><td>one</td><td>two</td></tr></table>", 20)
	csv := strings.Repeat("one,two,three,four\n", 300)
	md := strings.Repeat("# Part\n\n"+para+"\n\n- one\n- two\n\n", 20)
	return map[string]func(wrap func(*strings.Reader) io.Reader) *Conversion{
		"html": func(wrap func(*strings.Reader) io.Reader) *Conversion {
			return FromHTML(wrap(strings.NewReader(html)), WithConvertFontDirs(dir))
		},
		"markdown": func(wrap func(*strings.Reader) io.Reader) *Conversion {
			return FromMarkdown(wrap(strings.NewReader(md)), WithConvertFontDirs(dir))
		},
		"csv": func(wrap func(*strings.Reader) io.Reader) *Conversion {
			return FromCSV(wrap(strings.NewReader(csv)), WithConvertFontDirs(dir))
		},
		"text": func(wrap func(*strings.Reader) io.Reader) *Conversion {
			return FromText(wrap(strings.NewReader(strings.Repeat(para+"\n", 60))), WithConvertFontDirs(dir))
		},
	}
}

// TestMemoryPool_SameBytes pins that a conversion writes the same bytes
// alone and beside others under a pool too small for them, which stops some
// and starts them again.
func TestMemoryPool_SameBytes(t *testing.T) {
	t.Parallel()
	dir, heavy := heavyFonts(t, 4, 1, 40, 1<<20)
	sources := pooledSources(dir, heavy)
	alone := make(map[string][]byte, len(sources))
	seeks := func(r *strings.Reader) io.Reader { return r }
	for name, from := range sources {
		var out bytes.Buffer
		if _, err := from(seeks).WriteTo(t.Context(), &out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		alone[name] = out.Bytes()
	}

	pool := NewMemoryPool(10<<20, WithMaxConversions(8))
	ctx := ContextWithMemoryPool(t.Context(), pool)
	var wg sync.WaitGroup
	for round := range 3 {
		for name, from := range sources {
			wg.Go(func() {
				wrap := seeks
				if round == 2 {
					wrap = func(r *strings.Reader) io.Reader { return io.MultiReader(r) } // does not seek
				}
				var out bytes.Buffer
				if _, err := from(wrap).WriteTo(ctx, &out); err != nil {
					t.Errorf("%s: %v", name, err)
				} else if !bytes.Equal(out.Bytes(), alone[name]) {
					t.Errorf("%s: other bytes under pressure", name)
				}
			})
		}
	}
	wg.Wait()
	s := pool.Stats() // how many started again depends on the machine
	t.Logf("%+v", s)
	if s.Waits == 0 || s.Refusals != 0 || s.Held != 0 {
		t.Errorf("%+v, want conversions that waited, none refused and nothing held", s)
	}
}

// TestMemoryPool_RefusesWhatItCannotHoldAlone pins the one refusal of a
// pool.
func TestMemoryPool_RefusesWhatItCannotHoldAlone(t *testing.T) {
	t.Parallel()
	dir, heavy := heavyFonts(t, 8, 1, 4, 1<<20)
	pool := NewMemoryPool(6 << 20)
	ctx := ContextWithMemoryPool(t.Context(), pool)
	var out bytes.Buffer
	_, err := FromHTML(strings.NewReader(heavy), WithConvertFontDirs(dir)).WriteTo(ctx, &out)
	if !errors.Is(err, ErrConvertMemoryBudget) || out.Len() != 0 {
		t.Errorf("%v and %d bytes, want ErrConvertMemoryBudget and none", err, out.Len())
	}
	if s := pool.Stats(); s.Refusals == 0 || s.Held != 0 {
		t.Errorf("%+v, want the refusal counted and nothing held", s)
	}
}

// stoppedOnce is a resource tree whose first read has another conversion ask
// its pool for memory, so that the one that reads is stopped.
type stoppedOnce struct {
	once sync.Once
	ask  func()
}

func (s *stoppedOnce) Open(name string) (fs.File, error) {
	s.once.Do(s.ask)
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// TestMemoryPool_StartsAgain pins that a conversion stopped for an older one
// reads its source again from where it stood, and ends with the caller's
// error when the caller gives up meanwhile.
func TestMemoryPool_StartsAgain(t *testing.T) {
	t.Parallel()
	const body = `<link rel=stylesheet href=a.css><p>Some text</p>`
	fonts := WithConvertFontDirs(convertFontDir(t))
	var alone bytes.Buffer
	if _, err := FromHTML(strings.NewReader(body), fonts, WithResources(&stoppedOnce{ask: func() {}})).WriteTo(t.Context(), &alone); err != nil {
		t.Fatal(err)
	}
	for _, giveUp := range []bool{false, true} {
		pool := NewMemoryPool(64 << 20)
		ctx, cancel := context.WithCancel(ContextWithMemoryPool(t.Context(), pool))
		older := pool.pool.Conversion(ctx)
		_, mem, end := limits.WithBudget(ctx, models.Limits{})
		if _, err := mem.Lease(ctx, older, false); err != nil {
			t.Fatal(err)
		}
		asked := make(chan error, 1)
		res := &stoppedOnce{ask: func() {
			go func() {
				asked <- mem.Charge(64<<20, "test")
				if giveUp {
					cancel()
				}
				older.End()
			}()
			for pool.Stats().Restarts == 0 {
				time.Sleep(time.Millisecond)
			}
		}}
		src := strings.NewReader("skipped" + body)
		if _, err := src.Seek(7, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		_, err := FromHTML(src, fonts, WithResources(res)).WriteTo(ctx, &out)
		if err := <-asked; err != nil {
			t.Error(err)
		}
		switch {
		case giveUp && !errors.Is(err, context.Canceled):
			t.Errorf("given up: %v", err)
		case !giveUp && (err != nil || !bytes.Equal(out.Bytes(), alone.Bytes())):
			t.Errorf("started again: %v, %d bytes, want the %d of the conversion alone", err, out.Len(), alone.Len())
		}
		if n := pool.Stats().Restarts; n != 1 {
			t.Errorf("stopped %d times", n)
		}
		end()
		cancel()
	}
}

// TestMemoryPool_FontCacheGivesWay pins that the fonts kept between
// conversions leave as other work needs the pool. It does not run beside the
// other tests, whose pools have the same indexes give way.
func TestMemoryPool_FontCacheGivesWay(t *testing.T) { //nolint:paralleltest // see above
	dir, heavy := heavyFonts(t, 8, 1, 4, 1<<20)
	pool := NewMemoryPool(32 << 20)
	ctx := ContextWithMemoryPool(t.Context(), pool)
	if _, err := FromHTML(strings.NewReader(heavy), WithConvertFontDirs(dir)).WriteTo(ctx, io.Discard); err != nil {
		t.Fatal(err)
	}
	fonts, err := convertFonts(ctx, slog.New(slog.DiscardHandler), []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	unused := func(any) bool { return false }
	kept := func(f *text.Fonts) int64 { return f.Trim(1<<40, unused) }
	if n := kept(fonts); n < 8<<20 {
		t.Fatalf("the index keeps %d bytes of eight fonts of 1 MiB", n)
	}
	_, release, err := limits.HoldImage(ctx, 1, 28<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if n := kept(fonts); n > 4<<20 {
		t.Errorf("the index keeps %d bytes in the 4 MiB left", n)
	}
}

// TestRenderPage_HoldsThePage pins that a page is drawn once the pool has
// room for it, holds it until its use returns, and gives it back whatever
// the use returns.
func TestRenderPage_HoldsThePage(t *testing.T) {
	t.Parallel()
	r := openRecompressSource(t, oneImagePDF(30, 20, "", make([]byte, 30*20*3)))
	pool := NewMemoryPool(256 << 20)
	ctx := ContextWithMemoryPool(t.Context(), pool)
	failed := errors.New("no room on the disk")
	var held int64
	err := r.RenderPage(ctx, 1, func(image.Image) error {
		held = pool.Stats().Held
		return failed
	}, WithRenderDPI(72))
	if !errors.Is(err, failed) || held == 0 {
		t.Errorf("%v with %d bytes held, want the error of the use and the page held", err, held)
	}
	if n := pool.Stats().Held; n != 0 {
		t.Errorf("%d bytes held after the page", n)
	}
	if err := r.RenderPage(ctx, 1, nil); !errors.Is(err, ErrInvalidRenderOptions) {
		t.Errorf("a nil use: %v", err)
	}
	if _, err := drawPage(ctx, r, 9); !errors.Is(err, ErrInvalidPageNumber) {
		t.Errorf("a page past the last: %v", err)
	}
	if ContextWithMemoryPool(ctx, nil) != ctx {
		t.Error("a nil pool changes the context")
	}
}
