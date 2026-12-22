package formcalc

import (
	"context"
	"errors"
	"maps"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// runOnForm runs script as the calculation of the field target of form and
// returns String(event.value).
func runOnForm(t *testing.T, form *Form, target, script string) (string, error) {
	t.Helper()
	in := New(MaxSteps, form)
	if err := in.SetEvent(); err != nil {
		t.Fatal(err)
	}
	if err := in.SetEventTarget(target); err != nil {
		t.Fatal(err)
	}
	if err := in.Run(context.Background(), script); err != nil {
		return "", err
	}
	return in.EventValue(context.Background())
}

// hierarchyForm is a form with a parent "row" of two terminal fields and of
// a parent "row.sub" of one, beside a field whose name extends "row" with
// another character than a period.
func hierarchyForm() *Form {
	return NewForm(
		[]string{"row.a", "row.b", "row.sub.c", "row b", "rowx", "total"},
		map[string]string{"row.a": "1", "row.b": "2,5", "row.sub.c": "4", "row b": "100", "rowx": "1000", "total": "0", "row": "ignored"},
	)
}

// TestFieldNamesResolveAsAcrobatResolvesThem pins how getField and
// AFSimple_Calculate resolve a fully qualified name: a terminal field stands
// for itself, a non-terminal one for its terminal descendants at any depth,
// and a name of no field is null in getField and throws in
// AFSimple_Calculate.
func TestFieldNamesResolveAsAcrobatResolvesThem(t *testing.T) {
	t.Parallel()
	tests := []struct {
		script, want string
	}{
		{`AFSimple_Calculate("SUM", ["row"]);`, "7.5"},
		{`AFSimple_Calculate("SUM", "row.sub, row b");`, "104"},
		{`AFSimple_Calculate("AVG", ["row"]);`, "2.5"},
		{`AFSimple_Calculate("MAX", ["row", "rowx"]);`, "1000"},
		{`event.value = getField("row").getArray().length + ":" + getField("row.sub").getArray()[0].name;`, "3:row.sub.c"},
		{`event.value = getField("row").value;`, "ignored"},
		{`event.value = getField("ro") === null && getField("row.") === null && getField("") === null;`, "true"},
		{`event.value = event.target.name + event.target.value;`, "total0"},
	}
	for _, tc := range tests {
		got, err := runOnForm(t, hierarchyForm(), "total", tc.script)
		if err != nil {
			t.Errorf("%s: %v", tc.script, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s = %q, want %q", tc.script, got, tc.want)
		}
	}

	var thrown *ScriptError
	if _, err := runOnForm(t, hierarchyForm(), "total", `AFSimple_Calculate("SUM", ["row", "ro"]);`); !errors.As(err, &thrown) {
		t.Errorf("a name of no field: error %v, want a script error", err)
	}
}

// TestScriptsAssignFieldValues pins that a script assigning the value of a
// field it holds sets the field, as text, for the scripts after it and in the
// form the caller reads back.
func TestScriptsAssignFieldValues(t *testing.T) {
	t.Parallel()
	values := map[string]string{"a": "1", "b": "2"}
	form := NewForm([]string{"a", "b"}, values)
	if _, err := runOnForm(t, form, "b", `getField("a").value = 0.1 + 0.2; event.target.value = [1, 2];`); err != nil {
		t.Fatal(err)
	}
	got, err := runOnForm(t, form, "a", `event.value = typeof getField("a").value + getField("b").valueAsString;`)
	if err != nil {
		t.Fatal(err)
	}
	if values["a"] != "0.30000000000000004" || values["b"] != "1,2" || got != "number1,2" {
		t.Errorf("a, b, read back = %q, %q, %q", values["a"], values["b"], got)
	}
}

// TestSimpleCalculateRoundsToSixDecimals pins that AFSimple_Calculate sums
// exactly and rounds its result to six decimals, so binary fractions leave no
// noise in a total.
func TestSimpleCalculateRoundsToSixDecimals(t *testing.T) {
	t.Parallel()
	form := NewForm(nil, map[string]string{"x": "0.1", "y": "0.2", "z": "1e16", "w": "-1e16", "tiny": "0.0000004", "t": ""})
	tests := []struct {
		script, want string
	}{
		{`AFSimple_Calculate("SUM", "x, y");`, "0.3"},
		{`AFSimple_Calculate("SUM", "z, x, w");`, "0.1"},
		{`AFSimple_Calculate("SUM", "tiny");`, "0"},
		{`AFSimple_Calculate("PRD", "x, y");`, "0.02"},
		{`AFSimple_Calculate("AVG", "x, y, x");`, "0.133333"},
	}
	for _, tc := range tests {
		got, err := runOnForm(t, form, "t", tc.script)
		if err != nil || got != tc.want {
			t.Errorf("%s = %q, %v, want %q", tc.script, got, err, tc.want)
		}
	}
}

// TestPreciseSumIsExact pins the exact summation Math.sumPrecise asks for:
// one rounding of the true sum, whatever the order of the terms.
func TestPreciseSumIsExact(t *testing.T) {
	t.Parallel()
	sum := func(xs ...float64) float64 {
		var s preciseSum
		for _, x := range xs {
			s.add(x)
		}
		return s.result()
	}
	tests := []struct {
		name string
		xs   []float64
		want float64
	}{
		{"none", nil, 0},
		{"cancelling", []float64{1e16, 1, -1e16}, 1},
		{"tenths", []float64{0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1}, 1},
		{"half even", []float64{1, 1e-16, 1e-16}, 1.0000000000000002},
		{"infinity", []float64{1, math.Inf(1)}, math.Inf(1)},
		{"overflow", []float64{math.MaxFloat64, math.MaxFloat64}, math.Inf(1)},
	}
	for _, tc := range tests {
		if got := sum(tc.xs...); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := sum(math.Inf(1), math.Inf(-1)); !math.IsNaN(got) {
		t.Errorf("+Inf + -Inf = %v, want NaN", got)
	}
}

// TestFormFunctionsStayInTheirBudget pins that AFSimple_Calculate over many
// names, or over a parent of many fields, counts each as a step and each
// value read as memory: a list past the budget stops the run with ErrBudget,
// and a call within it finishes.
func TestFormFunctionsStayInTheirBudget(t *testing.T) {
	t.Parallel()
	const kids = 50000
	terminals := make([]string, 0, kids)
	values := make(map[string]string, kids)
	for i := range kids {
		n := "p." + strings.Repeat("k", i%7) + string(rune('a'+i%26)) + "." + itoa(i)
		terminals = append(terminals, n)
		values[n] = "1"
	}
	values["big"] = strings.Repeat("7", 1<<20)
	terminals = append(terminals, "big", "t")

	tests := []struct {
		script string
		within bool
		want   string
	}{
		{`AFSimple_Calculate("SUM", ["p"]);`, true, "50000"},
		{`AFSimple_Calculate("SUM", "p,".repeat(3) + "p");`, true, "200000"},
		{`AFSimple_Calculate("SUM", "big,".repeat(40) + "big");`, false, ""},
		{`var a = []; for (var i = 0; i < 1000000; i++) { a.push("t"); } AFSimple_Calculate("SUM", a);`, false, ""},
		{`AFSimple_Calculate("SUM", "t,".repeat(2000000));`, false, ""},
		{`while (true) { AFSimple_Calculate("SUM", ["p"]); }`, false, ""},
		{`while (true) { getField("p").getArray(); }`, false, ""},
	}
	for _, tc := range tests {
		in := New(MaxSteps, NewForm(terminals, maps.Clone(values)))
		if err := in.SetEvent(); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		err := in.Run(context.Background(), tc.script)
		elapsed := time.Since(start)
		t.Logf("%.50s: %v, %d bytes charged, %v", tc.script, elapsed, in.Spent(), err)
		if elapsed > testlimit.Duration(1500*time.Millisecond) {
			t.Errorf("%.50s: ran %v", tc.script, elapsed)
		}
		if in.Spent() > MaxMemory {
			t.Errorf("%.50s: charged %d, past %d", tc.script, in.Spent(), MaxMemory)
		}
		if !tc.within {
			if !errors.Is(err, ErrBudget) {
				t.Errorf("%.50s: error %v, want ErrBudget", tc.script, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%.50s: %v", tc.script, err)
			continue
		}
		if got, err := in.EventValue(context.Background()); err != nil || got != tc.want {
			t.Errorf("%.50s = %q, %v, want %q", tc.script, got, err, tc.want)
		}
	}
}

// itoa formats a non-negative int.
func itoa(n int) string {
	return numberToString(float64(n))
}
