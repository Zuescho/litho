package formcalc

import (
	"context"
	"errors"
	"maps"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// testFields are the fields the scripts of these tests read.
var testFields = map[string]string{
	"a": "12", "b": "3.5", "name": "Ada", "empty": "", "neg": "-2",
	"comma": "302,80", "spaced": " 7 ", "blank": "  ", "hex": "0x1F", "price": "$5", "with space": "1",
}

// runScript runs script as a calculation and returns String(event.value).
func runScript(ctx context.Context, script string, budget uint64) (string, error) {
	in := New(budget, NewForm(nil, maps.Clone(testFields)))
	if err := in.SetEvent(); err != nil {
		return "", err
	}
	if err := in.Run(ctx, script); err != nil {
		return "", err
	}
	return in.EventValue(ctx)
}

// referenceForms is Acrobat's form host and the AForm.js functions
// calculations call, written in JavaScript after PDF.js
// (src/scripting_api/field.js, aform.js), with the departures formcalc
// documents: text of white space alone stays text, and AFSimple_Calculate
// throws on a name the form does not hold. testFields holds no non-terminal
// field and sums no binary fractions, so a plain sum stands for
// Math.sumPrecise.
const referenceForms = `
function __field(n) {
	var t = __fields[n];
	var s = t.trim().replace(",", ".");
	return {
		name: n,
		value: s !== "" && !isNaN(s) ? parseFloat(s) : t,
		valueAsString: t,
		getArray: function () { return [__field(n)]; }
	};
}
function getField(n) {
	n = String(n);
	return Object.prototype.hasOwnProperty.call(__fields, n) ? __field(n) : null;
}
function AFMakeNumber(s) {
	if (typeof s === "number") return s;
	if (typeof s !== "string") return null;
	var n = parseFloat(s.trim().replace(",", "."));
	return isNaN(n) || !isFinite(n) ? null : n;
}
function AFSimple_Calculate(op, list) {
	var acts = {
		AVG: function (a) { return a.reduce(function (x, y) { return x + y; }, 0) / a.length; },
		SUM: function (a) { return a.reduce(function (x, y) { return x + y; }, 0); },
		PRD: function (a) { return a.reduce(function (x, y) { return x * y; }, 1); },
		MIN: function (a) { return Math.min.apply(null, a); },
		MAX: function (a) { return Math.max.apply(null, a); }
	};
	if (!(op in acts)) throw new TypeError("Invalid function in AFSimple_Calculate");
	if (typeof list === "string") list = list.split(/, ?/);
	if (!Array.isArray(list)) throw new TypeError("cFields is not iterable");
	var vals = [];
	for (var i = 0; i < list.length; i++) {
		var f = getField(list[i]);
		var a = f.getArray();
		for (var j = 0; j < a.length; j++) {
			var x = AFMakeNumber(a[j].value);
			vals.push(x === null ? 0 : x);
		}
	}
	event.value = vals.length === 0 ? 0 : Math.round(1e6 * acts[op](vals)) / 1e6;
}
var event = { value: "" };
`

// runReference runs script in goja, a complete ECMAScript engine, over
// [referenceForms], and returns String(event.value).
func runReference(t *testing.T, script string) (string, error) {
	t.Helper()
	vm := goja.New()
	timer := time.AfterFunc(5*time.Second, func() { vm.Interrupt("timeout") })
	defer timer.Stop()
	if err := vm.Set("__fields", testFields); err != nil {
		t.Fatal(err)
	}
	if _, err := vm.RunString(referenceForms); err != nil {
		t.Fatal(err)
	}
	if _, err := vm.RunString(script); err != nil {
		return "", err
	}
	v, err := vm.RunString(`String(event.value)`)
	if err != nil {
		return "", err
	}
	return v.String(), nil
}

// honestScripts are calculations a form may carry, each answered as a
// complete ECMAScript engine answers it.
var honestScripts = []string{
	`event.value = 6 * 7;`,
	`event.value = this.getField("a").value * this.getField("b").value;`,
	`event.value = getField("a").value + getField("b").value;`,
	`event.value = Number(getField("a").value) + Number(getField("b").value);`,
	`event.value = 0.1 + 0.2;`,
	`event.value = 1 / 3;`,
	`event.value = 1e21;`,
	`event.value = 123456789012345680000;`,
	`event.value = -0;`,
	`event.value = 2 ** 53 + 1;`,
	`event.value = 5e-7;`,
	`event.value = 1 / 0;`,
	`event.value = -1 / 0;`,
	`event.value = 0 / 0;`,
	`event.value = 7 % -3;`,
	`event.value = -7 % 3;`,
	`event.value = (1.005).toFixed(2);`,
	`event.value = (2.5).toFixed(0);`,
	`event.value = (-1.5).toFixed(0);`,
	`event.value = (-0.0001).toFixed(2);`,
	`event.value = (1e21).toFixed(2);`,
	`event.value = (0.33333).toFixed(3);`,
	`event.value = (parseInt(getField("empty").value) * 0.3).toFixed(3);`,
	`event.value = (255).toString(16);`,
	`event.value = parseInt("  42px");`,
	`event.value = parseInt("0x1F");`,
	`event.value = parseInt("-17", 8);`,
	`event.value = parseInt("z", 36);`,
	`event.value = parseInt("");`,
	`event.value = parseFloat("3.14abc");`,
	`event.value = parseFloat(".5e3");`,
	`event.value = parseFloat("-Infinityx");`,
	`event.value = Number("");`,
	`event.value = Number("  12  ");`,
	`event.value = Number("0x1f");`,
	`event.value = Number("1e3");`,
	`event.value = Number("12abc");`,
	`event.value = Number(null) + Number(true);`,
	`event.value = Number(undefined);`,
	`event.value = "10" < "9";`,
	`event.value = 10 < "9";`,
	`event.value = "a" < "B";`,
	`event.value = null == undefined;`,
	`event.value = "1" == 1;`,
	`event.value = 0 == "";`,
	`event.value = "0" == false;`,
	`event.value = null == 0;`,
	`event.value = NaN == NaN;`,
	`event.value = [1] == 1;`,
	`event.value = typeof getField;`,
	`event.value = typeof nothing;`,
	`event.value = typeof null + typeof [] + typeof 1 + typeof "";`,
	`event.value = null;`,
	`event.value = undefined;`,
	`event.value = true && "yes";`,
	`event.value = 0 || "fallback";`,
	`event.value = null ?? "default";`,
	`event.value = ~5 + (5 << 2) + (-16 >> 2) + (-16 >>> 28) + (5 & 3) + (5 | 3) + (5 ^ 3);`,
	`var t = 0; for (var i = 1; i <= 10; i++) { t += i; } event.value = t;`,
	`var t = 0, i = 0; while (true) { if (++i > 5) break; if (i % 2) continue; t += i; } event.value = t;`,
	`var i = 0; do { i++; } while (i < 3); event.value = i;`,
	`function f(n) { return n <= 1 ? 1 : n * f(n - 1); } event.value = f(10);`,
	`function mk() { var c = 0; return function () { return ++c; }; } var g = mk(); g(); event.value = g();`,
	`var sq = (x) => x * x; event.value = sq(9);`,
	`event.value = (function () { return arguments.length; })(1, 2, 3);`,
	`function d(a, b = 5) { return a + b; } event.value = d(1);`,
	`var s = ""; var o = {x: 1, y: 2}; for (var k in o) { s += k + o[k]; } event.value = s;`,
	`var s = ""; for (var k in ["a", "b"]) { s += k; } event.value = s;`,
	`var s = 0; for (var v of [1, 2, 3]) { s += v; } event.value = s;`,
	`switch (getField("name").value) { case "Bob": event.value = 1; break; case "Ada": event.value = 2; default: event.value += "!"; }`,
	`try { nothing(); } catch (e) { event.value = "caught"; }`,
	`try { throw "x"; } catch (e) { event.value = e; } finally { event.value += "f"; }`,
	`try { throw new Error("bad"); } catch (e) { event.value = e.message; }`,
	`event.value = String(new Error("bad"));`,
	`event.value = [1, [2, [3]], null, undefined, "x"].join("-");`,
	`event.value = [1, 2, 3].toString();`,
	`var a = [3, 1]; a.push(4, 5); a.pop(); event.value = a.length + ":" + a.indexOf(1) + ":" + a.slice(1).join() + ":" + a.concat([9], 8);`,
	`var a = []; a[3] = "x"; event.value = a.length + a.join(",");`,
	`var a = [1, 2, 3]; a.length = 1; event.value = a;`,
	`var a = new Array(3); event.value = a.length + "|" + a;`,
	`var a = new Array("N.REM1", "N.REM2"); event.value = a.length;`,
	`var o = new Object(); o.v = 1; event.value = o.v + ("v" in o) + o.hasOwnProperty("w");`,
	`var o = {}; event.value = o;`,
	`event.value = {toString: function () { return "custom"; }};`,
	`event.value = {valueOf: function () { return 42; }} + 1;`,
	`var s = "Hello, World"; event.value = s.substring(7) + s.substr(0, 5) + s.slice(-5, -1) + s.indexOf("o") + s.lastIndexOf("o") + s.charAt(4) + s.charCodeAt(0);`,
	`event.value = "a,b,,c".split(",").length + "|" + "abc".split("") + "|" + "a b".split(" ", 1);`,
	`event.value = "1,234.50".replace(",", "") * 2;`,
	`event.value = "abc".replace("b", "[$&$$]");`,
	`event.value = "abc".replace("b", function (m) { return m.toUpperCase(); });`,
	`event.value = " x ".trim() + "ab".repeat(3) + "5".padStart(3, "0") + "5".padEnd(3, "*");`,
	`event.value = "Straße".toUpperCase() + "ÉCOLE".toLowerCase();`,
	`var s = "a😀bé😀"; event.value = s.substring(1, 3) + s.substring(3, 5) + s.charCodeAt(2) + s.charCodeAt(5) + s.indexOf("é") + s.indexOf("😀", 2) + s.lastIndexOf("😀") + s.slice(-3) + s.split("").length + ("é" < "😀") + ("😀" < "\uffff");`,
	`var t = ""; for (var c of "x😀é") { t += c.length; } event.value = t + "x😀é".split("").join("|");`,
	`event.value = "héllo".length + "héllo".charAt(1) + "😀a".length + "😀a".indexOf("a");`,
	`event.value = "abc".includes("b") + "abc".startsWith("a") + "abc".endsWith("c");`,
	`event.value = Math.round(2.5) + "," + Math.round(-2.5) + "," + Math.round(-0.4) + "," + Math.max() + "," + Math.min(1, "2") + "," + Math.max(1, NaN);`,
	`event.value = Math.floor(-1.5) + Math.ceil(1.2) + Math.abs(-3) + Math.pow(2, 10) + Math.sqrt(16) + Math.trunc(-4.7) + Math.sign(-3);`,
	`event.value = isNaN("abc") + "," + isFinite("12") + "," + isNaN(getField("empty").value);`,
	"event.value = `total: ${getField(\"a\").value * 2}`;",
	`let x = 1; { let x = 2; } event.value = x;`,
	`const c = 5; event.value = c * 2;`,
	`var v = 1; function h() { var v = 2; return v; } event.value = h() + v;`,
	`event.value = hoisted(); function hoisted() { return "up"; }`,
	`var A = this.getField("a"); var B = this.getField("neg"); var K = A.value - B.value; event.value = K == 0 ? "" : K;`,
	`if (this.getField("a").value == 0) event.value = 0; else event.value = this.getField("b").value / this.getField("a").value;`,
	`this.getField('a').value; event.value = (0.33333).toFixed(3);`,
	`event.value = [] + {};`,
	`event.value = [1, 2] + [3];`,
	`event.value = "5" - 2 + "5" * "2" + true;`,
	`var n = 5; n += "1"; n -= 1; n *= 2; event.value = n;`,
	`var o = {a: {b: 2}}; o.a.b++; event.value = o.a.b + o["a"]["b"];`,
	`delete testFields; var o = {k: 1}; delete o.k; event.value = o.k;`,
	`event.value = void 0;`,
	`var a = [1, 2]; a.self = a; event.value = [a, a].join(";");`,
	`AFSimple_Calculate("SUM", new Array ("a", "b"));`,
	`AFSimple_Calculate("AVG", new Array ("a", "b", "neg"));`,
	`AFSimple_Calculate("PRD", ["a", "b", "neg"]);`,
	`AFSimple_Calculate("MIN", "a, b,neg");`,
	`AFSimple_Calculate("MAX", "a,b, neg");`,
	`AFSimple_Calculate("SUM", ["a", "empty", "name", "comma", "spaced", "blank", "hex", "price", "with space"]);`,
	`AFSimple_Calculate("PRD", ["a", "empty"]);`,
	`AFSimple_Calculate("MIN", ["name"]);`,
	`AFSimple_Calculate("SUM", []);`,
	`AFSimple_Calculate("SUM", "");`,
	`AFSimple_Calculate("AVG", ["b", "b", "b"]);`,
	`AFSimple_Calculate("SUM", ["a", "missing"]);`,
	`AFSimple_Calculate("COUNT", ["a"]);`,
	`AFSimple_Calculate("SUM", 12);`,
	`event.value = AFMakeNumber(getField("a").value);`,
	`event.value = AFMakeNumber(getField("comma").value) + AFMakeNumber("1,5") + AFMakeNumber(" 2 ");`,
	`event.value = [AFMakeNumber(""), AFMakeNumber("abc"), AFMakeNumber(null), AFMakeNumber(undefined), AFMakeNumber(true), AFMakeNumber("Infinity"), AFMakeNumber("12px")].join("|");`,
	`event.value = AFMakeNumber(getField("empty").value) * 3 + AFMakeNumber(getField("b").value);`,
	`event.value = [typeof getField("a").value, typeof getField("comma").value, typeof getField("name").value, typeof getField("empty").value, typeof getField("blank").value, getField("hex").value, getField("spaced").value].join("|");`,
	`event.value = getField("a").valueAsString + getField("comma").valueAsString + getField("a").name;`,
	`event.value = getField("missing") === null;`,
	`event.value = getField("a").getArray().length + getField("a").getArray()[0].value;`,
	`event.target.value = 1;`,
	`throw new Error("Callback error");`,
	`event.value = nothing.at.all;`,
	`null.x = 1;`,
	`const k = 1; k = 2;`,
	`var a = [1]; a[4294967295] = 2; event.value = a.length + ":" + a[9999999999] + a["4294967294"] + a[4294967295];`,
	"event.value = \"" + strings.Repeat("([{", 200) + "\"; // " + strings.Repeat("(", 200) + "\n/* " + strings.Repeat("[", 200) + " */",
}

// TestRun_AnswersAsACompleteEngine pins that every script the interpreter
// runs gives the value goja, a complete ECMAScript engine, gives it, and
// fails where goja throws.
func TestRun_AnswersAsACompleteEngine(t *testing.T) {
	t.Parallel()
	for _, script := range honestScripts {
		got, gotErr := runScript(context.Background(), script, MaxSteps)
		want, wantErr := runReference(t, script)
		if (gotErr != nil) != (wantErr != nil) {
			t.Errorf("%s\n  error %v, reference error %v", script, gotErr, wantErr)
			continue
		}
		if gotErr == nil && got != want {
			t.Errorf("%s\n  = %q, reference %q", script, got, want)
		}
	}
}

// TestRun_RefusesWhatItDoesNotRun pins that a script using a construct the
// interpreter leaves out fails before it runs, as ErrUnsupported.
func TestRun_RefusesWhatItDoesNotRun(t *testing.T) {
	t.Parallel()
	for _, script := range []string{
		`event.value = /^(a+)+$/.test("aaaa!");`,
		`class C {} event.value = 1;`,
		`function* g() { yield 1; } event.value = 1;`,
		`event.value = {get x() { return 1; }}.x;`,
		`outer: for (;;) { break outer; }`,
		`var [a] = [1];`,
		`event.value = Math.max(...[1, 2]);`,
		`event.value = 1n;`,
		`async function f() {} event.value = 1;`,
		`with (Math) { event.value = PI; }`,
		`event.value = ({}) instanceof Object;`,
		"event.value = " + strings.Repeat("[", maxNestingDepth) + strings.Repeat("]", maxNestingDepth) + ";",
		"event.value = " + strings.Repeat("[", 20000) + strings.Repeat("]", 20000) + ";",
	} {
		_, err := runScript(context.Background(), script, MaxSteps)
		if !errors.Is(err, ErrUnsupported) {
			t.Errorf("%.60s: error %v, want ErrUnsupported", script, err)
		}
	}
}

// TestRun_FailsAsAScriptOnWhatItDoesNotDefine pins that globals and methods
// the library leaves out (JSON, RegExp, Date, eval, sort) throw, as a missing
// variable does, rather than running unbounded native code.
func TestRun_FailsAsAScriptOnWhatItDoesNotDefine(t *testing.T) {
	t.Parallel()
	for _, script := range []string{
		`event.value = JSON.stringify([]);`,
		`event.value = new RegExp("a+").test("a");`,
		`event.value = "aaaa".match("a+");`,
		`event.value = new Date().getTime();`,
		`event.value = eval("1");`,
		`event.value = Function("return 1")();`,
		`event.value = [2, 1].sort();`,
		`event.value = new Proxy({}, {});`,
		`event.value = new ArrayBuffer(8);`,
		`event.value = String.fromCharCode(65);`,
	} {
		_, err := runScript(context.Background(), script, MaxSteps)
		var thrown *ScriptError
		if !errors.As(err, &thrown) {
			t.Errorf("%s: error %v, want a script error", script, err)
		}
	}
}

// TestRun_StopsAtItsMemoryBudget pins that a script allocating without end
// stops with ErrBudget once it has been charged MaxMemory, whatever it
// allocates with, and that the charge never passes the budget.
func TestRun_StopsAtItsMemoryBudget(t *testing.T) {
	t.Parallel()
	for _, script := range []string{
		`var s = "ab"; for (var i = 0; i < 40; i++) { s = s + s; }`,
		`var a = []; while (true) { a.push(a.length); }`,
		`var a = []; for (var i = 0; i < 400000; i++) { a = [a]; } event.value = a.join();`,
		`event.value = "ab".repeat(1 << 26);`,
		`event.value = "".padStart(1 << 30, "ab");`,
		`event.value = new Array(1 << 28);`,
		`var a = []; a[1e9] = 1;`,
		`var a = []; a[4294967294] = 1;`,
		`var s = "é😀".repeat(1 << 18); while (true) { s.split(""); }`,
		`var a = []; a.length = 4e9 - 1;`,
		`var o = {}; for (var i = 0; ; i++) { o["k" + i] = i; }`,
		`var fs = []; while (true) { fs.push(function () {}); }`,
		`function f() { var a = [1, 2, 3, 4, 5, 6, 7, 8]; return f; } var g = []; while (true) { g.push(f()); }`,
		`var s = "x"; while (true) { s = s.concat(s); }`,
		`var s = "abcdefgh"; while (true) { s = s + s; s.split(""); }`,
		"var s = 'x'; while (true) { s = `${s}${s}`; }",
	} {
		t.Run(script, func(t *testing.T) {
			t.Parallel()
			in := New(MaxSteps, nil)
			if err := in.SetEvent(); err != nil {
				t.Fatal(err)
			}
			err := in.Run(context.Background(), script)
			if !errors.Is(err, ErrBudget) {
				t.Errorf("error %v, want ErrBudget", err)
			}
			if in.Spent() > MaxMemory {
				t.Errorf("charged %d, past %d", in.Spent(), MaxMemory)
			}
		})
	}
}

// TestRun_ReplaceChargesItsExpansionFirst pins that a replacement whose $
// patterns expand to far more than the memory budget stops with ErrBudget
// before the expansion is built: 200 copies of the 1 MiB text after the
// match would take 200 MiB.
func TestRun_ReplaceChargesItsExpansionFirst(t *testing.T) {
	for _, script := range []string{
		"var s = 'x'.repeat(1 << 20); event.value = s.replace('x', \"$'\".repeat(200));",
		"var s = 'x'.repeat(1 << 20); event.value = (s + 'y').replace('y', '$`'.repeat(200));",
		"var s = 'x'.repeat(1 << 20); event.value = s.replace(s, '$&'.repeat(200));",
	} {
		in := New(MaxSteps, nil)
		if err := in.SetEvent(); err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := in.Run(context.Background(), script)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrBudget) {
			t.Errorf("%.60s: error %v, want ErrBudget", script, err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
			t.Errorf("%.60s: allocated %d bytes, want under 16 MiB", script, got)
		}
	}
}

// TestRun_ReplaceExpandsItsPatterns pins GetSubstitution (ECMA-262,
// 22.1.3.19.1) on a text pattern, the patterns and a lone or unknown $.
func TestRun_ReplaceExpandsItsPatterns(t *testing.T) {
	t.Parallel()
	for script, want := range map[string]string{
		`event.value = "abcde".replace("c", "[$&|$$|$` + "`" + `|$'|$1|$]");`: "ab[c|$|ab|de|$1|$]de",
		`event.value = "abc".replace("b", "$");`:                              "a$c",
		`event.value = "abc".replace("b", "");`:                               "ac",
		`event.value = "abc".replace("z", "$&$&");`:                           "abc",
	} {
		got, err := runScript(context.Background(), script, MaxSteps)
		if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", script, got, err, want)
		}
	}
}

// TestRun_StopsAtItsStepBudget pins that a script that never ends stops with
// ErrBudget once it has taken its steps, in a loop, in a conversion it
// triggers, in a call chain that keeps catching what it throws, and in a loop
// of native calls each reading a long text, which counts the text it reads.
// The stop is at the same step whatever the machine: a run takes one step
// more than its budget, then fails.
func TestRun_StopsAtItsStepBudget(t *testing.T) {
	t.Parallel()
	const budget = MaxSteps / 10
	for _, script := range []string{
		`while (true) {}`,
		`for (;;) {}`,
		`event.value = {toString: function () { while (true) {} }};`,
		`function f() { try { f(); } catch (e) { f(); } } f();`,
		`var a = [1, 2, 3]; while (true) { a.join(); a.indexOf(4); }`,
		`var s = "é".repeat(1 << 18); while (true) { s.charAt(250000); s.charCodeAt(250000); s.indexOf("x", 100000); s < s + "a"; }`,
		`var s = "x".repeat(1 << 24); while (true) { s.indexOf("y"); }`,
		`var s = "x".repeat(1 << 24); while (true) { s.length; s[5]; }`,
		`var s = "x".repeat(1 << 23), t = s.slice(1) + "x"; while (true) { s === t; s == t; s < t; }`,
		`var s = "x".repeat(1 << 23), o = {}; while (true) { o[s]; s in o; }`,
		`var s = "1".repeat(1 << 23); while (true) { s * 1; }`,
		`var s = "x".repeat(1 << 23), a = []; for (var i = 0; i < 100000; i++) { a.push(i); } while (true) { a.indexOf(s); }`,
	} {
		in := New(budget, NewForm(nil, maps.Clone(testFields)))
		if err := in.SetEvent(); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		err := in.Run(context.Background(), script)
		if err == nil {
			_, err = in.EventValue(context.Background())
		}
		if !errors.Is(err, ErrBudget) {
			t.Errorf("%.60s: error %v, want ErrBudget", script, err)
		}
		if errors.Is(err, errSteps) && in.Steps() != budget+1 {
			t.Errorf("%.60s: stopped after %d steps, want %d", script, in.Steps(), budget+1)
		}
		if d := time.Since(start); d > testlimit.Duration(time.Second) {
			t.Errorf("%.60s: stopped after %v", script, d)
		}
	}
}

// TestRun_StopsAtTheSameStep pins that where a run stops depends on the
// script alone: a script that ends in S steps ends under a budget of S steps,
// and fails with ErrBudget under a budget of S - 1, on every machine and under
// any load, so a form's values never depend on how fast it ran.
func TestRun_StopsAtTheSameStep(t *testing.T) {
	t.Parallel()
	const script = `var s = "é".repeat(4096), n = 0; for (var i = 0; i < 1000; i++) { n += s.indexOf("x") + s.length; } event.value = n;`
	run := func(budget uint64) (uint64, error) {
		in := New(budget, NewForm(nil, maps.Clone(testFields)))
		if err := in.SetEvent(); err != nil {
			return 0, err
		}
		err := in.Run(context.Background(), script)
		return in.Steps(), err
	}
	steps, err := run(MaxSteps)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := run(steps); err != nil || got != steps {
		t.Errorf("under a budget of %d steps: %d steps, %v; want %d steps, no error", steps, got, err, steps)
	}
	if _, err := run(steps - 1); !errors.Is(err, ErrBudget) {
		t.Errorf("under a budget of %d steps: %v, want ErrBudget", steps-1, err)
	}
}

// TestRun_StopsWithTheContext pins that a done context stops a script with
// its error, which a catch clause does not see.
func TestRun_StopsWithTheContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := runScript(ctx, `while (true) { try { while (true) {} } catch (e) {} }`, MaxSteps)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v, want context.DeadlineExceeded", err)
	}
}

// TestRun_BoundsItsCallDepth pins that endless recursion throws a RangeError
// at maxCallDepth, which a script can catch, instead of growing the Go stack.
func TestRun_BoundsItsCallDepth(t *testing.T) {
	t.Parallel()
	got, err := runScript(context.Background(),
		`var n = 0; function f() { n++; f(); } try { f(); } catch (e) { event.value = e.name + n; }`, MaxSteps)
	if err != nil {
		t.Fatal(err)
	}
	if want := "RangeError64"; got != want {
		t.Errorf("value = %q, want %q", got, want)
	}
}

// TestRun_RefusesALongScript pins that a script past MaxScriptLength does not
// run.
func TestRun_RefusesALongScript(t *testing.T) {
	t.Parallel()
	script := "event.value = 1;" + strings.Repeat(" ", MaxScriptLength)
	if _, err := runScript(context.Background(), script, MaxSteps); !errors.Is(err, ErrUnsupported) {
		t.Errorf("error %v, want ErrUnsupported", err)
	}
}

// TestRun_KeepsGlobalsAcrossScripts pins that a function one script declares
// serves the scripts after it, as document-level scripts serve calculations.
func TestRun_KeepsGlobalsAcrossScripts(t *testing.T) {
	t.Parallel()
	in := New(MaxSteps, nil)
	if err := in.Run(context.Background(), `function twice(x) { return 2 * x; } var base = 20;`); err != nil {
		t.Fatal(err)
	}
	if err := in.SetEvent(); err != nil {
		t.Fatal(err)
	}
	if err := in.Run(context.Background(), `event.value = twice(base) + 2;`); err != nil {
		t.Fatal(err)
	}
	got, err := in.EventValue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "42" {
		t.Errorf("value = %q, want 42", got)
	}
}
