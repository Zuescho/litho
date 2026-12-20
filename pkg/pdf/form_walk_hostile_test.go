package pdf

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/models"
)

// formWalkPDF builds a one-page document from objects numbered from 4 on: the
// form lists the fields fields names, the page lists the annotations annots
// names, and the form's default appearance draws in Helvetica.
func formWalkPDF(fields, annots string, objs ...string) []byte {
	all := append([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields " + fields +
			" /DA (/Helv 10 Tf 0 g) /DR << /Font << /Helv << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >> >> >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots " + annots + " >>",
	}, objs...)
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offs := make([]int, len(all))
	for i, body := range all {
		offs[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(all)+1)
	for _, off := range offs {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(all)+1, xref)
	return buf.Bytes()
}

// formWalkSignature is a signature dictionary whose /ByteRange covers the
// first bytes of any file the shapes build.
const formWalkSignature = "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange [0 10 20 10] /Contents <00> >>"

// formWalkKids returns n terminal fields, each written as an object of its own
// numbered from first on and presented on the page as its widget, under the
// parent numbered parent: a text field named kI storing 1, or with sig a
// signed signature field whose /V is the object numbered sigRef. It returns
// the objects and the references to them.
func formWalkKids(first, parent, n int, sig bool, sigRef int) ([]string, string) {
	objs := make([]string, n)
	var refs strings.Builder
	refs.WriteString("[")
	for i := range n {
		value := "/FT /Tx /V (1)"
		if sig {
			value = fmt.Sprintf("/FT /Sig /V %d 0 R", sigRef)
		}
		objs[i] = fmt.Sprintf("<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /P 3 0 R /Parent %d 0 R /T (k%d) %s >>", parent, i, value)
		fmt.Fprintf(&refs, "%d 0 R ", first+i)
	}
	refs.WriteString("]")
	return objs, refs.String()
}

// formWalkShapes build forms whose field tree repeats what the file holds once,
// sized by n. Each runs in a child process ([TestFormWalkChild]).
var formWalkShapes = map[string]func(n int) []byte{
	// A parent named 100 KB over n kids on the page: each kid's fully
	// qualified name repeats it.
	"long name": func(n int) []byte {
		kids, refs := formWalkKids(5, 4, n, false, 0)
		parent := "<< /T (" + strings.Repeat("n", 100_000) + ") /Kids " + refs + " >>"
		return formWalkPDF("[4 0 R]", refs, append([]string{parent}, kids...)...)
	},
	// The same with signed signature fields, all signed by one dictionary.
	"long name, signed": func(n int) []byte {
		kids, refs := formWalkKids(6, 4, n, true, 5)
		parent := "<< /T (" + strings.Repeat("n", 100_000) + ") /Kids " + refs + " >>"
		return formWalkPDF("[4 0 R]", refs, append([]string{parent, formWalkSignature}, kids...)...)
	},
	// A parent named shortly over n signed signature fields on the page,
	// all signed by one dictionary whose /ByteRange covers the first
	// megabyte of a file that holds one.
	"many signed kids": func(n int) []byte {
		kids, refs := formWalkKids(6, 4, n, true, 5)
		parent := "<< /T (p) /Kids " + refs + " >>"
		sig := strings.Replace(formWalkSignature, "[0 10 20 10]", "[0 1000000 1000000 1000]", 1)
		return formWalkPDF("[4 0 R]", refs, append([]string{parent, sig}, kids...)...)
	},
	// The same, each field signed by a dictionary of its own whose /ByteRange
	// differs from the others' by its last number.
	"many distinct signatures": func(n int) []byte {
		kids, refs := formWalkKids(5, 4, n, false, 0)
		objs := []string{"<< /T (p) /Kids " + refs + " >>"}
		for i := range kids {
			sig := strings.Replace(formWalkSignature, "[0 10 20 10]", fmt.Sprintf("[0 1000000 1000000 %d]", 1+i), 1)
			kids[i] = strings.Replace(kids[i], "/FT /Tx /V (1)", "/FT /Sig /V "+sig, 1)
		}
		return formWalkPDF("[4 0 R]", refs, append(objs, kids...)...)
	},
	// Sixty-four nested fields named 16 KiB each over n kids on the page.
	"deep chain": func(n int) []byte {
		const depth = 64
		name := strings.Repeat("n", 16<<10)
		// The chain is objects 4 to 3+depth, each the parent of the next;
		// the widgets, numbered from 4+depth, are the kids of the last.
		kids, refs := formWalkKids(4+depth, 3+depth, n, false, 0)
		objs := make([]string, 0, depth+n)
		for i := range depth {
			parent := ""
			if i > 0 {
				parent = fmt.Sprintf("/Parent %d 0 R", 3+i)
			}
			kidRefs := fmt.Sprintf("[%d 0 R]", 5+i)
			if i == depth-1 {
				kidRefs = refs
			}
			objs = append(objs, fmt.Sprintf("<< /T (%s) %s /Kids %s >>", name, parent, kidRefs))
		}
		return formWalkPDF("[4 0 R]", refs, append(objs, kids...)...)
	},
	// Sixty-four nested fields named shortly, f0 to f63, over n kids on the
	// page: the kids lie at the deepest level the walks read.
	"nested names": func(n int) []byte {
		const depth = 64
		kids, refs := formWalkKids(4+depth, 3+depth, n, false, 0)
		objs := make([]string, 0, depth+n)
		for i := range depth {
			parent := ""
			if i > 0 {
				parent = fmt.Sprintf("/Parent %d 0 R", 3+i)
			}
			kidRefs := fmt.Sprintf("[%d 0 R]", 5+i)
			if i == depth-1 {
				kidRefs = refs
			}
			objs = append(objs, fmt.Sprintf("<< /T (f%d) %s /Kids %s >>", i, parent, kidRefs))
		}
		return formWalkPDF("[4 0 R]", refs, append(objs, kids...)...)
	},
	// Seventy nested fields over n signed signature fields that no page
	// shows: the signatures lie below the depth the walks read.
	"signed below the depth": func(n int) []byte {
		const depth = 70
		kids, refs := formWalkKids(5+depth, 3+depth, n, true, 4+depth)
		objs := make([]string, 0, depth+1+n)
		for i := range depth {
			parent := ""
			if i > 0 {
				parent = fmt.Sprintf("/Parent %d 0 R", 3+i)
			}
			kidRefs := fmt.Sprintf("[%d 0 R]", 5+i)
			if i == depth-1 {
				kidRefs = refs
			}
			objs = append(objs, fmt.Sprintf("<< /T (f%d) %s /Kids %s >>", i, parent, kidRefs))
		}
		objs = append(objs, formWalkSignature)
		return formWalkPDF("[4 0 R]", "[]", append(objs, kids...)...)
	},
	// n fields that each name one /Kids array, written as an object of its
	// own, of n unnamed widgets: whether a field is terminal is read from
	// that array, once a walk and not once a field.
	"shared kids array": func(n int) []byte {
		var fields, widgets strings.Builder
		fields.WriteString("[")
		widgets.WriteString("[")
		for i := range n {
			fmt.Fprintf(&fields, "%d 0 R ", 6+i)
			fmt.Fprintf(&widgets, "%d 0 R ", 6+n+i)
		}
		fields.WriteString("]")
		widgets.WriteString("]")
		objs := []string{"<< /T (p) /Kids " + fields.String() + " >>", widgets.String()}
		for i := range n {
			objs = append(objs, fmt.Sprintf("<< /T (f%d) /FT /Sig /Kids 5 0 R >>", i))
		}
		for range n {
			objs = append(objs, "<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] >>")
		}
		return formWalkPDF("[4 0 R]", "[]", objs...)
	},
	// A parent over n direct kids named shortly, none on the page.
	"many direct kids": func(n int) []byte {
		var b strings.Builder
		b.WriteString("<< /T (p) /Kids [")
		for i := range n {
			fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) >>", i)
		}
		b.WriteString("] >>")
		return formWalkPDF("[4 0 R]", "[]", b.String())
	},
	// A parent whose /Kids names one widget n times.
	"one kid named n times": func(n int) []byte {
		parent := "<< /T (p) /Kids " + repeatRef(n, "5 0 R") + " >>"
		kid := "<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /P 3 0 R /Parent 4 0 R /T (k) /FT /Tx /V (1) >>"
		return formWalkPDF("[4 0 R]", "[5 0 R]", parent, kid)
	},
	// n kids on the page whose partial name is one string object of 100 KB.
	"shared partial name": func(n int) []byte {
		kids, refs := formWalkKids(6, 4, n, false, 0)
		for i := range kids {
			kids[i] = strings.Replace(kids[i], fmt.Sprintf("/T (k%d)", i), "/T 5 0 R", 1)
		}
		parent := "<< /T (p) /Kids " + refs + " >>"
		return formWalkPDF("[4 0 R]", refs, append([]string{parent, "(" + strings.Repeat("n", 100_000) + ")"}, kids...)...)
	},
	// A field tree of n levels whose /Kids and /Parent lead back to the root,
	// and a widget on the page at its bottom.
	"cycles": func(n int) []byte {
		objs := make([]string, 0, n+1)
		for i := range n {
			parent := 4 + n - 1
			if i > 0 {
				parent = 3 + i
			}
			objs = append(objs, fmt.Sprintf("<< /T (f%d) /Parent %d 0 R /Kids [%d 0 R 4 0 R] >>", i, parent, 5+i))
		}
		objs = append(objs, fmt.Sprintf("<< /Type /Annot /Subtype /Widget /Rect [10 10 90 30] /P 3 0 R /Parent %d 0 R /T (k) /FT /Tx /V (1) >>", 3+n))
		return formWalkPDF("[4 0 R]", fmt.Sprintf("[%d 0 R]", 4+n), objs...)
	},
}

// formWalkCalls are the public calls that walk a form, each run on a shape.
var formWalkCalls = map[string]func(ctx context.Context, t *testing.T, r *Reader) error{
	"FlattenForm": func(ctx context.Context, _ *testing.T, r *Reader) error {
		w := NewWriter(r)
		defer w.Close()
		w.FlattenForm()
		return w.WriteTo(ctx, io.Discard, WithSignatureRemoval())
	},
	"SetFormField": func(ctx context.Context, _ *testing.T, r *Reader) error {
		w := NewWriter(r)
		defer w.Close()
		w.SetFormField("absent.field", "2")
		err := w.WriteTo(ctx, io.Discard)
		if err != nil && strings.Contains(err.Error(), "not found") {
			return nil
		}
		return err
	},
	// A name that begins with the long parent name of the shapes, so the
	// search descends below it.
	"SetFormField, long name": func(ctx context.Context, _ *testing.T, r *Reader) error {
		w := NewWriter(r)
		defer w.Close()
		w.SetFormField(strings.Repeat("n", 100_000)+".absent", "2")
		err := w.WriteTo(ctx, io.Discard)
		if err != nil && strings.Contains(err.Error(), "not found") {
			return nil
		}
		return err
	},
	// A name below f0 to f63 of the nested names that no kid holds, so the
	// search descends the whole chain and compares every kid at its bottom.
	"SetFormField, deepest": func(ctx context.Context, _ *testing.T, r *Reader) error {
		w := NewWriter(r)
		defer w.Close()
		parts := make([]string, 0, 65)
		for i := range 64 {
			parts = append(parts, fmt.Sprintf("f%d", i))
		}
		w.SetFormField(strings.Join(append(parts, "absent"), "."), "2")
		err := w.WriteTo(ctx, io.Discard)
		if errors.Is(err, ErrFormFieldNotFound) {
			return nil
		}
		return err
	},
	// The signature inventory a full rewrite reads, whatever it finds.
	"WriteTo, rewrite": func(ctx context.Context, _ *testing.T, r *Reader) error {
		w := NewWriter(r)
		defer w.Close()
		return w.WriteTo(ctx, io.Discard, WithFullRewrite())
	},
	"HasSignatures, any answer": func(ctx context.Context, _ *testing.T, r *Reader) error {
		_, err := r.HasSignatures(ctx)
		return err
	},
	"Sign": func(ctx context.Context, t *testing.T, r *Reader) error {
		w := NewWriter(r)
		defer w.Close()
		w.Sign(newCMSTestSigner(t))
		return w.WriteTo(ctx, io.Discard)
	},
	"ExtractSignatures": func(ctx context.Context, _ *testing.T, r *Reader) error {
		_, err := r.ExtractSignatures(ctx)
		return err
	},
	"VerifySignatures": func(ctx context.Context, _ *testing.T, r *Reader) error {
		_, err := r.VerifySignatures(ctx, nil)
		return err
	},
	"HasSignatures": func(ctx context.Context, _ *testing.T, r *Reader) error {
		has, err := r.HasSignatures(ctx)
		if err == nil && !has {
			return errors.New("HasSignatures found no signature")
		}
		return err
	},
	// A full rewrite that drops the signatures lists them whole, or fails
	// before it writes a byte.
	"DroppedSignatures": func(ctx context.Context, _ *testing.T, r *Reader) error {
		w := NewWriter(r)
		defer w.Close()
		w.FlattenForm()
		var out countingWriter
		if err := w.WriteTo(ctx, &out, WithSignatureRemoval()); err != nil {
			if out.n > 0 {
				return fmt.Errorf("%d bytes written before %w", out.n, err)
			}
			return err
		}
		if len(w.DroppedSignatures()) == 0 {
			return errors.New("DroppedSignatures lists no signature")
		}
		return nil
	},
	"FormFields": func(ctx context.Context, _ *testing.T, r *Reader) error {
		_, err := r.FormFields(ctx)
		return err
	},
	"ValidatePDFA": func(ctx context.Context, _ *testing.T, r *Reader) error {
		_, err := r.ValidatePDFA(ctx, models.PDFA2b)
		return err
	},
	"RemediatePDFA": func(ctx context.Context, _ *testing.T, r *Reader) error {
		w := NewWriter(r)
		defer w.Close()
		if _, err := w.RemediatePDFA(ctx, models.PDFA2b); err != nil {
			return err
		}
		return w.WriteTo(ctx, io.Discard, WithSignatureRemoval())
	},
	"ValidatePDFUA": func(ctx context.Context, _ *testing.T, r *Reader) error {
		_, err := r.ValidatePDFUA(ctx, models.PDFUA1)
		return err
	},
}

// countingWriter counts the bytes written to it.
type countingWriter struct{ n int }

func (w *countingWriter) Write(p []byte) (int, error) {
	w.n += len(p)
	return len(p), nil
}

// formWalkChildEnv names the case a child process runs: a call, a shape and
// its size, joined by "|".
const formWalkChildEnv = "LITHO_FORM_WALK_CASE"

// formWalkResult is what a child process measures of one call.
type formWalkResult struct {
	Returned bool          `json:"returned"`
	Wall     time.Duration `json:"wall"`
	Err      string        `json:"err"`
	// TooLarge is set when the call failed with ErrFormTooLarge, an error
	// IsInvalidInput reports.
	TooLarge bool `json:"too_large"`
	// Input is the size of the document.
	Input int `json:"input"`
	// Allocated is the heap the call allocated, and PeakTotal the most memory
	// the process mapped while it ran, every class counted, above what it
	// mapped before.
	Allocated uint64 `json:"allocated"`
	PeakTotal uint64 `json:"peak_total"`
	// PeakStacks is the most goroutine stack memory the process mapped while
	// the call ran, above what it mapped before.
	PeakStacks uint64 `json:"peak_stacks"`
	Killed     string `json:"killed,omitempty"`
}

// TestFormWalkChild runs one case of [TestFormWalksStayInTheirBudget] in a
// child process and prints what it measured. It does nothing in a plain test
// run.
func TestFormWalkChild(t *testing.T) {
	spec := os.Getenv(formWalkChildEnv)
	if spec == "" {
		t.Skip("runs as a child of TestFormWalksStayInTheirBudget")
	}
	parts := strings.Split(spec, "|")
	if len(parts) != 3 {
		t.Fatalf("case %q is not call|shape|size", spec)
	}
	call, shape := formWalkCalls[parts[0]], formWalkShapes[parts[1]]
	n, err := strconv.Atoi(parts[2])
	if call == nil || shape == nil || err != nil {
		t.Fatalf("no case %q", spec)
	}
	data := shape(n)

	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/gc/heap/allocs:bytes"}, {Name: "/memory/classes/heap/stacks:bytes"}}
	metrics.Read(samples)
	baseTotal, baseStacks := samples[0].Value.Uint64(), samples[2].Value.Uint64()
	var peakTotal, peakStacks atomic.Uint64
	emit := func(res formWalkResult) {
		res.PeakTotal, res.PeakStacks, res.Input = peakTotal.Load(), peakStacks.Load(), len(data)
		out, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("FORM-WALK-RESULT %s\n", out)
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
				emit(formWalkResult{Killed: "memory"})
			}
			time.Sleep(time.Millisecond)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	done := make(chan error, 1)
	start := time.Now()
	metrics.Read(samples)
	baseAllocs := samples[1].Value.Uint64()
	go func() {
		r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			done <- err
			return
		}
		defer r.Close()
		done <- call(ctx, t, r)
	}()
	select {
	case err := <-done:
		res := formWalkResult{Returned: true, Wall: time.Since(start)}
		metrics.Read(samples)
		res.Allocated = samples[1].Value.Uint64() - baseAllocs
		if err != nil {
			res.Err = err.Error()
			if len(res.Err) > 300 {
				res.Err = res.Err[:300]
			}
			res.TooLarge = errors.Is(err, ErrFormTooLarge) && IsInvalidInput(err)
		}
		emit(res)
	case <-time.After(55 * time.Second):
		emit(formWalkResult{Wall: time.Since(start), Killed: "time"})
	}
}

// runFormWalkChild runs the call on the shape of size n in a child process of
// the test binary and returns what it measured, or what killed it.
func runFormWalkChild(t *testing.T, call, shape string, n int) formWalkResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFormWalkChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%s|%s|%d", formWalkChildEnv, call, shape, n), "GOMEMLIMIT=1GiB", "GOMAXPROCS=2")
	out, err := cmd.CombinedOutput()
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if line, ok := strings.CutPrefix(sc.Text(), "FORM-WALK-RESULT "); ok {
			var res formWalkResult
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
	return formWalkResult{Killed: fmt.Sprintf("process (%v): %s", err, tail)}
}

// formWalkAllocationBound is the most heap a call on a hostile form may
// allocate: walking the trees of the cases below reads each field once, and
// builds names only for what the call returns, within a sixteenth of
// MaxStreamBytes.
const formWalkAllocationBound = 256 << 20

// hostileFormWalks are the calls that walked a form by building every field's
// fully qualified name, or by reading again at each field what its fields
// share, on the shapes that made them allocate gigabytes, hold a gigabyte or
// run for minutes: the call, the shape and its size, and whether the call
// lists the form or its signatures past the bound on their text, and so fails
// with ErrFormTooLarge. A call that lists nothing succeeds on the same shape.
var hostileFormWalks = []struct {
	call, shape string
	n           int
	tooLarge    bool
}{
	// Building every name: 18 GB at 81,000 kids; with each signed field's
	// name compared with the others, 13 s at 3,000 kids. The flattened write
	// drops signatures whose names pass the bound, so it fails, within the
	// budget, before writing.
	{"FlattenForm", "long name, signed", 9000, true},
	// Decoding the shared name at each kid: 3.9 GB.
	{"FlattenForm", "shared partial name", 9000, false},
	// Building each widget's name to compare it: 1.9 GB, 3.9 GB, 1.9 GB.
	{"SetFormField", "long name", 9000, false},
	{"SetFormField, long name", "long name", 9000, false},
	{"SetFormField", "deep chain", 900, false},
	// Keeping each widget's name: 971 MiB and 961 MiB held.
	{"Sign", "long name", 9000, false},
	{"Sign", "deep chain", 900, false},
	// Keeping each signature's name: 922 MiB held; reading the bytes a
	// shared signature covers at each field: 9.1 GB in 3.6 s.
	{"ExtractSignatures", "long name, signed", 9000, true},
	{"ExtractSignatures", "many signed kids", 9000, false},
	{"ExtractSignatures", "shared partial name", 9000, false},
	// Scanning the file for the signed revision at each field that holds
	// the one signature dictionary: 3 GB.
	{"ValidatePDFA", "many signed kids", 9000, false},
	// The listings past the bound on their text, and the calls beside them
	// that list nothing, on the same shapes.
	{"FormFields", "long name", 9000, true},
	{"FormFields", "deep chain", 900, true},
	{"VerifySignatures", "long name, signed", 9000, true},
	{"HasSignatures", "long name, signed", 9000, false},
	{"DroppedSignatures", "long name, signed", 9000, true},
	{"DroppedSignatures", "many signed kids", 9000, false},
	{"Sign", "long name, signed", 9000, false},
	{"ValidatePDFA", "long name, signed", 9000, false},
	// The search reads the depth the listing reads: the stack it takes down a
	// chain of 64 nested fields, alone and over a wide bottom level.
	{"SetFormField, deepest", "nested names", 1, false},
	{"SetFormField, deepest", "nested names", 9000, false},
	{"FormFields", "nested names", 1, false},
	{"FormFields", "nested names", 9000, false},
	// Signatures the walks cannot reach: no write drops them unseen, and
	// "no signature" is not answered; signing and validation read on.
	{"FlattenForm", "signed below the depth", 9000, true},
	{"DroppedSignatures", "signed below the depth", 9000, true},
	{"HasSignatures", "signed below the depth", 9000, true},
	{"Sign", "signed below the depth", 9000, false},
	{"ValidatePDFA", "signed below the depth", 9000, false},
	// Reading a shared /Kids array once a field: 3 s and 1.4 s at 6,000
	// fields, 16 s and over 30 s at 20,000.
	{"ExtractSignatures", "shared kids array", 9000, false},
	{"HasSignatures, any answer", "shared kids array", 9000, false},
	{"WriteTo, rewrite", "shared kids array", 9000, false},
}

// TestFormWalksStayInTheirBudget pins that the walks of a form that compare,
// keep or list fields' names cost what the file holds and not what its names
// repeat: each call on a hostile form takes at most calculationWallBound,
// maps at most calculationMemoryBound and allocates at most
// formWalkAllocationBound. Each runs in a child process under a wall-clock
// limit and a memory guard, so a walk that escapes fails the test and not the
// machine. A listing past its bounds fails with ErrFormTooLarge, and the calls
// that list nothing succeed on the same form.
func TestFormWalksStayInTheirBudget(t *testing.T) {
	if os.Getenv(formWalkChildEnv) != "" || os.Getenv(calculationChildEnv) != "" {
		t.Skip("child process")
	}
	// Not parallel: one child at a time keeps the run within a small
	// machine.

	for _, tc := range hostileFormWalks {
		t.Run(fmt.Sprintf("%s on %s of %d", tc.call, tc.shape, tc.n), func(t *testing.T) {
			// Under the race detector one validation runs: ValidatePDFA is
			// the one call here that starts goroutines, the detector reports
			// accesses from two, and each case is a child process of the
			// race-built test binary. The detector slows a walk several
			// times over, so the wall bound is held in the run without it,
			// as the allocation bound is.
			if raceEnabled && (tc.call != "ValidatePDFA" || tc.shape != "signed below the depth") {
				t.Skip("left out of the race detector's sample")
			}
			res := runFormWalkChild(t, tc.call, tc.shape, tc.n)
			t.Logf("input=%d KiB returned=%v wall=%v allocated=%d MiB peak=%d MiB stacks=%d KiB killed=%q err=%q",
				res.Input>>10, res.Returned, res.Wall, res.Allocated>>20, res.PeakTotal>>20, res.PeakStacks>>10, res.Killed, res.Err)
			switch {
			case res.Killed != "":
				t.Fatalf("the child passed its %s guard", res.Killed)
			case !res.Returned:
				t.Fatalf("%s had not returned after %v", tc.call, res.Wall)
			}
			switch {
			case tc.tooLarge && !res.TooLarge:
				t.Errorf("%s = %q, want ErrFormTooLarge, an invalid input", tc.call, res.Err)
			case !tc.tooLarge && res.Err != "":
				t.Errorf("%s: %s", tc.call, res.Err)
			}
			if !raceEnabled && res.Wall > calculationWallBound() {
				t.Errorf("%s returned after %v, past %v", tc.call, res.Wall, calculationWallBound())
			}
			if res.PeakTotal > calculationMemoryBound {
				t.Errorf("the process mapped %d MiB more while %s ran, past %d MiB", res.PeakTotal>>20, tc.call, calculationMemoryBound>>20)
			}
			if !raceEnabled && res.Allocated > formWalkAllocationBound {
				t.Errorf("%s allocated %d MiB, past %d MiB", tc.call, res.Allocated>>20, formWalkAllocationBound>>20)
			}
		})
	}
}
