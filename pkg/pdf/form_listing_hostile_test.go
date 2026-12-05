package pdf

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// hostileListingCases are forms whose field tree repeats what the file holds
// once, so that listing them makes text many times the file's size: the
// document each builds, after a field "total" storing 9 that FormFields must
// still report. Each runs in a child process of the harness of
// [TestFormFieldsCalculationsStayInTheirBudget].
var hostileListingCases = map[string]func() []byte{
	// Each kid's fully qualified name repeats its parent's name of 1 MiB:
	// two thousand kids made 2 GiB of names from a file of 1 MiB.
	"a long name over many kids": func() []byte {
		var b strings.Builder
		b.WriteString("<< /T (" + strings.Repeat("n", 1<<20) + ") /Kids [")
		for i := range 2000 {
			fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) >>", i)
		}
		b.WriteString("] >>")
		return hostileFormPDF("", []string{hostileField(false, "total", "9", ""), b.String()})
	},
	// Each named kid reports the twenty thousand options it inherits: five
	// thousand kids made about 4 GiB of options from a file of 200 KB.
	"inherited options over many named kids": func() []byte {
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
	},
	// Twenty thousand fields name one calculate script of 60 KB, decoded
	// once: decoded for each field, it made 1.2 GB of scripts.
	"a shared script over many fields": func() []byte {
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
	},
	// Sixty-four nested fields named 128 KiB each: the names on the path
	// held 260 MiB from a file of 8 MiB.
	"a deep chain of long names": func() []byte {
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
	},
}

// TestFormFieldsListHostileFormsWithinTheirBudget pins that listing a form
// whose field tree repeats what the file holds once costs what the godoc of
// FormFields promises: the text the walk makes stops at a sixteenth of
// MaxStreamBytes, so the call maps at most calculationMemoryBound and takes
// at most calculationWallBound, and the fields before the bound are
// reported.
func TestFormFieldsListHostileFormsWithinTheirBudget(t *testing.T) {
	if os.Getenv(calculationChildEnv) != "" {
		t.Skip("child process")
	}
	// Not parallel: one child at a time keeps the run within a small
	// machine, as the hostile calculations do.

	for name := range hostileListingCases {
		t.Run(name, func(t *testing.T) {
			res := runCalculationChild(t, name)
			t.Logf("%s: returned=%v wall=%v value=%q peak=%d MiB killed=%q err=%q",
				name, res.Returned, res.Wall, res.Value, res.PeakTotal>>20, res.Killed, res.Err)
			switch {
			case res.Killed != "":
				t.Fatalf("the child passed its %s guard", res.Killed)
			case !res.Returned:
				t.Fatalf("FormFields had not returned after %v", res.Wall)
			}
			if res.Wall > calculationWallBound {
				t.Errorf("FormFields returned after %v, past %v", res.Wall, calculationWallBound)
			}
			if res.PeakTotal > calculationMemoryBound {
				t.Errorf("the process mapped %d MiB more while FormFields ran, past %d MiB", res.PeakTotal>>20, calculationMemoryBound>>20)
			}
			if res.Err != "" {
				t.Errorf("FormFields: %s", res.Err)
			}
			if res.Value != "9" {
				t.Errorf("total = %q, want 9", res.Value)
			}
		})
	}
}

// TestFormFieldsTextBoundMovesWithMaxStreamBytes pins that the bound on the
// text a listing makes is a sixteenth of MaxStreamBytes: a parent named 4 KiB
// over a thousand kids lists every kid under the default budget, and under a
// budget of 1 MiB stops at 64 KiB of names, after the field before it and in
// the order of the full listing.
func TestFormFieldsTextBoundMovesWithMaxStreamBytes(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString("<< /T (" + strings.Repeat("n", 4096) + ") /Kids [")
	for i := range 1000 {
		fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) >>", i)
	}
	b.WriteString("] >>")
	data := hostileFormPDF("", []string{hostileField(false, "total", "9", ""), b.String()})

	list := func(opts ...OpenOption) []models.FormField {
		t.Helper()
		r, err := Open(t.Context(), bytes.NewReader(data), int64(len(data)), opts...)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		fields, err := r.FormFields(t.Context())
		if err != nil {
			t.Fatalf("FormFields: %v", err)
		}
		return fields
	}
	all := list()
	if len(all) != 1001 {
		t.Fatalf("default budget: %d fields, want 1001", len(all))
	}
	got := list(WithLimits(models.Limits{MaxStreamBytes: 1 << 20}))
	if len(got) < 2 || len(got) >= len(all) {
		t.Fatalf("a budget of 1 MiB: %d fields, want the field total, some kids, and fewer than %d", len(got), len(all))
	}
	names := 0
	for i, f := range got {
		if f.Name != all[i].Name || f.Value != all[i].Value {
			t.Fatalf("field %d = %q %q, want %q %q", i, f.Name, f.Value, all[i].Name, all[i].Value)
		}
		names += len(f.Name)
	}
	if names > 1<<20/16 {
		t.Errorf("the listing holds %d bytes of names, past a sixteenth of the budget", names)
	}
}
