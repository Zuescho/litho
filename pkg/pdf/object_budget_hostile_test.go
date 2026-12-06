package pdf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/metrics"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/models"
)

// objectBudgetPDF builds a document whose objects numbered from 1 are plain,
// those of packed stored in one FlateDecode object stream after them, and
// whose cross-reference section is a stream (ISO 32000-1, 7.5.7 and 7.5.8).
// Objects 1 to 3 are the catalog, with extra among its entries, the page tree,
// or pages when it is not empty, and one page; plain follow them.
func objectBudgetPDF(extra, pages string, plain, packed []string) []byte {
	if pages == "" {
		pages = "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"
	}
	objs := append([]string{
		"<< /Type /Catalog /Pages 2 0 R " + extra + " >>",
		pages,
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
	}, plain...)
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offs := make([]int, 0, len(objs)+2)
	for i, body := range objs {
		offs = append(offs, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	stmNum := len(objs) + len(packed) + 1
	if len(packed) > 0 {
		var header, body bytes.Buffer
		for i, p := range packed {
			fmt.Fprintf(&header, "%d %d ", len(objs)+1+i, body.Len())
			body.WriteString(p)
			body.WriteByte('\n')
		}
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(header.Bytes()) //nolint:errcheck // a bytes.Buffer does not fail
		zw.Write(body.Bytes())   //nolint:errcheck // a bytes.Buffer does not fail
		zw.Close()               //nolint:errcheck // a bytes.Buffer does not fail
		offs = append(offs, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n<< /Type /ObjStm /N %d /First %d /Filter /FlateDecode /Length %d >>\nstream\n", stmNum, len(packed), header.Len(), z.Len())
		buf.Write(z.Bytes())
		buf.WriteString("\nendstream\nendobj\n")
	}
	xrefNum := stmNum + 1
	if len(packed) == 0 {
		xrefNum = len(objs) + 1
	}
	xrefOff := buf.Len()
	var rows bytes.Buffer
	rows.Write([]byte{0, 0, 0, 0, 0xff, 0xff})
	row := func(kind byte, a uint32, b uint16) {
		rows.Write([]byte{kind, byte(a >> 24), byte(a >> 16), byte(a >> 8), byte(a), byte(b >> 8), byte(b)})
	}
	for i := range objs {
		row(1, uint32(offs[i]), 0) //nolint:gosec // fits uint32: the test files are far below 4 GB
	}
	for i := range packed {
		row(2, uint32(stmNum), uint16(i)) //nolint:gosec // fits: a few objects
	}
	if len(packed) > 0 {
		row(1, uint32(offs[len(objs)]), 0) //nolint:gosec // fits uint32: the test files are far below 4 GB
	}
	row(1, uint32(xrefOff), 0) //nolint:gosec // fits uint32: the test files are far below 4 GB
	fmt.Fprintf(&buf, "%d 0 obj\n<< /Type /XRef /Size %d /W [1 4 2] /Root 1 0 R /Length %d >>\nstream\n", xrefNum, xrefNum+1, rows.Len())
	buf.Write(rows.Bytes())
	fmt.Fprintf(&buf, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xrefOff)
	return buf.Bytes()
}

// directKids returns a form field over n direct kids, each a terminal text
// field.
func directKids(n int) string {
	var b strings.Builder
	b.WriteString("<< /T (p) /Kids [")
	for i := range n {
		fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) >>", i)
	}
	b.WriteString("] >>")
	return b.String()
}

// emptyEntries returns an array of n dictionaries of one entry holding an
// empty array: the syntax that holds the most parsed memory a byte, about 44
// bytes for each of its 8, 368 bytes a dictionary.
func emptyEntries(n int) string {
	return "[" + strings.Repeat("<</A[]>>", n) + "]"
}

// objectBudgetCase is one hostile document, the call run on it and what the
// call must answer.
type objectBudgetCase struct {
	build func() []byte
	opts  []OpenOption
	// call runs the call and sums up its result.
	call func(ctx context.Context, r *Reader) (string, error)
	// refused is true when the call must fail with ErrMalformedPDF, and
	// want, when the call succeeds, is the sum of its result.
	refused bool
	want    string
}

func formFieldsCall(ctx context.Context, r *Reader) (string, error) {
	fields, err := r.FormFields(ctx)
	return fmt.Sprintf("%d fields", len(fields)), err
}

func validateCall(ctx context.Context, r *Reader) (string, error) {
	_, err := r.ValidatePDFA(ctx, models.PDFA2b)
	return "validated", err
}

// objectBudgetLimits lowers the stream budget to 64 MiB, which brings the
// bound on what one object's parse holds to its floor of 16 MiB and the
// object cache's to 64 MiB, so that the cases fill them quickly.
var objectBudgetLimits = []OpenOption{WithLimits(models.Limits{MaxStreamBytes: 64 << 20})}

// objectBudgetCases are the documents that held hundreds of megabytes or
// gigabytes for how one object, or the set of cached ones, is written.
var objectBudgetCases = map[string]objectBudgetCase{
	// One field of a million direct kids, a 33 MB file holding 406 MiB
	// parsed, past the bound on one object: the listing skips it as a
	// damaged field.
	"million direct kids, FormFields": {
		build: func() []byte {
			return objectBudgetPDF("/AcroForm << /Fields [4 0 R] >>", "", []string{directKids(1_000_000)}, nil)
		},
		call: formFieldsCall,
		want: "0 fields",
	},
	// The same object inside an object stream of a 2.3 MB file, decoded to
	// 33 MB.
	"million direct kids in an object stream, FormFields": {
		build: func() []byte {
			return objectBudgetPDF("/AcroForm << /Fields [4 0 R] >>", "", nil, []string{directKids(1_000_000)})
		},
		call: formFieldsCall,
		want: "0 fields",
	},
	// A page tree root of a million direct kids, a 41 MB file: no page tree
	// is reachable.
	"million direct pages, PageCount": {
		build: func() []byte {
			var b strings.Builder
			b.WriteString("<< /Type /Pages /Count 1000000 /Kids [")
			for range 1_000_000 {
				b.WriteString("<< /Type /Page /MediaBox [0 0 200 200] >>")
			}
			b.WriteString("] >>")
			return objectBudgetPDF("", b.String(), nil, nil)
		},
		call: func(ctx context.Context, r *Reader) (string, error) {
			n, err := r.PageCount(ctx)
			return fmt.Sprintf("%d pages", n), err
		},
		refused: true,
	},
	// Forty objects just under the 16 MiB bound, each holding 14.7 MB
	// parsed, in one object stream of a small file: a validation resolves
	// every object, and the cache kept each, 590 MB of them.
	"many large objects, ValidatePDFA": {
		build: func() []byte {
			packed := make([]string, 40)
			for i := range packed {
				packed[i] = emptyEntries(40_000)
			}
			return objectBudgetPDF("", "", nil, packed)
		},
		opts: objectBudgetLimits,
		call: validateCall,
		want: "validated",
	},
	// Arrays nested at the parser's depth bound, and one level past it.
	"nested arrays, ValidatePDFA": {
		build: func() []byte {
			deep := strings.Repeat("[", 9_999) + strings.Repeat("]", 9_999)
			past := strings.Repeat("[", 10_001) + strings.Repeat("]", 10_001)
			return objectBudgetPDF("/Deep 4 0 R /Past 5 0 R", "", []string{deep, past}, nil)
		},
		call: validateCall,
		want: "validated",
	},
}

// objectBudgetChildEnv names the case of objectBudgetCases a child process
// runs.
const objectBudgetChildEnv = "LITHO_OBJECT_BUDGET_CASE"

// objectBudgetResult is what a child process measures of one case.
type objectBudgetResult struct {
	Returned bool          `json:"returned"`
	Wall     time.Duration `json:"wall"`
	Err      string        `json:"err"`
	Refused  bool          `json:"refused"`
	Summary  string        `json:"summary"`
	Input    int           `json:"input"`
	// PeakTotal is the most memory the process mapped while the call ran,
	// every class counted, above what it mapped before.
	PeakTotal uint64 `json:"peak_total"`
	Killed    string `json:"killed,omitempty"`
}

// TestObjectBudgetChild runs one case of [TestHostileObjectsStayInTheirBudget]
// in a child process and prints what it measured. It does nothing in a plain
// test run.
func TestObjectBudgetChild(t *testing.T) {
	name := os.Getenv(objectBudgetChildEnv)
	if name == "" {
		t.Skip("runs as a child of TestHostileObjectsStayInTheirBudget")
	}
	tc, ok := objectBudgetCases[name]
	if !ok {
		t.Fatalf("no case %q", name)
	}
	data := tc.build()

	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}}
	metrics.Read(s)
	base := s[0].Value.Uint64()
	var peak atomic.Uint64
	emit := func(res objectBudgetResult) {
		res.PeakTotal, res.Input = peak.Load(), len(data)
		out, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("OBJECT-BUDGET-RESULT %s\n", out)
		os.Exit(0)
	}
	go func() {
		s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}}
		for {
			metrics.Read(s)
			total := s[0].Value.Uint64()
			if total > base && total-base > peak.Load() {
				peak.Store(total - base)
			}
			if total > calculationChildMemory {
				emit(objectBudgetResult{Killed: "memory"})
			}
			time.Sleep(time.Millisecond)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	done := make(chan error, 1)
	var sum atomic.Pointer[string]
	none := ""
	sum.Store(&none)
	start := time.Now()
	go func() {
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), tc.opts...)
		if err != nil {
			done <- err
			return
		}
		defer r.Close()
		summary, err := tc.call(ctx, r)
		sum.Store(&summary)
		done <- err
	}()
	select {
	case err := <-done:
		res := objectBudgetResult{Returned: true, Wall: time.Since(start), Summary: *sum.Load()}
		if err != nil {
			res.Err = err.Error()
			if len(res.Err) > 300 {
				res.Err = res.Err[:300]
			}
			res.Refused = errors.Is(err, ErrMalformedPDF)
		}
		emit(res)
	case <-time.After(55 * time.Second):
		emit(objectBudgetResult{Wall: time.Since(start), Killed: "time"})
	}
}

// runObjectBudgetChild runs the case in a child process of the test binary
// and returns what it measured, or what killed it.
func runObjectBudgetChild(t *testing.T, name string) objectBudgetResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestObjectBudgetChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), objectBudgetChildEnv+"="+name, "GOMEMLIMIT=1GiB", "GOMAXPROCS=2")
	out, err := cmd.CombinedOutput()
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if line, ok := strings.CutPrefix(sc.Text(), "OBJECT-BUDGET-RESULT "); ok {
			var res objectBudgetResult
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
	return objectBudgetResult{Killed: fmt.Sprintf("process (%v): %s", err, tail)}
}

// objectBudgetMemoryBound is the most memory a case may map above what the
// process mapped before it: the bound on what the object cache holds, 64 MiB
// in the case that fills it, and one object at the 16 MiB bound being parsed
// beside it, with room for the file, its object stream and the validation.
const objectBudgetMemoryBound = 320 << 20

// TestHostileObjectsStayInTheirBudget pins that a document costs what one
// object's parse may hold and what the object cache may keep, not what one
// object or the set of cached objects is written to make: an object past
// [limits.MaxObjectBytes] reads as damaged, and the cache keeps what
// its objects hold within [limits.MaxObjectCacheBytes]. Each case runs in a
// child process under a wall-clock limit and a memory guard, so a case that
// escapes fails the test and not the machine.
func TestHostileObjectsStayInTheirBudget(t *testing.T) {
	if os.Getenv(objectBudgetChildEnv) != "" {
		t.Skip("child process")
	}
	// Not parallel: one child at a time keeps the run within a small
	// machine.
	names := make([]string, 0, len(objectBudgetCases))
	for name := range objectBudgetCases {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			res := runObjectBudgetChild(t, name)
			t.Logf("input=%d KiB returned=%v wall=%v peak=%d MiB killed=%q result=%q err=%q",
				res.Input>>10, res.Returned, res.Wall, res.PeakTotal>>20, res.Killed, res.Summary, res.Err)
			switch {
			case res.Killed != "":
				t.Fatalf("the child passed its %s guard", res.Killed)
			case !res.Returned:
				t.Fatalf("the call had not returned after %v", res.Wall)
			}
			tc := objectBudgetCases[name]
			switch {
			case tc.refused && !res.Refused:
				t.Errorf("the call returned %q, %q; want ErrMalformedPDF", res.Summary, res.Err)
			case !tc.refused && res.Err != "":
				t.Errorf("the call failed: %s", res.Err)
			case !tc.refused && res.Summary != tc.want:
				t.Errorf("the call returned %q, want %q", res.Summary, tc.want)
			}
			if res.PeakTotal > objectBudgetMemoryBound {
				t.Errorf("the process mapped %d MiB more while the call ran, past %d MiB", res.PeakTotal>>20, objectBudgetMemoryBound>>20)
			}
		})
	}
}
