package formcalc

import (
	"context"
	"errors"
	"testing"
	"time"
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
	}, honestScripts...)
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, script string) {
		const budget = 20 * time.Millisecond
		in := New(time.Now().Add(budget), func(name string) string { return testFields[name] })
		start := time.Now()
		err := in.SetEvent()
		if err == nil {
			err = in.Run(context.Background(), script)
		}
		if err == nil {
			_, err = in.EventValue(context.Background())
		}
		if d := time.Since(start); d > budget+500*time.Millisecond {
			t.Errorf("returned %v after its start, %v past its deadline", d, d-budget)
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
