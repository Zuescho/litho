package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// costSmallInputs are the generated inputs small enough to build and convert
// in a unit test, one of each format.
var costSmallInputs = []string{"text-line", "html-report-s", "md-report-s", "docx-report-s", "odt-report-s", "xlsx-sales-s", "ods-sales-s", "csv-10k", "pptx-20slides", "odp-deck-s"}

// TestCostRowsNameKnownInputs checks every row reads an input the set
// defines, under a name no other row takes.
func TestCostRowsNameKnownInputs(t *testing.T) {
	t.Parallel()

	inputs := costInputs()
	seen := map[string]bool{}
	for _, r := range costRows() {
		if _, ok := inputs[r.input]; !ok {
			t.Errorf("row %s reads the unknown input %q", r.name(), r.input)
		}
		if seen[r.name()] {
			t.Errorf("two rows are named %s", r.name())
		}
		seen[r.name()] = true
		if _, ok := costOps[r.op]; !ok && r.op != "convert" && r.op != "cold" {
			t.Errorf("row %s runs the unknown operation %q", r.name(), r.op)
		}
	}
	for _, in := range costPDFs {
		if in.write != nil || in.pdf == "" {
			t.Errorf("the PDF input %s names no corpus file", in.name)
		}
	}
}

// TestCostGeneratedInputsAreStable builds the small inputs twice and checks
// both builds wrote the same bytes, so a name reads the same file on every
// machine.
func TestCostGeneratedInputsAreStable(t *testing.T) {
	t.Parallel()

	inputs := costInputs()
	var want []costInput
	for _, name := range costSmallInputs {
		want = append(want, inputs[name])
	}
	a, b := t.TempDir(), t.TempDir()
	for _, dir := range []string{a, b} {
		if err := buildCostInputs(dir, want, func(string) {}); err != nil {
			t.Fatal(err)
		}
	}
	for _, in := range want {
		x, err := os.ReadFile(filepath.Join(a, in.name, in.file))
		if err != nil {
			t.Fatal(err)
		}
		y, err := os.ReadFile(filepath.Join(b, in.name, in.file))
		if err != nil {
			t.Fatal(err)
		}
		if len(x) == 0 || !bytes.Equal(x, y) {
			t.Errorf("%s: two builds wrote %d and %d bytes that differ", in.name, len(x), len(y))
		}
	}
	// A build finds what is there and writes nothing again.
	if err := buildCostInputs(a, want, func(s string) { t.Errorf("rebuilt: %s", s) }); err != nil {
		t.Fatal(err)
	}
}

// TestCostMeasuresEachFormat converts the small input of each format in a
// child process, the test binary through [TestMain], and checks the child
// read every quantity a conversion has.
func TestCostMeasuresEachFormat(t *testing.T) {
	t.Chdir(filepath.Join("..", "..", "..", ".."))

	fonts, err := fixtureFontDirs(fixtureFontsRoot(), diffFontsTarget)
	if err != nil {
		t.Skipf("fixture fonts: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inputs := costInputs()
	dir := t.TempDir()
	var want []costInput
	for _, name := range costSmallInputs {
		if raceEnabled && !costRaceSample[name] {
			continue
		}
		want = append(want, inputs[name])
	}
	if err := buildCostInputs(dir, want, func(string) {}); err != nil {
		t.Fatal(err)
	}
	m := costMeasurer{exe: exe, fonts: fonts, copies: 2}
	for _, in := range want {
		row := costRow{op: "convert", input: in.name}
		if in.name == "text-line" {
			row.op = "cold"
		}
		res, proc, err := m.run(t.Context(), row, costSource(in, dir, ""), "")
		if err != nil {
			t.Fatalf("%s: %v", in.name, err)
		}
		c := res.Cost
		if res.Result != "pdf" || c.OutputPages == 0 || c.OutputBytes == 0 || c.InputBytes == 0 || c.AllocBytes == 0 || c.HeapPeakBytes == 0 || c.Copies != 2 || proc.seconds <= 0 {
			t.Errorf("%s: %s %s, %+v, %+v", in.name, res.Result, res.Detail, *c, proc)
		}
		if c.BudgetPeakBytes == 0 && in.name != "pptx-20slides" && in.name != "odp-deck-s" {
			t.Errorf("%s: the budget's peak was not read", in.name)
		}
	}
}

// costRaceSample names the small inputs [TestCostMeasuresEachFormat]
// converts under the race detector: the cold row, an HTML report and the
// deck whose budget is not read. Each input is a child process of the
// race-built test binary, whose readings are never taken, and the
// converters run under the detector in their own packages.
var costRaceSample = map[string]bool{"text-line": true, "html-report-s": true, "pptx-20slides": true}

// costAllocObjectsAgree is how many objects two allocation runs of one
// small row may differ by: the goroutines a conversion starts still
// interleave on the one processor at moments the scheduler picks.
const costAllocObjectsAgree = 32

// TestCostAllocRunsAgree runs the noisiest small rows in the allocation
// pass's environment and checks that the child kept the collector off and
// that its runs allocate the same to within [costAllocObjectsAgree]. The
// child is this test binary: under the race detector, whose scheduler
// picks goroutines at random, its runs differ by thousands of objects, and
// no reading is ever taken from such a build.
func TestCostAllocRunsAgree(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's scheduler is random: allocation runs do not agree")
	}
	t.Chdir(filepath.Join("..", "..", "..", ".."))

	fonts, err := fixtureFontDirs(fixtureFontsRoot(), diffFontsTarget)
	if err != nil {
		t.Skipf("fixture fonts: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inputs := costInputs()
	dir := t.TempDir()
	want := []costInput{inputs["pptx-20slides"], inputs["html-report-s"]}
	if err := buildCostInputs(dir, want, func(string) {}); err != nil {
		t.Fatal(err)
	}
	m := costMeasurer{exe: exe, fonts: fonts, copies: 1, env: costAllocEnv(costAllocMemLimitDefault)}
	for _, in := range want {
		var objects []uint64
		for range 3 {
			res, _, err := m.run(t.Context(), costRow{op: "convert", input: in.name}, costSource(in, dir, ""), "")
			if err != nil {
				t.Fatalf("%s: %v", in.name, err)
			}
			if res.Cost.GCCount != 0 {
				t.Errorf("%s: %d collections with the collector off", in.name, res.Cost.GCCount)
			}
			objects = append(objects, res.Cost.AllocObjects)
		}
		if lo, hi := slices.Min(objects), slices.Max(objects); hi-lo > costAllocObjectsAgree {
			t.Errorf("%s: allocated objects %v differ by %d", in.name, objects, hi-lo)
		}
	}
}

// TestCostMeasuresAPDFOperation runs the PDF operations on a PDF the test
// converts, writing profiles for one.
func TestCostMeasuresAPDFOperation(t *testing.T) {
	t.Chdir(filepath.Join("..", "..", "..", ".."))

	fonts, err := fixtureFontDirs(fixtureFontsRoot(), diffFontsTarget)
	if err != nil {
		t.Skipf("fixture fonts: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	in := costInputs()["html-report-s"]
	if err := buildCostInputs(dir, []costInput{in}, func(string) {}); err != nil {
		t.Fatal(err)
	}
	// The PDF is the conversion of the report.
	src := filepath.Join(dir, "report.pdf")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	job := &costJob{out: f}
	run, _, err := costOperation("convert", costSource(in, dir, ""), fonts)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	m := costMeasurer{exe: exe, fonts: fonts, copies: 1}
	ops := make([]string, 0, len(costOps))
	for op := range costOps {
		// Under the race detector only the rewrite runs, the one operation
		// that writes profiles: each operation is a child process of the
		// race-built test binary, whose readings are never taken.
		if raceEnabled && op != "rewrite" {
			continue
		}
		ops = append(ops, op)
	}
	slices.Sort(ops)
	profiles := filepath.Join(dir, "profiles")
	for _, op := range ops {
		profile := ""
		if op == "rewrite" {
			profile = profiles
		}
		res, _, err := m.run(t.Context(), costRow{op: op, input: "report"}, src, profile)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if res.Result != "pdf" || res.Cost.AllocBytes == 0 {
			t.Errorf("%s: %s %s", op, res.Result, res.Detail)
		}
		if op != "render" && op != "pdfa" && op != "pdfua" && res.Cost.OutputBytes == 0 {
			t.Errorf("%s: produced nothing", op)
		}
	}
	for _, name := range []string{costCPUProfile, costHeapProfile, costAllocProfile, costMutexProfile, costBlockProfile} {
		if info, err := os.Stat(filepath.Join(profiles, name)); err != nil || info.Size() == 0 {
			t.Errorf("profile %s: %v", name, err)
		}
	}
}

// TestCostReadingSummarizes checks the median, the spread, the ratios and
// the comparison of two readings.
func TestCostReadingSummarizes(t *testing.T) {
	t.Parallel()

	rr := costRowReading{Row: "x", Op: "convert", InputBytes: 100}
	for _, wall := range []float64{3, 1, 2} {
		rr.add(convertOneResult{Result: "pdf", Cost: &costSample{WallSeconds: wall, AllocBytes: 400, BudgetPeakBytes: 50, InputBytes: 100}}, costProcess{rss: 200}, nil)
	}
	rr.summarize()
	if rr.Median["wall_s"] != 2 || rr.Min["wall_s"] != 1 || rr.Max["wall_s"] != 3 || costSpread(rr, "wall_s") != 1 {
		t.Errorf("wall: median %v, min %v, max %v", rr.Median["wall_s"], rr.Min["wall_s"], rr.Max["wall_s"])
	}
	if rr.Median["rss_per_input"] != 2 || rr.Median["rss_per_budget"] != 4 || rr.Median["alloc_per_input"] != 4 {
		t.Errorf("ratios: %v", rr.Median)
	}
	after := rr
	after.Median = map[string]float64{"wall_s": 1}
	dir := t.TempDir()
	write := func(name string, rows ...costRowReading) string {
		data, err := json.Marshal(costReading{Rows: rows})
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var out bytes.Buffer
	over, err := compareCost(&out, write("a.json", rr), write("b.json", after, costRowReading{Row: "y"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "-50.0") || !strings.Contains(out.String(), "y (after only)") || len(over) != 0 {
		t.Errorf("comparison, %v over:\n%s", over, out.String())
	}

	// A median past its bound is named; one at the bound or under it, or
	// a column with no bound, is not.
	grown := rr
	grown.Median = map[string]float64{"alloc_bytes": 410, "budget_peak_bytes": 51, "wall_s": 9}
	limits, err := parseCostGrowth("alloc_bytes:2.5, budget_peak_bytes:0")
	if err != nil {
		t.Fatal(err)
	}
	over, err = compareCost(io.Discard, write("c.json", rr), write("d.json", grown), limits)
	if err != nil {
		t.Fatal(err)
	}
	if len(over) != 1 || !strings.Contains(over[0], "x budget MiB") {
		t.Errorf("over the bounds: %q", over)
	}
	for _, bad := range []string{"alloc_bytes", "alloc_bytes:x", "nothing:2", "alloc_bytes:-1"} {
		if _, err := parseCostGrowth(bad); err == nil {
			t.Errorf("--max-growth=%s was accepted", bad)
		}
	}

	// The heap a conversion adds, past the process's, over its budget.
	held := costRowReading{Row: "h", Op: "convert", InputBytes: 1}
	held.add(convertOneResult{Result: "pdf", Cost: &costSample{HeapPeakBytes: 70 << 20, HeapBaseBytes: 10 << 20, BudgetPeakBytes: 40 << 20}}, costProcess{}, nil)
	held.summarize()
	if r := held.Median["heap_per_budget"]; r != 1.5 {
		t.Errorf("heap per budget %v, want 1.5", r)
	}
	if got := heapOverBudget([]costRowReading{held, rr}, 1.4); len(got) != 1 || !strings.HasPrefix(got[0], "h:") {
		t.Errorf("over 1.4: %q", got)
	}
	if got := heapOverBudget([]costRowReading{held}, 1.5); len(got) != 0 {
		t.Errorf("over 1.5: %q", got)
	}
	if got := heapOverBudget([]costRowReading{held}, 0); got != nil {
		t.Errorf("no bound: %q", got)
	}

	failed := costRowReading{Row: "z"}
	failed.add(convertOneResult{}, costProcess{}, errCostCrash)
	failed.summarize()
	if failed.Result != "crash" || failed.Median != nil {
		t.Errorf("a crashed run: %+v", failed)
	}
}

// TestCostAllocPassSummarizes checks the allocation pass gives the
// allocation columns and its collections, and leaves the others to the runs.
func TestCostAllocPassSummarizes(t *testing.T) {
	t.Parallel()

	rr := costRowReading{Row: "x", Op: "convert", InputBytes: 100}
	for _, alloc := range []uint64{500, 400, 450} {
		rr.add(convertOneResult{Result: "pdf", Cost: &costSample{AllocBytes: alloc, AllocObjects: 9, HeapPeakBytes: 7, InputBytes: 100}}, costProcess{}, nil)
	}
	for _, alloc := range []uint64{420, 420, 421} {
		rr.addAlloc(convertOneResult{Result: "pdf", Cost: &costSample{AllocBytes: alloc, AllocObjects: 5, GCCount: 1}}, costProcess{}, nil)
	}
	rr.summarize()
	if rr.Median["alloc_bytes"] != 420 || rr.Max["alloc_bytes"] != 421 || rr.Median["alloc_objects"] != 5 || rr.Median[costAllocGC] != 1 {
		t.Errorf("allocation columns: median %v, max %v", rr.Median, rr.Max)
	}
	if rr.Median["heap_peak_bytes"] != 7 || rr.Median["alloc_per_input"] != 4.2 {
		t.Errorf("other columns: %v", rr.Median)
	}
	if got := costSpreadText(rr, "alloc_bytes"); got != "0.24 % over 3" {
		t.Errorf("spread %q", got)
	}

	// A failed allocation run makes the row's result say so.
	failed := rr
	failed.addAlloc(convertOneResult{}, costProcess{}, errCostCrash)
	if failed.Result != "crash" || !strings.HasPrefix(failed.Detail, "allocation run: ") {
		t.Errorf("a crashed allocation run: %s %s", failed.Result, failed.Detail)
	}

	for v, want := range map[string]int64{"2GiB": 2 << 30, "512MiB": 512 << 20, "4096": 4096, "7B": 7} {
		if got, err := parseMemLimit(v); err != nil || got != want {
			t.Errorf("parseMemLimit(%q) = %d, %v", v, got, err)
		}
	}
	for _, v := range []string{"", "GiB", "-1GiB", "2GB", "off", "99999999999TiB"} {
		if _, err := parseMemLimit(v); err == nil {
			t.Errorf("parseMemLimit(%q) was accepted", v)
		}
	}
}

// TestCostCompareSettings checks a comparison refuses readings taken with
// different settings, warns of different Go versions, and names the spread
// of a row past its bound.
func TestCostCompareSettings(t *testing.T) {
	t.Parallel()

	row := func(alloc ...uint64) costRowReading {
		rr := costRowReading{Row: "x", Op: "convert", InputBytes: 1}
		for _, a := range alloc {
			rr.add(convertOneResult{Result: "pdf", Cost: &costSample{AllocBytes: a}}, costProcess{}, nil)
			rr.addAlloc(convertOneResult{Result: "pdf", Cost: &costSample{AllocBytes: a}}, costProcess{}, nil)
		}
		rr.summarize()
		return rr
	}
	pass := &costAllocPass{Runs: 3, GOGC: "off", GOMAXPROCS: "1", GOMEMLIMIT: "2GiB"}
	base := costReading{GOOS: "linux", GOARCH: "amd64", CPUs: 4, GoVersion: "go1", GOGC: "10", Copies: 1, Alloc: pass, Rows: []costRowReading{row(1000, 1001, 1002)}}
	dir := t.TempDir()
	write := func(name string, r costReading) string {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	before := write("before.json", base)
	limits := costGrowth{"alloc_bytes": 0.3}

	same := base
	same.Runs, same.Taken = 9, "later"
	if over, err := compareCost(io.Discard, before, write("same.json", same), limits); err != nil || len(over) != 0 {
		t.Errorf("the same settings: %v, %v", over, err)
	}

	for name, change := range map[string]func(*costReading){
		"GOGC":          func(r *costReading) { r.GOGC = "100" },
		"GOMEMLIMIT":    func(r *costReading) { r.GOMEMLIMIT = "1GiB" },
		"CPUs":          func(r *costReading) { r.CPUs = 8 },
		"copies":        func(r *costReading) { r.Copies = 2 },
		"GOARCH":        func(r *costReading) { r.GOARCH = "arm64" },
		"no alloc pass": func(r *costReading) { r.Alloc = nil },
		"alloc limit":   func(r *costReading) { a := *pass; a.GOMEMLIMIT = "4GiB"; r.Alloc = &a },
	} {
		other := base
		change(&other)
		if _, err := compareCost(io.Discard, before, write(name+".json", other), limits); !errors.Is(err, errCostSettings) {
			t.Errorf("%s: %v", name, err)
		}
	}

	grown := base
	grown.GoVersion = "go2"
	grown.Rows = []costRowReading{row(1010, 1004, 1005)}
	var out bytes.Buffer
	over, err := compareCost(&out, before, write("grown.json", grown), limits)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "go1 and go2") {
		t.Errorf("no warning of the Go versions:\n%s", out.String())
	}
	if len(over) != 1 || !strings.Contains(over[0], "+0.40 %") || !strings.Contains(over[0], "runs spread 0.20 % over 3 recorded, 0.60 % over 3 now") {
		t.Errorf("over the bound: %q", over)
	}
}

// TestSelectCostRows checks names and globs select rows, and a pattern no
// row matches fails.
func TestSelectCostRows(t *testing.T) {
	t.Parallel()

	rows := costRows()
	got, err := selectCostRows(rows, "html-1mib, rewrite/*")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 2 || got[0].name() != "html-1mib" || got[1].op != "rewrite" {
		t.Errorf("selected %v", got)
	}
	if _, err := selectCostRows(rows, "nothing-*"); err == nil {
		t.Error("a pattern no row matches was accepted")
	}
}
