package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// hostileListingCases are forms whose field tree repeats what the file holds
// once, so that listing them makes text many times the file's size: the
// document each builds, after a field "total" storing 9, and whether the
// listing passes the bound on its text and fails with ErrFormTooLarge or
// reports "total". Each runs in a child process of the harness of
// [TestFormFieldsCalculationsStayInTheirBudget].
var hostileListingCases = map[string]struct {
	build    func() []byte
	tooLarge bool
}{
	// Each kid's fully qualified name repeats its parent's name of 1 MiB:
	// two thousand kids made 2 GiB of names from a file of 1 MiB.
	"a long name over many kids": {func() []byte {
		var b strings.Builder
		b.WriteString("<< /T (" + strings.Repeat("n", 1<<20) + ") /Kids [")
		for i := range 2000 {
			fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) >>", i)
		}
		b.WriteString("] >>")
		return hostileFormPDF("", []string{hostileField(false, "total", "9", ""), b.String()})
	}, true},
	// Each named kid reports the twenty thousand options it inherits: five
	// thousand kids made about 4 GiB of options from a file of 200 KB.
	"inherited options over many named kids": {func() []byte {
		var b strings.Builder
		b.WriteString("<< /T (p) /FT /Ch /Opt [")
		for i := range 20000 {
			fmt.Fprintf(&b, "(o%05d) ", i)
		}
		b.WriteString("] /Kids [")
		for i := range 5000 {
			fmt.Fprintf(&b, "<< /T (k%d) >>", i)
		}
		b.WriteString("] >>")
		return hostileFormPDF("", []string{hostileField(false, "total", "9", ""), b.String()})
	}, true},
	// Twenty thousand fields name one calculate script of 60 KB, decoded
	// once: decoded for each field, it made 1.2 GB of scripts. Once, it fits.
	"a shared script over many fields": {func() []byte {
		var b strings.Builder
		b.WriteString("<< /T (p) /Kids [")
		for i := range 20000 {
			fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) /AA << /C 6 0 R >> >>", i)
		}
		b.WriteString("] >>")
		script := "//" + strings.Repeat("x", 60000)
		return hostileFormPDF("", []string{hostileField(false, "total", "9", ""), b.String()},
			"<< /S /JavaScript /JS 7 0 R >>",
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(script), script))
	}, false},
	// Sixty-four nested fields named 128 KiB each: the names on the path
	// held 260 MiB from a file of 8 MiB.
	"a deep chain of long names": {func() []byte {
		name := strings.Repeat("n", 128<<10)
		var b strings.Builder
		for range 64 {
			b.WriteString("<< /T (" + name + ") /Kids [")
		}
		b.WriteString("<< /FT /Tx /T (" + name + ") /V (1) >>")
		for range 64 {
			b.WriteString("] >>")
		}
		return hostileFormPDF("", []string{hostileField(false, "total", "9", ""), b.String()})
	}, true},
	// An XFA data tree 100 elements deep, each named 1,000 bytes, over 7,290
	// leaves: each leaf's dotted path repeats 100 KB, and 300 KB of packet
	// held 744 MiB of names.
	"XFA paths over many leaves": {func() []byte {
		var x strings.Builder
		x.WriteString("<xdp:xdp><xfa:datasets><xfa:data>")
		name := strings.Repeat("n", 1000)
		for range 100 {
			x.WriteString("<" + name + ">")
		}
		for i := range 7290 {
			fmt.Fprintf(&x, "<x%d>v</x%d>", i, i)
		}
		for range 100 {
			x.WriteString("</" + name + ">")
		}
		x.WriteString("</xfa:data></xfa:datasets></xdp:xdp>")
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		if _, err := w.Write([]byte(x.String())); err != nil {
			panic(err)
		}
		if err := w.Close(); err != nil {
			panic(err)
		}
		return hostileFormPDF("/XFA 5 0 R", []string{hostileField(false, "total", "9", "")},
			fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", z.Len(), z.String()))
	}, true},
}

// TestFormFieldsListHostileFormsWithinTheirBudget pins that listing a form
// whose field tree repeats what the file holds once costs what the godoc of
// FormFields promises: the text the walk makes stops at a sixteenth of
// MaxStreamBytes, so the call maps at most calculationMemoryBound and takes
// at most calculationWallBound. A form past the bound fails with
// ErrFormTooLarge, an invalid input, and no field; one within it reports its
// fields.
func TestFormFieldsListHostileFormsWithinTheirBudget(t *testing.T) {
	if os.Getenv(calculationChildEnv) != "" {
		t.Skip("child process")
	}
	// Not parallel: one child at a time keeps the run within a small
	// machine, as the hostile calculations do.

	for name, lc := range hostileListingCases {
		t.Run(name, func(t *testing.T) {
			if raceEnabled && !calculationRaceSample[name] {
				t.Skip("left out of the race detector's sample")
			}
			res := runCalculationChild(t, name)
			t.Logf("%s: returned=%v wall=%v value=%q fields=%d peak=%d MiB killed=%q err=%q",
				name, res.Returned, res.Wall, res.Value, res.Fields, res.PeakTotal>>20, res.Killed, res.Err)
			switch {
			case res.Killed != "":
				t.Fatalf("the child passed its %s guard", res.Killed)
			case !res.Returned:
				t.Fatalf("FormFields had not returned after %v", res.Wall)
			}
			if res.Wall > calculationWallBound() {
				t.Errorf("FormFields returned after %v, past %v", res.Wall, calculationWallBound())
			}
			if res.PeakTotal > calculationMemoryBound {
				t.Errorf("the process mapped %d MiB more while FormFields ran, past %d MiB", res.PeakTotal>>20, calculationMemoryBound>>20)
			}
			switch {
			case lc.tooLarge && (!res.TooLarge || res.Fields != 0):
				t.Errorf("FormFields = %d fields, %q; want none and ErrFormTooLarge, an invalid input", res.Fields, res.Err)
			case !lc.tooLarge && res.Err != "":
				t.Errorf("FormFields: %s", res.Err)
			case !lc.tooLarge && res.Value != "9":
				t.Errorf("total = %q, want 9", res.Value)
			}
		})
	}
}

// TestFormFieldsTextBoundMovesWithMaxStreamBytes pins that the bound on the
// text a listing makes is a sixteenth of MaxStreamBytes: a parent named 4 KiB
// over a thousand kids lists every kid under the default budget, and under a
// budget of 1 MiB, 64 KiB of names, both listings fail with ErrFormTooLarge,
// an invalid input, and return nothing.
func TestFormFieldsTextBoundMovesWithMaxStreamBytes(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString("<< /T (" + strings.Repeat("n", 4096) + ") /Kids [")
	for i := range 1000 {
		fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) >>", i)
	}
	b.WriteString("] >>")
	data := hostileFormPDF("", []string{hostileField(false, "total", "9", ""), b.String()})

	open := func(opts ...OpenOption) *Reader {
		t.Helper()
		r, err := Open(t.Context(), bytes.NewReader(data), int64(len(data)), opts...)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		return r
	}
	all, err := open().FormFields(t.Context())
	if err != nil || len(all) != 1001 {
		t.Fatalf("default budget: %d fields, %v; want 1001", len(all), err)
	}
	r := open(WithLimits(models.Limits{MaxStreamBytes: 1 << 20}))
	got, err := r.FormFields(t.Context())
	if !errors.Is(err, ErrFormTooLarge) || !IsInvalidInput(err) || got != nil {
		t.Errorf("FormFields under a budget of 1 MiB = %d fields, %v; want none and ErrFormTooLarge", len(got), err)
	}
	data2, err := r.FormData(t.Context())
	if !errors.Is(err, ErrFormTooLarge) || data2 != nil {
		t.Errorf("FormData under a budget of 1 MiB = %d values, %v; want none and ErrFormTooLarge", len(data2), err)
	}
}
