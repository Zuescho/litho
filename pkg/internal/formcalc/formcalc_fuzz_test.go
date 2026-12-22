package formcalc

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// FuzzRun runs arbitrary script text as a calculation and checks the bounds
// the interpreter promises: it returns soon after its deadline, its charge
// never passes MaxMemory, and it fails with an error rather than a panic.
func FuzzRun(f *testing.F) {
	seeds := append([]string{
		`event.value = /^(?=a)(a+)+$/.test("a".repeat(40) + "!");`,
		`var a = []; for (var i = 0; i < 400000; i++) { a = [a]; } event.value = a.join();`,
		`var keep = []; for (var i = 0; i < 1000; i++) { keep.push("ab".repeat(1 << 26) + i); } event.value = keep.length;`,
		`AFSimple_Calculate("SUM", new Array ("N.REM1", "N.REM2"));`,
		`event.value = AFMakeNumber(getField("T.TOTREM").value) - AFMa`,
		`AFSimple_Calculate("SUM", ["row"]);`,
		`AFSimple_Calculate("AVG", "row.a, row.b,a,comma");`,
		`AFSimple_Calculate("PRD", "row,".repeat(100000) + "row");`,
		`var a = []; for (var i = 0; i < 1000000; i++) { a.push("row"); } AFSimple_Calculate("MAX", a);`,
		`while (true) { AFSimple_Calculate("MIN", ["row", "a"]); }`,
		`getField("row.a").value = getField("row").getArray().length; event.target.value = AFMakeNumber(getField("row.a").value);`,
		`event.value = AFSimple("SUM", AFMakeNumber("1,5"), AFMakeArrayFromList("a, b").length);`,
	}, honestScripts...)
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, script string) {
		const budget = MaxSteps / 50
		values := maps.Clone(testFields)
		values["row.a"], values["row.b"], values["row.sub.c"] = "1", "2,5", "x"
		in := New(budget, NewForm(nil, values))
		start := time.Now()
		err := in.SetEvent()
		if err == nil {
			err = in.SetEventTarget("row.a")
		}
		if err == nil {
			err = in.Run(context.Background(), script)
		}
		if err == nil {
			_, err = in.EventValue(context.Background())
		}
		if d := time.Since(start); d > testlimit.Duration(time.Second) {
			t.Errorf("returned %v after its start, for a budget of %d steps", d, budget)
		}
		if in.Spent() > MaxMemory {
			t.Errorf("charged %d, past %d", in.Spent(), MaxMemory)
		}
		var thrown *ScriptError
		if err != nil && !errors.Is(err, ErrBudget) && !errors.Is(err, ErrUnsupported) && !errors.As(err, &thrown) {
			t.Errorf("error %v is neither a script error nor a stop", err)
		}
	})
}
