package layout

import "testing"

// TestRuleSet_TieGoesToTheLastRecorded pins two column sets recorded over the
// same flow extent: the one recorded last, the latest layout, takes the rule
// on every call, where map order picked either.
func TestRuleSet_TieGoesToTheLastRecorded(t *testing.T) {
	e := &engine{pageH: 100, foot: &footState{}}
	first, last := &box{}, &box{}
	e.noteSpan(&colSet{}, first, 0, 50)
	for range 8 {
		e.noteSpan(&colSet{}, &box{}, 0, 50)
	}
	e.noteSpan(&colSet{}, last, 0, 50)
	for range 50 {
		if got := e.ruleSet(0); got != last {
			t.Fatalf("ruleSet(0) = %p, want the last recorded %p", got, last)
		}
	}
}
