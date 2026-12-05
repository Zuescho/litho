package annotation

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// formTextDoc builds a one-page document whose interactive form lists the
// field parent, object 4, and holds the objects extra after it, read under a
// stream budget of streamBudget bytes, the default for 0.
func formTextDoc(t *testing.T, streamBudget int64, parent string, extra ...string) (context.Context, *document.Document) {
	t.Helper()

	objs := append([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
		parent,
	}, extra...)
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	data := buf.Bytes()
	ctx := context.Background()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil,
		document.WithLimits(models.Limits{MaxStreamBytes: streamBudget}))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return ctx, doc
}

// formTextBudget is the stream budget the tests below read their documents
// under: a text bound of 64 KiB.
const formTextBudget = 1 << 20

// TestFormTextBudgetBoundsWhatTheTreeRepeats pins that the text a listing of
// the form makes is bounded by limits.MaxFormTextBytes, where the field tree
// repeats what the file holds once: a parent's long name in each of its kids'
// names, an inherited option list in each named kid. The listing stops at
// the bound and reports the fields before it whole, a prefix of what an
// unbounded walk lists; under the default budget the same form lists every
// field.
func TestFormTextBudgetBoundsWhatTheTreeRepeats(t *testing.T) {
	t.Parallel()

	kids := func(n int, kid string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, kid, i)
		}
		return b.String()
	}
	opts := kids(200, "(option%d) ")
	cases := map[string]struct {
		parent string
		n      int
	}{
		"a long name over many kids": {
			"<< /T (" + strings.Repeat("n", 4096) + ") /Kids [" + kids(1000, "<< /FT /Tx /T (k%d) /V (1) >>") + "] >>", 1000,
		},
		"inherited options over many named kids": {
			"<< /T (p) /FT /Ch /Opt [" + opts + "] /Kids [" + kids(1000, "<< /T (k%d) >>") + "] >>", 1000,
		},
	}
	bound := limits.MaxFormTextBytes(models.Limits{MaxStreamBytes: formTextBudget})
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, doc := formTextDoc(t, 0, tc.parent)
			all, err := ExtractFormFields(ctx, doc)
			if err != nil {
				t.Fatalf("ExtractFormFields, default budget: %v", err)
			}
			if len(all) != tc.n {
				t.Fatalf("default budget: %d fields, want %d", len(all), tc.n)
			}

			ctx, doc = formTextDoc(t, formTextBudget, tc.parent)
			got, err := ExtractFormFields(ctx, doc)
			if err != nil {
				t.Fatalf("ExtractFormFields: %v", err)
			}
			if len(got) == 0 || len(got) >= tc.n {
				t.Fatalf("%d fields under a text bound of %d bytes, want some and fewer than %d", len(got), bound, tc.n)
			}
			text := int64(0)
			for i, f := range got {
				if f.Name != all[i].Name || len(f.Options) != len(all[i].Options) {
					t.Fatalf("field %d = %q with %d options, want %q with %d", i, f.Name, len(f.Options), all[i].Name, len(all[i].Options))
				}
				text += int64(len(f.Name))
				for _, o := range f.Options {
					text += int64(len(o.Value))
				}
			}
			if text > bound {
				t.Errorf("the listing holds %d bytes of names and options, past the bound of %d", text, bound)
			}
		})
	}
}

// TestFormTextBudgetCountsASharedScriptOnce pins that a calculate script
// written as an object of its own is decoded and counted once, however many
// fields name it: counted per field, 500 fields sharing a script of 4 KiB
// would pass a text bound of 64 KiB, and the listing would stop.
func TestFormTextBudgetCountsASharedScriptOnce(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString("<< /T (p) /Kids [")
	for i := range 500 {
		fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) /AA << /C 5 0 R >> >>", i)
	}
	b.WriteString("] >>")
	script := "//" + strings.Repeat("x", 4094)
	ctx, doc := formTextDoc(t, formTextBudget, b.String(),
		"<< /S /JavaScript /JS 6 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(script), script))

	fields, err := ExtractFormFields(ctx, doc)
	if err != nil {
		t.Fatalf("ExtractFormFields: %v", err)
	}
	if len(fields) != 500 {
		t.Fatalf("%d fields, want 500", len(fields))
	}
	for _, f := range fields {
		if f.Value != "1" {
			t.Fatalf("field %q = %q, want 1", f.Name, f.Value)
		}
	}
}

// TestManyStatesCostTheirSum pins that a check box whose widgets show many
// appearance states, and whose /Opt names many export values, is described
// in time that grows with the states and the values, not with their product:
// 150 widgets of a thousand states each, and 60,000 export values over as
// many states, take seconds each when every state is compared with every
// other, and milliseconds here.
func TestManyStatesCostTheirSum(t *testing.T) {
	t.Parallel()

	var states strings.Builder
	states.WriteString("<< /T (p) /FT /Btn /Kids [")
	for i := range 150 {
		states.WriteString("<< /Subtype /Widget /Rect [0 0 1 1] /AP << /N << ")
		for j := range 1000 {
			fmt.Fprintf(&states, "/s%d_%d 0 ", i, j)
		}
		states.WriteString(">> >> >>")
	}
	states.WriteString("] >>")

	var opts strings.Builder
	opts.WriteString("<< /T (p) /FT /Btn /Opt [")
	for j := range 60000 {
		fmt.Fprintf(&opts, "(e%d) ", j)
	}
	opts.WriteString("] /Kids [")
	for i := range 10 {
		opts.WriteString("<< /Subtype /Widget /Rect [0 0 1 1] /AP << /N << ")
		for j := i; j < 60000; j += 10 {
			fmt.Fprintf(&opts, "/%d 0 ", j)
		}
		opts.WriteString(">> >> >>")
	}
	opts.WriteString("] >>")

	cases := map[string]struct {
		parent          string
		states, options int
	}{
		"many states":        {states.String(), 150000, 0},
		"many export values": {opts.String(), 60000, 60000},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, doc := formTextDoc(t, 0, tc.parent)
			start := time.Now()
			fields, err := ExtractFormFields(ctx, doc)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("ExtractFormFields: %v", err)
			}
			if len(fields) != 1 || len(fields[0].States) != tc.states || len(fields[0].Options) != tc.options {
				t.Fatalf("got %d fields, want one of %d states and %d options", len(fields), tc.states, tc.options)
			}
			if elapsed > 3*time.Second {
				t.Errorf("describing the field took %v, past 3s", elapsed)
			}
		})
	}
}

// TestFormTextBudgetDropsTheFieldItStopsOn pins that a field whose calculate
// script passes the text bound leaves nothing in the listing: its value, read
// before the script, does not come back as a name the tree never lists.
func TestFormTextBudgetDropsTheFieldItStopsOn(t *testing.T) {
	t.Parallel()

	script := "//" + strings.Repeat("x", 70<<10)
	parent := "<< /T (p) /Kids [<< /FT /Tx /T (first) /V (1) >>" +
		"<< /FT /Tx /T (second) /V (2) /AA << /C << /S /JavaScript /JS (" + script + ") >> >> >>" +
		"<< /FT /Tx /T (third) /V (3) >>] >>"

	ctx, doc := formTextDoc(t, formTextBudget, parent)
	got, err := ExtractFormFields(ctx, doc)
	if err != nil {
		t.Fatalf("ExtractFormFields: %v", err)
	}
	if len(got) != 1 || got[0].Name != "p.first" || got[0].Value != "1" || got[0].Type != models.FormFieldText {
		t.Fatalf("listing = %+v, want the text field p.first alone", got)
	}
	data, err := ExtractFormData(ctx, doc)
	if err != nil {
		t.Fatalf("ExtractFormData: %v", err)
	}
	if len(data) != 1 || data[0].Name != "p.first" || data[0].Value != "1" {
		t.Fatalf("values = %+v, want p.first alone", data)
	}
}
