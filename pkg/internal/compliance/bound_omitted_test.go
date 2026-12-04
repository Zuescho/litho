package compliance

import (
	"fmt"
	"log/slog"
	"testing"
)

// TestBoundViolations_SaysHowManyItOmits checks that the last listed
// violation of a rule cut at the cap states how many more the run found,
// the ones a sink dropped included, and that a rule listed whole states
// none.
func TestBoundViolations_SaysHowManyItOmits(t *testing.T) {
	t.Parallel()

	cut := Rule{Specification: "ISO_14289_1", Clause: "7.4.2", TestNumber: 1}
	whole := Rule{Specification: "ISO_14289_1", Clause: "7.1", TestNumber: 3}
	var violations []Violation
	for i := range 250 {
		violations = append(violations, Violation{Rule: cut, Context: fmt.Sprintf("heading %d", i)})
		if i < 3 {
			violations = append(violations, Violation{Rule: whole, Context: fmt.Sprintf("page %d", i)})
		}
	}
	tally := &runTally{dropped: map[Rule]int{cut: 40}}

	kept, found := boundViolations(violations, tally, nil, slog.New(slog.DiscardHandler))

	if found[cut] != 290 || found[whole] != 3 {
		t.Fatalf("found %d and %d, want 290 and 3", found[cut], found[whole])
	}
	counts := map[Rule]int{}
	lastOf := map[Rule]int{}
	for i, v := range kept {
		counts[v.Rule] += 1 + v.Omitted
		if v.Omitted != 0 {
			lastOf[v.Rule] = i
		}
		if v.Rule == whole && v.Omitted != 0 {
			t.Errorf("a rule listed whole omits %d", v.Omitted)
		}
	}
	if counts[cut] != 290 || counts[whole] != 3 {
		t.Errorf("1 plus Omitted sums to %d and %d, want 290 and 3", counts[cut], counts[whole])
	}
	for i := lastOf[cut] + 1; i < len(kept); i++ {
		if kept[i].Rule == cut {
			t.Errorf("violation %d of the cut rule follows the one that states the omission", i)
		}
	}
	if got := kept[lastOf[cut]].Structured().Omitted; got != 290-maxRuleInstances {
		t.Errorf("the public violation omits %d, want %d", got, 290-maxRuleInstances)
	}
}
