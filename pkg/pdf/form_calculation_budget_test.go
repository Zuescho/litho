package pdf

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// calculationBudgetPDF builds the document of a hostile form: one page, one
// text field "total" storing "0", listed in /CO, whose calculate action runs
// script.
func calculationBudgetPDF(script string) []byte {
	escaped := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(script)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /CO [4 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /FT /Tx /T (total) /V (0) /Rect [10 10 190 40] /P 3 0 R /AA << /C 5 0 R >> >>",
		"<< /S /JavaScript /JS (" + escaped + ") >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offs := make([]int, len(objs))
	for i, body := range objs {
		offs[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offs {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// calculationBudgetCase is a calculate action and what FormFields must report
// for its field: its value, and a text its CalculationError holds when reason
// is set.
type calculationBudgetCase struct {
	script string
	want   string
	reason string
}

// calculationBudgetCases are the scripts a hostile form can run: a control,
// then scripts that spend time or memory in one native call of a JavaScript
// engine, where an interrupt does not reach.
var calculationBudgetCases = map[string]calculationBudgetCase{
	"control":           {`event.value = 6 * 7;`, "42", ""},
	"regexp backtrack":  {`event.value = /^(?=a)(a+)+$/.test("a".repeat(40) + "!");`, "0", ""},
	"regexp from text":  {`event.value = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!".match("^(a+)+$");`, "0", ""},
	"nested join":       {`var a = []; for (var i = 0; i < 400000; i++) { a = [a]; } event.value = a.join();`, "0", ""},
	"nested stringify":  {`var a = []; for (var i = 0; i < 400000; i++) { a = [a]; } event.value = JSON.stringify(a);`, "0", ""},
	"nested toString":   {`var a = []; for (var i = 0; i < 400000; i++) { a = [a]; } event.value = String(a);`, "0", ""},
	"big strings":       {`var keep = []; for (var i = 0; i < 1000; i++) { keep.push("ab".repeat(1 << 26) + i); } event.value = keep.length;`, "0", ""},
	"doubling":          {`var s = "ab"; for (var i = 0; i < 40; i++) { s = s + s; } event.value = s.length;`, "0", ""},
	"array growth":      {`var a = []; while (true) { a.push(a.length); }`, "0", ""},
	"pad":               {`event.value = "".padStart(1 << 30, "ab").length;`, "0", ""},
	"array fill":        {`event.value = new Array(1 << 28).fill(0).length;`, "0", ""},
	"endless loop":      {`while (true) {}`, "0", "budget"},
	"recursion":         {`function f(n) { return f(n + 1) + 1; } event.value = f(0);`, "0", ""},
	"closures":          {`var fs = []; while (true) { var x = [1, 2, 3, 4]; fs.push(function () { return x; }); }`, "0", ""},
	"object properties": {`var o = {}; for (var i = 0; ; i++) { o["k" + i] = i; }`, "0", ""},
	"deep nesting":      {"event.value = " + strings.Repeat("[", 20000) + strings.Repeat("]", 20000) + ";", "0", ""},
	"long script":       {"event.value = 1" + strings.Repeat(",1", 32000) + ";", "1", ""},
	"too long a script": {"event.value = 1" + strings.Repeat(",1", 40000) + ";", "0", "past 65536"},
	// A thrown text of 10 MB, within the memory budget: the reason quotes
	// its first bytes alone.
	"a thrown 10 MB text": {`throw "\n" + "x".repeat(10 << 20);`, "0", "script threw  xxx"},
}

// calculationChildEnv names the case a child test process runs.
const calculationChildEnv = "LITHO_CALCULATION_BUDGET_CASE"

// calculationChildMemory is the most memory, every runtime class counted, a
// child process may map before it kills itself: a guard of the harness, so
// that a script that escapes its budget fails the test and not the machine.
const calculationChildMemory = 1536 << 20

// calculationResult is what a child process measures of one FormFields call.
type calculationResult struct {
	Returned bool          `json:"returned"`
	Wall     time.Duration `json:"wall"`
	Value    string        `json:"value"`
	Err      string        `json:"err"`
	// TooLarge is set when the call failed with ErrFormTooLarge, an error
	// IsInvalidInput reports, and Fields counts the fields it returned.
	TooLarge bool `json:"too_large"`
	Fields   int  `json:"fields"`
	// Reason is the CalculationError of the field "total".
	Reason string `json:"reason"`
	// Reasons counts the fields that report a CalculationError, and
	// ReasonText the bytes of the distinct reasons they report.
	Reasons    int `json:"reasons"`
	ReasonText int `json:"reason_text"`
	// Lingering lists the goroutines running script code after the call
	// returned, or while it had not.
	Lingering int `json:"lingering"`
	// PeakTotal and PeakStacks are the most memory the process mapped while
	// the call ran, every class counted and goroutine stacks alone, above what
	// it mapped before.
	PeakTotal  uint64 `json:"peak_total"`
	PeakStacks uint64 `json:"peak_stacks"`
	// Killed names the guard that ended the child, if one did.
	Killed string `json:"killed,omitempty"`
}

// calculationStillRunning counts the goroutines whose stack runs script code.
func calculationStillRunning() int {
	buf := make([]byte, 8<<20)
	n := runtime.Stack(buf, true)
	count := 0
	for g := range strings.SplitSeq(string(buf[:n]), "\n\n") {
		if strings.Contains(g, "TestFormFieldsCalculationChild") && !strings.Contains(g, "annotation.") {
			continue
		}
		if strings.Contains(g, "dop251/goja") || strings.Contains(g, "regexp2") || strings.Contains(g, "annotation.") {
			count++
		}
	}
	return count
}

// TestFormFieldsCalculationChild runs one case of
// [TestFormFieldsCalculationsStayInTheirBudget] in a child process and prints
// what it measured. It does nothing in a plain test run.
func TestFormFieldsCalculationChild(t *testing.T) {
	name := os.Getenv(calculationChildEnv)
	if name == "" {
		t.Skip("runs as a child of TestFormFieldsCalculationsStayInTheirBudget")
	}
	var data []byte
	if tc, ok := calculationBudgetCases[name]; ok {
		data = calculationBudgetPDF(tc.script)
	} else if hd, ok := hostileFormDocument(name); ok {
		data = hd
	} else {
		t.Fatalf("no case %q", name)
	}
	debug.SetMaxStack(512 << 20)

	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/stacks:bytes"}}
	metrics.Read(samples)
	baseTotal, baseStacks := samples[0].Value.Uint64(), samples[1].Value.Uint64()
	var peakTotal, peakStacks atomic.Uint64
	emit := func(res calculationResult) {
		res.PeakTotal, res.PeakStacks = peakTotal.Load(), peakStacks.Load()
		out, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("CALCULATION-RESULT %s\n", out)
		os.Exit(0)
	}
	go func() {
		s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/stacks:bytes"}}
		for {
			metrics.Read(s)
			total, stacks := s[0].Value.Uint64(), s[1].Value.Uint64()
			if total > baseTotal && total-baseTotal > peakTotal.Load() {
				peakTotal.Store(total - baseTotal)
			}
			if stacks > baseStacks && stacks-baseStacks > peakStacks.Load() {
				peakStacks.Store(stacks - baseStacks)
			}
			if total > calculationChildMemory {
				emit(calculationResult{Killed: "memory", Lingering: -1})
			}
			time.Sleep(time.Millisecond)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	type answer struct {
		value, reason               string
		reasons, reasonText, fields int
		err                         error
	}
	done := make(chan answer, 1)
	start := time.Now()
	go func() {
		fields, err := r.FormFields(ctx)
		a := answer{err: err, fields: len(fields)}
		distinct := map[string]bool{}
		for _, f := range fields {
			if f.Name == "total" {
				a.value, a.reason = f.Value, f.CalculationError
			}
			if f.CalculationError != "" {
				a.reasons++
				if !distinct[f.CalculationError] {
					distinct[f.CalculationError] = true
					a.reasonText += len(f.CalculationError)
				}
			}
		}
		done <- a
	}()
	select {
	case a := <-done:
		res := calculationResult{Returned: true, Wall: time.Since(start), Value: a.value, Reason: a.reason, Reasons: a.reasons, ReasonText: a.reasonText, Fields: a.fields}
		if a.err != nil {
			res.Err = a.err.Error()
			res.TooLarge = errors.Is(a.err, ErrFormTooLarge) && IsInvalidInput(a.err)
		}
		// A goroutine the call left running shows within this pause.
		time.Sleep(300 * time.Millisecond)
		res.Lingering = calculationStillRunning()
		emit(res)
	case <-time.After(15 * time.Second):
		emit(calculationResult{Wall: time.Since(start), Lingering: calculationStillRunning()})
	}
}

// calculationWallBound is the longest a FormFields call on a hostile form may
// take: the step budget of the scripts, about a second, and the parse around
// it. The race detector runs the interpreter's steps about ten times slower,
// and the budget counts steps, not time.
func calculationWallBound() time.Duration {
	if raceEnabled {
		return 10 * time.Second
	}
	return testlimit.Duration(3 * time.Second)
}

// calculationMemoryBound is the most memory, above what the process mapped
// before, a FormFields call on a hostile form may make the process map.
const calculationMemoryBound = 192 << 20

// calculationReasonBound is the longest CalculationError a field may report:
// two quoted texts of 256 bytes and the words around them, as the godoc of
// models.FormField promises.
const calculationReasonBound = 1 << 10

// calculationReasonTextBound is the most text the distinct reasons of one
// FormFields call may hold: the 1 MiB the godoc of models.FormField promises,
// and the reason of a field left out past it.
const calculationReasonTextBound = 1<<20 + calculationReasonBound

// calculationRaceSample names the cases of the form tests run in child
// processes, calculations, hostile forms and listings, that the race
// detector runs: a calculation that finishes and one the budget stops.
// FormFields runs the calculations and the listing in the calling
// goroutine, where the detector has no second goroutine to report, and
// under it a case takes several times the wall bound it is held to: a
// hundred thousand failing fields take three times that bound. The run
// without the detector holds every case to its bounds; the interpreter and
// the reasons it reaches run under the detector in the unit tests of
// formcalc and annotation.
var calculationRaceSample = map[string]bool{
	"control":      true,
	"endless loop": true,
}

// TestFormFieldsCalculationsStayInTheirBudget pins that the calculation
// scripts of a hostile form cost what the godoc of FormFields promises: the
// call returns within the budget, leaves no goroutine running script code,
// and maps at most calculationMemoryBound, whatever the script. Each case runs
// in a child process of the test binary under a wall-clock limit and a memory
// guard, so a script that escapes fails the test and not the machine.
func TestFormFieldsCalculationsStayInTheirBudget(t *testing.T) {
	if os.Getenv(calculationChildEnv) != "" {
		t.Skip("child process")
	}
	t.Parallel()

	for name, tc := range calculationBudgetCases {
		t.Run(name, func(t *testing.T) {
			if raceEnabled && !calculationRaceSample[name] {
				t.Skip("left out of the race detector's sample")
			}
			res := runCalculationChild(t, name)
			t.Logf("%s: returned=%v wall=%v value=%q reason=%q lingering=%d peak=%d MiB stacks=%d MiB killed=%q err=%q",
				name, res.Returned, res.Wall, res.Value, res.Reason, res.Lingering, res.PeakTotal>>20, res.PeakStacks>>20, res.Killed, res.Err)
			switch {
			case res.Killed != "":
				t.Fatalf("the child passed its %s guard", res.Killed)
			case !res.Returned:
				t.Fatalf("FormFields had not returned after %v", res.Wall)
			}
			if bound := calculationWallBound(); res.Wall > bound {
				t.Errorf("FormFields returned after %v, past %v", res.Wall, bound)
			}
			if res.Lingering > 0 {
				t.Errorf("%d goroutines still run script code after FormFields returned", res.Lingering)
			}
			if res.PeakTotal > calculationMemoryBound {
				t.Errorf("the process mapped %d MiB more while FormFields ran, past %d MiB", res.PeakTotal>>20, calculationMemoryBound>>20)
			}
			if res.Err != "" {
				t.Errorf("FormFields: %s", res.Err)
			}
			if res.Value != tc.want {
				t.Errorf("total = %q, want %q", res.Value, tc.want)
			}
			checkCalculationReasons(t, res)
			if !strings.Contains(res.Reason, tc.reason) {
				t.Errorf("CalculationError = %q, want it to hold %q", res.Reason, tc.reason)
			}
		})
	}
}

// checkCalculationReasons reports a reason past calculationReasonBound, or
// reasons past calculationReasonTextBound in all.
func checkCalculationReasons(t *testing.T, res calculationResult) {
	t.Helper()
	if len(res.Reason) > calculationReasonBound {
		t.Errorf("CalculationError of %d bytes, past %d", len(res.Reason), calculationReasonBound)
	}
	if res.ReasonText > calculationReasonTextBound {
		t.Errorf("the distinct reasons of %d fields hold %d bytes, past %d", res.Reasons, res.ReasonText, calculationReasonTextBound)
	}
}

// runCalculationChild runs one case in a child process of the test binary
// and returns what it measured, or what killed it.
func runCalculationChild(t *testing.T, name string) calculationResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFormFieldsCalculationChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), calculationChildEnv+"="+name, "GOMEMLIMIT=1GiB", "GOMAXPROCS=2")
	out, err := cmd.CombinedOutput()
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if line, ok := strings.CutPrefix(sc.Text(), "CALCULATION-RESULT "); ok {
			var res calculationResult
			if jerr := json.Unmarshal([]byte(line), &res); jerr != nil {
				t.Fatalf("reading the child's result: %v", jerr)
			}
			return res
		}
	}
	tail := out
	if len(tail) > 2048 {
		tail = tail[:2048]
	}
	return calculationResult{Killed: fmt.Sprintf("process (%v): %s", err, tail)}
}
