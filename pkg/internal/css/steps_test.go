package css

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestCompute_RulesPassedOverSpendSteps spends a step for every
// passedOverPerStep rules the ancestor filter passes over: rules keyed on
// one tag, each asking for an ancestor class no element has, against many
// elements of that tag cost rules times elements however cheap each
// rejection, and the step budget bounds them.
func TestCompute_RulesPassedOverSpendSteps(t *testing.T) {
	const rules, spans = 400, 400
	var css, doc strings.Builder
	for i := range rules {
		fmt.Fprintf(&css, ".c%d span { color: red }\n", i)
	}
	doc.WriteString("<!DOCTYPE html><div>")
	doc.WriteString(strings.Repeat("<span>s</span>", spans))
	doc.WriteString("</div>")
	sheet, err := Parse(context.Background(), []byte(css.String()), ParseOptions{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	r := NewResolver(a4, []Sheet{{Sheet: sheet, Origin: Author}})
	root := parseHTML(t, doc.String())
	const passed = rules * spans / passedOverPerStep
	if _, err := r.Compute(context.Background(), root, ComputeOptions{maxSteps: passed / 2}); !errors.Is(err, ErrTooComplex) {
		t.Errorf("Compute passing over %d rules for each of %d elements under %d steps: %v, want ErrTooComplex", rules, spans, passed/2, err)
	}
	if _, err := r.Compute(context.Background(), root, ComputeOptions{maxSteps: 2 * passed}); err != nil {
		t.Errorf("Compute under %d steps: %v", 2*passed, err)
	}
}
