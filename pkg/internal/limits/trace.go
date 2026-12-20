package limits

import (
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// Trace follows a [Budget]'s account by what it holds, to say where a
// conversion's peak goes: each charge by the name it gives its memory, each
// release by the line of code that gives it back, since a release names
// nothing. It keeps the account as it stood at its peak. Tracing is a
// measurement aid, off in every conversion: a Budget without a Trace pays
// one nil check a charge.
//
// A Trace is safe for the goroutines of the conversion it follows.
type Trace struct {
	mu     sync.Mutex
	held   map[string]int64
	peak   int64
	atPeak map[string]int64
}

// Trace turns tracing on for b and returns the Trace, before the
// conversion charges anything. It returns nil for a nil b.
func (b *Budget) Trace() *Trace {
	if b == nil {
		return nil
	}
	b.trace = &Trace{held: map[string]int64{}}
	return b.trace
}

// add accounts n bytes charged for what, the account then holding held.
func (t *Trace) add(what string, n, held int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.held[what] += n
	if held > t.peak {
		t.peak = held
		t.atPeak = maps.Clone(t.held)
	}
}

// release accounts n bytes given back by the caller of [Budget.Release]:
// a release never raises the peak.
func (t *Trace) release(n int64) {
	site := "release"
	// 0 is this function, 1 Budget.Release, 2 the code that releases.
	if _, file, line, ok := runtime.Caller(2); ok {
		site = fmt.Sprintf("release %s/%s:%d", filepath.Base(filepath.Dir(file)), filepath.Base(file), line)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.held[site] -= n
}

// TraceEntry is what one name of the account held at the peak: a charge's
// name, or "release" and the line of code that gave the bytes back,
// negative.
type TraceEntry struct {
	What  string
	Bytes int64
}

// Peak returns the account's peak and what each name held then, the
// largest first, names that held nothing left out.
func (t *Trace) Peak() (int64, []TraceEntry) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []TraceEntry
	for what, n := range t.atPeak {
		if n != 0 {
			out = append(out, TraceEntry{What: what, Bytes: n})
		}
	}
	slices.SortFunc(out, func(a, b TraceEntry) int {
		if a.Bytes != b.Bytes {
			if a.Bytes > b.Bytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.What, b.What)
	})
	return t.peak, out
}
