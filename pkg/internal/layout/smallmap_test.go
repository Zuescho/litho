package layout

import (
	"math/rand/v2"
	"testing"
)

// TestSmallMap_AgreesWithAMap locks that a smallMap answers as a Go map
// through sets, overwrites, deletions and removals, before and after it
// moves its entries into a map, and that it holds its first entries
// without one.
func TestSmallMap_AgreesWithAMap(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for round := range 200 {
		var s smallMap[int, int]
		ref := map[int]int{}
		keys := 2 + round%12
		for op := range 64 {
			k := rng.IntN(keys)
			switch rng.IntN(5) {
			case 0, 1:
				s.set(k, op)
				ref[k] = op
			case 2:
				s.del(k)
				delete(ref, k)
			case 3:
				odd := func(x int) bool { return x%2 == 1 }
				s.remove(odd)
				for x := range ref {
					if odd(x) {
						delete(ref, x)
					}
				}
			case 4:
			}
			for x := range keys {
				got, ok := s.get(x)
				want, wok := ref[x]
				if ok != wok || got != want {
					t.Fatalf("round %d op %d: get(%d) = %d, %v, want %d, %v", round, op, x, got, ok, want, wok)
				}
			}
		}
	}
	var s smallMap[int, int]
	for k := range smallMapInline {
		s.set(k, k)
	}
	if s.m != nil {
		t.Errorf("a map made for %d entries, want the slice to hold them", smallMapInline)
	}
	s.set(smallMapInline, 0)
	if s.m == nil || len(s.m) != smallMapInline+1 {
		t.Errorf("past %d entries the map holds %d, want all %d", smallMapInline, len(s.m), smallMapInline+1)
	}
}
