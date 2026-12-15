package document

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/xref"
)

// TestOrderedByNumber pins that the placement of a dense index gives the
// ascending order, every entry kept with its own object and only the ones
// keep accepts, and that a sparse or negative index is left to the sort.
func TestOrderedByNumber(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		nums   []int
		placed bool
	}{
		{name: "empty", placed: false},
		{name: "one", nums: []int{3}, placed: true},
		{name: "dense", nums: []int{5, 0, 3, 1, 4, 2, 9, 8, 6, 7}, placed: true},
		{name: "gaps", nums: []int{12, 1, 30, 4, 7, 22, 3, 18}, placed: true},
		{name: "sparse", nums: []int{1 << 30, 3, 1 << 20, 0}},
		{name: "negative", nums: []int{4, -2, 9, 0, 1}},
		{name: "shuffled with gaps", nums: shuffledNumbers(100_000), placed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := make(map[int]xref.XRefEntry)
			for _, n := range tc.nums {
				m[n] = xref.XRefEntry{Offset: int64(1000 + n)}
			}
			// An entry keep refuses, numbered far past the others, is left out
			// and does not spread the index.
			m[len(tc.nums)/2+1_000_000_000] = xref.XRefEntry{Free: true}
			keep := func(_ int, e xref.XRefEntry) bool { return !e.Free }
			got, placed := orderedByNumber(m, keep, func(n int, e xref.XRefEntry) numberedXRefEntry {
				return numberedXRefEntry{objNum: n, entry: e}
			})
			if placed != tc.placed {
				t.Fatalf("placed = %v, want %v", placed, tc.placed)
			}
			if !placed {
				if got != nil {
					t.Fatalf("got %d entries when not placed, want none", len(got))
				}
				return
			}
			want := slices.Sorted(slices.Values(tc.nums))
			if len(got) != len(want) {
				t.Fatalf("got %d entries, want %d", len(got), len(want))
			}
			for i, e := range got {
				if e.objNum != want[i] || e.entry.Offset != int64(1000+e.objNum) {
					t.Fatalf("entry %d = object %d at %d, want object %d at %d", i, e.objNum, e.entry.Offset, want[i], 1000+want[i])
				}
			}
		})
	}
}

// shuffledNumbers returns n distinct numbers below 3n, about one in three
// numbers left out, in an order fixed by a seed.
func shuffledNumbers(n int) []int {
	r := rand.New(rand.NewPCG(1, 2))
	nums := r.Perm(3 * n)[:n]
	return nums
}

// TestDeclaredObjectStarts_InOffsetOrder pins that the starts come out in
// ascending offset order, the object number breaking ties, whether the
// numbers are placed first or, too sparse for that, left in the map's order.
func TestDeclaredObjectStarts_InOffsetOrder(t *testing.T) {
	t.Parallel()
	for _, sparse := range []bool{false, true} {
		entries := make(map[int]xref.XRefEntry)
		for i, n := range shuffledNumbers(50_000) {
			// Offsets mostly follow the numbers, some run backwards, some
			// repeat.
			entries[n] = xref.XRefEntry{Type: xref.XRefTypeNormal, Offset: int64(10*n - 7*(i%3))}
		}
		if sparse {
			entries[1<<29] = xref.XRefEntry{Type: xref.XRefTypeNormal, Offset: 5}
		}
		got := declaredObjectStarts(entries)
		if len(got) != len(entries) {
			t.Fatalf("sparse %v: got %d starts, want %d", sparse, len(got), len(entries))
		}
		if !slices.IsSortedFunc(got, func(a, b objectStart) int {
			if a.offset != b.offset {
				return int(a.offset - b.offset)
			}
			return a.num - b.num
		}) {
			t.Fatalf("sparse %v: the starts are not in offset order", sparse)
		}
	}
}
