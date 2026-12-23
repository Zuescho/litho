package text

import (
	"testing"
	"unsafe"
)

// layoutStateClass is the size class of the Go allocator a [layoutState]
// stays within, in bytes: the next class is 1152.
const layoutStateClass = 1024

// TestLayoutState_FitsItsSizeClass locks the state of one layout call
// within [layoutStateClass] bytes. The allocator rounds an object up to a
// size class: a state of 1025 bytes takes 1152, an eighth more for every
// call, which on a sheet of a million cells is a million states.
func TestLayoutState_FitsItsSizeClass(t *testing.T) {
	t.Parallel()
	if size := unsafe.Sizeof(layoutState{}); size > layoutStateClass {
		t.Errorf("layoutState is %d bytes, past its size class of %d: move a field out or shrink one", size, layoutStateClass)
	}
}

// TestNewLayoutState_ResolvesARunOffTheHeap locks that resolving the
// styles of a call allocates the state and its tables and nothing for
// each run: a call of two runs of one style allocates no more than a call
// of one. A cell of a sheet is a call of one run, a million of them for a
// large sheet.
func TestNewLayoutState_ResolvesARunOffTheHeap(t *testing.T) {
	f := newTestFonts(t, sansFamily()...)
	runs := []Run{{Text: "12345", Style: style()}}
	one := func() {
		st, err := newLayoutState(f, runs, nil)
		if err != nil {
			t.Fatal(err)
		}
		st.release()
	}
	one()
	two := func() {
		st, err := newLayoutState(f, []Run{runs[0], runs[0]}, nil)
		if err != nil {
			t.Fatal(err)
		}
		st.release()
	}
	two()
	if a1, a2 := testing.AllocsPerRun(50, one), testing.AllocsPerRun(50, two); a2 > a1 {
		t.Errorf("two runs take %.0f allocations, one run %.0f: want none for a run", a2, a1)
	}
}
