package formcalc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestScriptErrorSaysWhat pins the text of the error of a script that fails:
// what it threw, the function it called that is not one, and the name it
// asked getField for that the form does not hold.
func TestScriptErrorSaysWhat(t *testing.T) {
	t.Parallel()

	cases := map[string]struct{ src, want string }{
		"a text":            {`throw "no total";`, "script threw no total"},
		"a number":          {`throw 42;`, "script threw 42"},
		"an error":          {`throw new RangeError("too big");`, "script threw RangeError: too big"},
		"an error unnamed":  {`throw {message: "plain"};`, "script threw plain"},
		"another value":     {`throw true;`, "script threw a value"},
		"a method":          {`this.resetForm();`, "script threw TypeError: resetForm is not a function"},
		"a function":        {`var f = 1; f();`, "script threw TypeError: f is not a function"},
		"a computed method": {`this["calculate" + "Now"]();`, "script threw TypeError: calculateNow is not a function"},
		"an expression":     {`(1)();`, "script threw TypeError: not a function"},
		"a missing field":   {`event.value = getField("nope").value;`, `script threw TypeError: Cannot read property "value" of null; the form holds no field "nope"`},
		"the first missing": {`getField("one"); getField("two"); throw "x";`, `script threw x; the form holds no field "one"`},
		"a sum of no field": {`AFSimple_Calculate("SUM", ["a", "nope"]);`, `script threw TypeError: AFSimple_Calculate: no field "nope"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			in := New(time.Now().Add(time.Second), NewForm([]string{"a"}, map[string]string{"a": "1"}))
			if err := in.SetEvent(); err != nil {
				t.Fatal(err)
			}
			err := in.Run(context.Background(), tc.src)
			var se *ScriptError
			if !errors.As(err, &se) {
				t.Fatalf("Run: %v, want a script error", err)
			}
			if got := err.Error(); got != tc.want {
				t.Errorf("error = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestScriptErrorNamesNoFieldAScriptFound pins that a missing field a script
// asked for and handled is not named by the error of a later script.
func TestScriptErrorNamesNoFieldAScriptFound(t *testing.T) {
	t.Parallel()

	in := New(time.Now().Add(time.Second), NewForm([]string{"a"}, map[string]string{"a": "1"}))
	if err := in.Run(context.Background(), `var f = getField("nope"); if (f == null) { f = getField("a"); }`); err != nil {
		t.Fatalf("Run: %v", err)
	}
	err := in.Run(context.Background(), `throw "later";`)
	if err == nil || err.Error() != "script threw later" {
		t.Errorf("error = %v, want %q", err, "script threw later")
	}
}

// TestScriptErrorIsCut pins that the error of a script quotes what it threw
// cut to warn.MaxShown bytes, on a character boundary, however long the
// text, and without converting a thrown object the way the script would.
func TestScriptErrorIsCut(t *testing.T) {
	t.Parallel()

	for name, src := range map[string]string{
		"a long text":       `throw "é".repeat(100000);`,
		"a long message":    `throw new Error("x".repeat(100000));`,
		"a long name":       `throw {name: "n".repeat(100000), message: "m".repeat(100000)};`,
		"a long field name": `getField("f".repeat(100000)).value;`,
		"a long method":     `this["m".repeat(100000)]();`,
		"a converting text": `throw {toString: function () { while (true) {} }};`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			in := New(time.Now().Add(time.Second), nil)
			err := in.Run(context.Background(), src)
			if err == nil {
				t.Fatal("Run: no error")
			}
			msg := err.Error()
			if len(msg) > 2*256+64 {
				t.Errorf("error of %d bytes, past two quoted texts of 256", len(msg))
			}
			if !strings.HasPrefix(msg, "script threw ") {
				t.Errorf("error = %q, want a script error", msg)
			}
			if strings.ContainsRune(msg, '�') {
				t.Errorf("error %q cut a character", msg)
			}
		})
	}
}
