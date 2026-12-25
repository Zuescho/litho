package compliance

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime/metrics"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/models"
)

// readingOf returns a reading of n operations of two operands each.
func readingOf(n int) partContent {
	ops := make([]content.Operation, n)
	operands := []ast.PdfObject{ast.PdfInt(0), ast.PdfInt(0)}
	for i := range ops {
		ops[i] = content.Operation{Operator: "m", Operands: operands}
	}
	r := partContent{ops: ops}
	r.kept = readingBytes(r)
	return r
}

// TestPageReadings_HoldWithinTheBound pins that [pageReadings] counts no more
// than [maxPageReadingBytes] for the readings it keeps, reads a page again
// once its reading is dropped, hands a seed to the reading that parses it,
// and takes no seed past the bound.
func TestPageReadings_HoldWithinTheBound(t *testing.T) {
	t.Parallel()

	quarter := readingOf(int(maxPageReadingBytes / 4 / readingBytes(readingOf(1))))
	size := quarter.kept
	if size > maxPageReadingBytes/4 || size < maxPageReadingBytes/5 {
		t.Fatalf("a reading of a quarter counts %d bytes, want about %d", size, maxPageReadingBytes/4)
	}

	var c pageReadings
	reads := make(map[string]int)
	read := func(key string) partContent {
		return c.reading(t.Context(), key, func([]byte) partContent {
			reads[key]++
			return quarter
		})
	}
	for i := range 12 {
		read(fmt.Sprint(i))
		if c.held > maxPageReadingBytes {
			t.Fatalf("after %d readings the cache counts %d bytes, past %d", i+1, c.held, maxPageReadingBytes)
		}
	}
	if c.order.Len() > 4 {
		t.Errorf("the cache keeps %d readings of a quarter of its bound", c.order.Len())
	}
	read("11")
	if reads["11"] != 1 {
		t.Errorf("a kept reading was read %d times", reads["11"])
	}
	read("0")
	if reads["0"] != 2 {
		t.Errorf("a dropped reading was read %d times, want 2", reads["0"])
	}

	var s pageReadings
	data := []byte("0 0 m 1 1 l S\n")
	s.seed(t.Context(), "a", data)
	s.seed(t.Context(), "b", make([]byte, maxPageReadingBytes))
	var gotSeed []byte
	s.reading(t.Context(), "a", func(seed []byte) partContent {
		gotSeed = seed
		return partContent{}
	})
	if !bytes.Equal(gotSeed, data) {
		t.Errorf("the reading of a seeded page got %q, want %q", gotSeed, data)
	}
	s.reading(t.Context(), "b", func(seed []byte) partContent {
		if seed != nil {
			t.Error("a seed past the bound was kept")
		}
		return partContent{}
	})
	if s.held != 0 {
		t.Errorf("empty readings count %d bytes", s.held)
	}
}

// boundedReadingsCase is a document whose pages, every one kept, would hold
// far more than [maxPageReadingBytes], and the live heap its validation must
// stay under: the document and the raw stream data its parser keeps, the
// readings [pageReadings] keeps, and the pages the check groups read at once.
type boundedReadingsCase struct {
	name    string
	profile string
	pages   int
	page    func(i int) string
	bound   uint64
}

// densePage is about 341 KB of short paths.
func densePage(i int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "0 0 1 rg %d 10 50 50 re f\n", i)
	for k := 0; b.Len() < 1<<20/3; k++ {
		fmt.Fprintf(&b, "%d %d m %d %d l S\n", k%500, (k/500)%700, k%500+3, (k/500)%700+2)
	}
	return b.String()
}

// longStringsPage is four Tj, each over a literal string of 1 MB.
func longStringsPage(i int) string {
	var b strings.Builder
	b.WriteString("BT /F1 12 Tf ")
	for k := range 4 {
		fmt.Fprintf(&b, "(%d-%d-%s) Tj ", i, k, strings.Repeat("a", 1<<20))
	}
	b.WriteString("ET")
	return b.String()
}

// stringArrayPage is one TJ over an array of 1 MB of short distinct strings.
func stringArrayPage(i int) string {
	var b strings.Builder
	b.WriteString("BT /F1 12 Tf [")
	for k := 0; b.Len() < 1<<20; k++ {
		fmt.Fprintf(&b, "(%x) -1 ", k*7919+i)
	}
	b.WriteString("] TJ ET")
	return b.String()
}

// boundedReadingsCases are the documents [TestPagesHoldBoundedReadings]
// validates, with the live heap each reached bounded, with every page's
// reading kept, and with only the operation headers and operand slots
// counted.
func boundedReadingsCases() []boundedReadingsCase {
	return []boundedReadingsCase{
		// Every reading kept: 519 MiB at PDF/A-2b and 533 MiB at PDF/UA-1;
		// bounded: 213 and 220 MiB.
		{"dense paths", string(models.PDFA2b), 144, densePage, 384 << 20},
		{"dense paths", string(models.PDFUA1), 144, densePage, 384 << 20},
		// Headers and slots alone counted: 498 MiB, every page kept; counted
		// in full: 214 MiB.
		{"long strings", string(models.PDFA2b), 120, longStringsPage, 384 << 20},
		// Headers and slots alone counted: 648 MiB; counted in full: 286 MiB.
		{"string arrays", string(models.PDFA2b), 120, stringArrayPage, 384 << 20},
	}
}

// boundedReadingsPDF returns the document of c: c.pages pages, each a
// FlateDecode content stream of its own.
func boundedReadingsPDF(c boundedReadingsCase) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	var kids strings.Builder
	for i := range c.pages {
		n := len(objs) + 1
		fmt.Fprintf(&kids, "%d 0 R ", n)
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		_, _ = w.Write([]byte(c.page(i))) // A bytes.Buffer takes every write.
		_ = w.Close()                     // A bytes.Buffer takes every write.
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R >>", n+1),
			fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", z.Len(), z.String()))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), c.pages)
	return cyclePDF(objs...)
}

// boundedChildEnv names the case [TestPagesHoldBoundedReadingsChild] runs,
// by its index in [boundedReadingsCases].
const boundedChildEnv = "LITHO_BOUNDED_READINGS_CHILD"

// boundedResult is what [TestPagesHoldBoundedReadingsChild] measured.
type boundedResult struct {
	Live   uint64 `json:"live"`
	Killed string `json:"killed,omitempty"`
}

// TestPagesHoldBoundedReadings pins that what a validation holds does not grow
// with its pages times what their readings hold: dense pages of paths, pages
// of a few operations over megabytes of strings, and pages of one array of
// many strings validate within each case's bound of live heap. Each case runs
// in a child process under GOMEMLIMIT, which kills itself past 1.5 GiB of
// resident memory and is killed past two minutes.
func TestPagesHoldBoundedReadings(t *testing.T) {
	if testing.Short() {
		t.Skip("validates over 100 MB of page content a case")
	}
	if raceEnabled {
		t.Skip("measures memory, not races: under the race detector a case takes minutes")
	}
	for i, c := range boundedReadingsCases() {
		t.Run(c.name+" "+c.profile, func(t *testing.T) {
			res := runBoundedChild(t, i)
			if res.Killed != "" {
				t.Fatalf("child: %s", res.Killed)
			}
			t.Logf("peak live heap %d MiB", res.Live>>20)
			if res.Live > c.bound {
				t.Errorf("validation reached %d MiB of live heap, want at most %d MiB", res.Live>>20, c.bound>>20)
			}
		})
	}
}

// runBoundedChild runs case i of [boundedReadingsCases] in a child process of
// the test binary and returns what it measured, or what killed it.
func runBoundedChild(t *testing.T, i int) boundedResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPagesHoldBoundedReadingsChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), boundedChildEnv+"="+strconv.Itoa(i), "GOMEMLIMIT=1GiB", "GOGC=10")
	out, err := cmd.CombinedOutput()
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if line, ok := strings.CutPrefix(sc.Text(), "BOUNDED-READINGS-RESULT "); ok {
			var res boundedResult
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
	return boundedResult{Killed: fmt.Sprintf("process (%v): %s", err, tail)}
}

// TestPagesHoldBoundedReadingsChild is the child of
// [TestPagesHoldBoundedReadings]: it skips unless the parent names a case.
func TestPagesHoldBoundedReadingsChild(t *testing.T) {
	name := os.Getenv(boundedChildEnv)
	if name == "" {
		t.Skip("run by TestPagesHoldBoundedReadings")
	}
	i, err := strconv.Atoi(name)
	cases := boundedReadingsCases()
	if err != nil || i < 0 || i >= len(cases) {
		t.Fatalf("no case %q", name)
	}
	go func() {
		s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for {
			metrics.Read(s)
			if s[0].Value.Uint64()-s[1].Value.Uint64() > 1536<<20 {
				fmt.Println(`BOUNDED-READINGS-RESULT {"killed":"resident past 1.5 GiB"}`)
				os.Exit(3)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	data := boundedReadingsPDF(cases[i])
	var res boundedResult
	res.Live = liveHeapPeak(func() { validateCounted(t, data, cases[i].profile) })
	line, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("encoding the result: %v", err)
	}
	fmt.Println("BOUNDED-READINGS-RESULT " + string(line))
}
