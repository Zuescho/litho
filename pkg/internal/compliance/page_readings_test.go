package compliance

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime/metrics"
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
	return partContent{ops: ops}
}

// TestPageReadings_HoldWithinTheBound pins that [pageReadings] counts no more
// than [maxPageReadingBytes] for the readings it keeps, reads a page again
// once its reading is dropped, hands a seed to the reading that parses it,
// and takes no seed past the bound.
func TestPageReadings_HoldWithinTheBound(t *testing.T) {
	t.Parallel()

	quarter := readingOf(int(maxPageReadingBytes / 4 / (operationBytes + 2*operandBytes)))
	size := readingBytes(quarter)
	if size > maxPageReadingBytes/4 || size < maxPageReadingBytes/5 {
		t.Fatalf("a reading of a quarter counts %d bytes, want about %d", size, maxPageReadingBytes/4)
	}

	var c pageReadings
	reads := make(map[string]int)
	read := func(key string) partContent {
		return c.reading(key, func([]byte) partContent {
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
	s.seed("a", data)
	s.seed("b", make([]byte, maxPageReadingBytes))
	var gotSeed []byte
	s.reading("a", func(seed []byte) partContent {
		gotSeed = seed
		return partContent{}
	})
	if !bytes.Equal(gotSeed, data) {
		t.Errorf("the reading of a seeded page got %q, want %q", gotSeed, data)
	}
	s.reading("b", func(seed []byte) partContent {
		if seed != nil {
			t.Error("a seed past the bound was kept")
		}
		return partContent{}
	})
	if s.held != 0 {
		t.Errorf("empty readings count %d bytes", s.held)
	}
}

// denseHeapBound bounds the live heap a validation of [densePagesPDF] reaches:
// the document, its bytes and the raw stream data its parser keeps, the
// readings [pageReadings] keeps within [maxPageReadingBytes], and the pages
// the check groups read at once, about 225 MiB. With every page's reading
// kept, the same validation reached 437 MiB at PDF/A-2b and 456 MiB at
// PDF/UA-1.
const denseHeapBound = 320 << 20

// densePages and densePageBytes size [densePagesPDF]: 36 MB of content.
const (
	densePages     = 108
	densePageBytes = 1 << 20 / 3
)

// densePagesPDF returns a document of densePages pages, each a content stream
// of its own of densePageBytes of short paths.
func densePagesPDF() []byte {
	var page strings.Builder
	for i := 0; page.Len() < densePageBytes; i++ {
		fmt.Fprintf(&page, "%d %d m %d %d l S\n", i%500, (i/500)%700, i%500+3, (i/500)%700+2)
	}
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	var kids strings.Builder
	for i := range densePages {
		n := len(objs) + 1
		fmt.Fprintf(&kids, "%d 0 R ", n)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R >>", n+1),
			defaultStream("", fmt.Sprintf("0 0 1 rg %d 10 50 50 re f\n", i)+page.String()))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), densePages)
	return cyclePDF(objs...)
}

// denseChildEnv names the profile [TestDensePagesHoldBoundedReadingsChild]
// validates [densePagesPDF] against.
const denseChildEnv = "LITHO_DENSE_PAGES_CHILD"

// denseResult is what [TestDensePagesHoldBoundedReadingsChild] measured.
type denseResult struct {
	Live   uint64 `json:"live"`
	Killed string `json:"killed,omitempty"`
}

// TestDensePagesHoldBoundedReadings pins that what a validation holds does not
// grow with its pages times their content: 108 pages of 341 KB of content each
// validate at PDF/A-2b and at PDF/UA-1 within [denseHeapBound] of live heap.
// Each runs in a child process under GOMEMLIMIT, which kills itself past 1.5
// GiB of resident memory and is killed past two minutes.
func TestDensePagesHoldBoundedReadings(t *testing.T) {
	if testing.Short() {
		t.Skip("validates 36 MB of page content twice")
	}
	for _, profile := range []string{string(models.PDFA2b), string(models.PDFUA1)} {
		t.Run(profile, func(t *testing.T) {
			res := runDenseChild(t, profile)
			if res.Killed != "" {
				t.Fatalf("child: %s", res.Killed)
			}
			t.Logf("peak live heap %d MiB", res.Live>>20)
			if res.Live > denseHeapBound {
				t.Errorf("validation reached %d MiB of live heap, want at most %d MiB", res.Live>>20, denseHeapBound>>20)
			}
		})
	}
}

// runDenseChild validates [densePagesPDF] against profile in a child process
// of the test binary and returns what it measured, or what killed it.
func runDenseChild(t *testing.T, profile string) denseResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDensePagesHoldBoundedReadingsChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), denseChildEnv+"="+profile, "GOMEMLIMIT=1GiB", "GOGC=10")
	out, err := cmd.CombinedOutput()
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if line, ok := strings.CutPrefix(sc.Text(), "DENSE-PAGES-RESULT "); ok {
			var res denseResult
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
	return denseResult{Killed: fmt.Sprintf("process (%v): %s", err, tail)}
}

// TestDensePagesHoldBoundedReadingsChild is the child of
// [TestDensePagesHoldBoundedReadings]: it skips unless the parent names a
// profile.
func TestDensePagesHoldBoundedReadingsChild(t *testing.T) {
	profile := os.Getenv(denseChildEnv)
	if profile == "" {
		t.Skip("run by TestDensePagesHoldBoundedReadings")
	}
	go func() {
		s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for {
			metrics.Read(s)
			if s[0].Value.Uint64()-s[1].Value.Uint64() > 1536<<20 {
				fmt.Println(`DENSE-PAGES-RESULT {"killed":"resident past 1.5 GiB"}`)
				os.Exit(3)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	data := densePagesPDF()
	var res denseResult
	res.Live = liveHeapPeak(func() { validateCounted(t, data, profile) })
	line, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("encoding the result: %v", err)
	}
	fmt.Println("DENSE-PAGES-RESULT " + string(line))
}
