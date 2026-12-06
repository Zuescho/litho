package remediation

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/models"
)

// classBoundChildEnv names the case of [classBoundCases] a child process of
// the test binary measures (see [TestRemediationKeepsWhatItsFixersRead]).
const classBoundChildEnv = "LITHO_REMEDIATION_CLASS_BOUND_CHILD"

// classBoundItems is how many items each of [classBoundCases] holds, past
// the cap of validation by three orders of magnitude and sized to seconds.
const classBoundItems = 100_000

// classBoundKept bounds the violations of the case's rule the validation of a
// remediation run keeps: the first 100 of the rule, the cap of validation,
// and a few classes past it.
const classBoundKept = 110

// classBoundRetained bounds the heap the violations a remediation validates
// into hold once the validation returns, a collection after it.
const classBoundRetained = 1 << 20

// classBoundLive bounds the peak live heap of a case's whole remediation, the
// document included: a guard against a remediation that holds memory per
// item elsewhere.
const classBoundLive = 384 << 20

// classBoundCase is a document that fails one rule once per item, and the
// repair its remediation makes.
type classBoundCase struct {
	name    string
	profile string
	rule    compliance.Rule
	build   func() []byte
	// fixed is a fix the remediation must report: the fixer the rule
	// reaches still runs and repairs.
	fixed string
}

// classBoundCases are the documents of
// [TestRemediationKeepsWhatItsFixersRead]: a page of untagged content items,
// each one violation of ISO 14289-1, 7.1 t3 whose context names the item, and
// a hundred pages of annotations with a colour array and no output intent,
// each one violation of ISO 19005-1, 6.5.3 t3 whose context names the
// annotation.
func classBoundCases() []classBoundCase {
	return []classBoundCase{
		{
			name: "untagged items", profile: string(models.PDFUA1), rule: compliance.Rule_14289_1_7_1_t03,
			build: func() []byte {
				data := strings.Repeat("0 0 m 1 1 l S\n", classBoundItems)
				return buildStructPDF(
					"<< /Type /Catalog /Pages 2 0 R >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << >> >>",
					fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(data), data),
				)
			},
			fixed: "generated XMP metadata stream",
		},
		{
			name: "annotation colours", profile: string(models.PDFA1b), rule: compliance.Rule_19005_1_6_5_3_t03,
			// The annotations are spread over a hundred pages: a hundred
			// thousand in one page object is the shape the bound on one
			// object refuses, and as objects of their own they number past
			// maxPlausibleObjNum, where the output intent fixer declines.
			build: func() []byte {
				annot := "<< /Type /Annot /Subtype /Square /Rect [0 0 10 10] /F 4 /C [1 0 0] >> "
				const pages = 100
				objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
				var kids strings.Builder
				for i := range pages {
					fmt.Fprintf(&kids, "%d 0 R ", 3+i)
					objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots ["+strings.Repeat(annot, classBoundItems/pages)+"] /Resources << >> >>")
				}
				objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
				return buildStructPDF(objs...)
			},
			fixed: "added sRGB OutputIntent to catalog for annotation colour arrays",
		},
	}
}

// ruleName spells a rule as "<specification> <clause> t<test>".
func ruleName(r compliance.Rule) string {
	return fmt.Sprintf("%s %s t%d", r.Specification, r.Clause, r.TestNumber)
}

// classBoundResult is what a child measures of one case.
type classBoundResult struct {
	Kept     int      `json:"kept"`
	Found    int      `json:"found"`
	Retained int64    `json:"retained"`
	Live     int64    `json:"live"`
	Fixed    []string `json:"fixed"`
	Killed   string   `json:"killed,omitempty"`
}

// TestRemediationKeepsWhatItsFixersRead pins that what a remediation keeps of
// its validation grows with what its fixers read and not with how often a
// rule fails. Each of [classBoundCases] fails its rule [classBoundItems]
// times; the validation its remediation starts from keeps at most
// [classBoundKept] of them, which hold at most [classBoundRetained] once it
// returns; the whole remediation peaks under [classBoundLive] of live heap;
// and the fixer the rule reaches still repairs. Each case runs in a child
// process under a memory limit, which kills itself past 1.5 GiB resident, so
// a regression fails the test rather than the machine.
//
// Measured: a class of the whole context keeps 100,000 violations of each
// case, which hold 18 MiB and 23 MiB, and the remediations peak at 111 MiB
// and 215 MiB of live heap; a class of what the fixers read keeps 101, which
// hold under 32 KiB, and the remediations peak at about 52 MiB and 177 MiB.
func TestRemediationKeepsWhatItsFixersRead(t *testing.T) {
	if testing.Short() {
		t.Skip("builds documents of 100,000 violations")
	}
	for _, tc := range classBoundCases() {
		t.Run(tc.name, func(t *testing.T) {
			res := runClassBoundChild(t, tc.name)
			if res.Killed != "" {
				t.Fatalf("child: %s", res.Killed)
			}
			t.Logf("kept %d of %d violations, holding %d KiB; remediation peak live heap %d MiB", res.Kept, res.Found, res.Retained>>10, res.Live>>20)
			if res.Found != classBoundItems {
				t.Errorf("found %d violations of %s, want %d", res.Found, ruleName(tc.rule), classBoundItems)
			}
			if res.Kept > classBoundKept {
				t.Errorf("kept %d violations of %s, want at most %d", res.Kept, ruleName(tc.rule), classBoundKept)
			}
			if res.Retained > classBoundRetained {
				t.Errorf("the kept violations hold %d KiB, want at most %d KiB", res.Retained>>10, classBoundRetained>>10)
			}
			if res.Live > classBoundLive {
				t.Errorf("remediation peak live heap %d MiB, want at most %d MiB", res.Live>>20, classBoundLive>>20)
			}
			if !slices.Contains(res.Fixed, tc.fixed) {
				t.Errorf("fixes %q, want %q among them", res.Fixed, tc.fixed)
			}
		})
	}
}

// runClassBoundChild runs one case in a child process of the test binary and
// returns what it measured, or what killed it.
func runClassBoundChild(t *testing.T, name string) classBoundResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRemediationKeepsWhatItsFixersReadChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), classBoundChildEnv+"="+name, "GOMEMLIMIT=1GiB", "GOMAXPROCS=2", "GOGC=10")
	out, err := cmd.CombinedOutput()
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if line, ok := strings.CutPrefix(sc.Text(), "CLASS-BOUND-RESULT "); ok {
			var res classBoundResult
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
	return classBoundResult{Killed: fmt.Sprintf("process (%v): %s", err, tail)}
}

// TestRemediationKeepsWhatItsFixersReadChild is the child of
// [TestRemediationKeepsWhatItsFixersRead]: it skips unless the parent names a
// case.
func TestRemediationKeepsWhatItsFixersReadChild(t *testing.T) {
	name := os.Getenv(classBoundChildEnv)
	if name == "" {
		t.Skip("run by TestRemediationKeepsWhatItsFixersRead")
	}
	i := slices.IndexFunc(classBoundCases(), func(c classBoundCase) bool { return c.name == name })
	if i < 0 {
		t.Fatalf("no case %q", name)
	}
	tc := classBoundCases()[i]
	go func() {
		s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for {
			metrics.Read(s)
			if s[0].Value.Uint64()-s[1].Value.Uint64() > 1536<<20 {
				fmt.Println(`CLASS-BOUND-RESULT {"killed":"resident past 1.5 GiB"}`)
				os.Exit(3)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	data := tc.build()
	var res classBoundResult
	res.Kept, res.Found, res.Retained = classBoundValidation(t, tc, data)
	doc, alloc := newTestDoc(t, data)
	var report *Report
	var err error
	res.Live = peakLive(func() {
		if tc.profile == string(models.PDFUA1) {
			report, err = RemediatePDFUA(context.Background(), doc, alloc, models.PDFUA1, Options{})
		} else {
			report, err = RemediatePDFA(context.Background(), doc, alloc, models.PDFAProfile(tc.profile), Options{})
		}
	})
	if err != nil {
		t.Fatalf("remediating: %v", err)
	}
	res.Fixed = report.Fixed
	line, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("encoding the result: %v", err)
	}
	fmt.Println("CLASS-BOUND-RESULT " + string(line))
}

// classBoundValidation validates data for a remediation to the profile of tc
// and returns how many violations of its rule the run keeps, how many it
// found, and the heap all the violations it returns hold: the heap with
// them, less the heap once they are dropped, each read after a collection.
func classBoundValidation(t *testing.T, tc classBoundCase, data []byte) (kept, found int, retained int64) {
	t.Helper()
	doc, _ := newTestDoc(t, data)
	ctx := validationFor(wholeStreams(context.Background()))
	var violations []error
	var err error
	if tc.profile == string(models.PDFUA1) {
		violations, err = compliance.ValidatePDFUA(ctx, doc, models.PDFUA1)
	} else {
		violations, err = compliance.ValidatePDFA(ctx, doc, models.PDFAProfile(tc.profile))
	}
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	for _, e := range violations {
		if v, ok := e.(compliance.Violation); ok && v.Rule == tc.rule {
			kept++
			found += 1 + v.Omitted
		}
	}
	held := heapAfterCollection()
	runtime.KeepAlive(violations)
	retained = held - heapAfterCollection()
	runtime.KeepAlive(doc)
	return kept, found, retained
}

// heapAfterCollection returns the bytes of the objects the heap holds after a
// collection.
func heapAfterCollection() int64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int64(ms.HeapAlloc) //nolint:gosec // G115: a heap size fits int64
}

// peakLive runs run after a collection and returns the peak live heap the
// runtime reports while it runs, read every millisecond.
func peakLive(run func()) int64 {
	runtime.GC()
	var peak atomic.Int64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			metrics.Read(s)
			if l := int64(s[0].Value.Uint64()); l > peak.Load() { //nolint:gosec // G115: a heap size fits int64
				peak.Store(l)
			}
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
	run()
	runtime.GC()
	close(stop)
	<-done
	return peak.Load()
}
