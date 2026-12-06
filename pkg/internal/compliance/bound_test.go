package compliance

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/models"
)

// validateCounted validates data against profile, a PDF/A or a PDF/UA one,
// and returns the violations the run keeps and how many of each rule it
// found.
func validateCounted(tb testing.TB, data []byte, profile string) ([]Violation, map[Rule]int) {
	tb.Helper()
	ctx := context.Background()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		tb.Fatalf("NewDocument: %v", err)
	}
	groups, ok := pdfaCheckGroups[models.PDFAProfile(profile)]
	if !ok {
		groups, ok = pdfuaCheckGroups[models.PDFUAProfile(profile)]
	}
	if !ok {
		tb.Fatalf("unknown profile %s", profile)
	}
	release := doc.LockValidationRun()
	defer release()
	kept, found, err := runValidationCounted(ctx, doc, profile, groups)
	if err != nil {
		tb.Fatalf("validating: %v", err)
	}
	return kept, found
}

// keptOf returns the violations of rule in vs.
func keptOf(vs []Violation, rule Rule) []Violation {
	var out []Violation
	for _, v := range vs {
		if v.Rule == rule {
			out = append(out, v)
		}
	}
	return out
}

// sinkInto returns a sink that keeps every violation, as one outside a
// validation run does, into dst.
func sinkInto(dst *[]Violation) *violationSink {
	return &violationSink{out: dst}
}

// hostileDoc is a document of one kind built twice at one size: once failing
// a rule a given number of times, once conforming to it.
type hostileDoc struct {
	name      string
	profile   string
	rule      Rule
	violating []byte
	twin      []byte
}

// hostileDocs returns documents that fail one rule n times each, by
// headings, figures, operators, operands and values: PDF/UA-1, 7.4.2 t1 in a
// structure tree of 2n headings H1 and H3 alternating in Divs of a thousand,
// its twin alternating H1 and H2; PDF/UA-1, 7.3 t1 in Figures with no alternate text, the twin's with
// it; ISO 19005-2, 6.2.2 t1 in a content stream of undefined operators, the
// twin's the n operators q and Q; PDF/UA-1, 7.1 t3 in n painting operators no
// structure tree tags, the twin's painting nothing; ISO 19005-1, 6.1.12 t1 in
// the operands of m past the integer limit, the twin's within it, and in an
// array object of n integers past it, the twin's within it.
func hostileDocs(n int) []hostileDoc {
	tagged := func(kids string) []byte {
		return cyclePDF(
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /MarkInfo << /Marked true >> /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
			"<< /Type /StructTreeRoot /K [5 0 R] >>",
			"<< /S /Document /P 4 0 R /K ["+kids+"] >>",
		)
	}
	elems := func(count int, each func(i int) string) string {
		var b strings.Builder
		for i := range count {
			b.WriteString(each(i))
		}
		return b.String()
	}
	heading := func(odd string) func(int) string {
		return func(i int) string {
			if i%2 == 0 {
				return "<< /S /H1 /P 5 0 R >>"
			}
			return "<< /S /" + odd + " /P 5 0 R >>"
		}
	}
	// headings groups the 2n headings by a thousand in Div elements of
	// their own: one structure element holding them all directly would pass
	// the bound on what one object's parse holds and read as damaged.
	headings := func(odd string) []byte {
		const group = 1000
		each := heading(odd)
		objs := []string{
			"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 4 0 R /MarkInfo << /Marked true >> /Lang (en) >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
			"<< /Type /StructTreeRoot /K [5 0 R] >>",
			"",
		}
		var divs strings.Builder
		for g := 0; g < 2*n; g += group {
			num := 6 + g/group
			fmt.Fprintf(&divs, "%d 0 R ", num)
			var kids strings.Builder
			for i := g; i < min(g+group, 2*n); i++ {
				kids.WriteString(strings.ReplaceAll(each(i), "/P 5 0 R", fmt.Sprintf("/P %d 0 R", num)))
			}
			objs = append(objs, "<< /S /Div /P 5 0 R /K ["+kids.String()+"] >>")
		}
		objs[4] = "<< /S /Document /P 4 0 R /K [" + divs.String() + "] >>"
		return cyclePDF(objs...)
	}
	return []hostileDoc{
		{
			name: "headings", profile: string(models.PDFUA1), rule: Rule_14289_1_7_4_2_t01,
			violating: headings("H3"),
			twin:      headings("H2"),
		},
		{
			name: "figures", profile: string(models.PDFUA1), rule: Rule_14289_1_7_3_t01,
			violating: tagged(elems(n, func(int) string { return "<< /S /Figure /P 5 0 R >>" })),
			twin:      tagged(elems(n, func(int) string { return "<< /S /Figure /P 5 0 R /Alt (a) >>" })),
		},
		{
			name: "operators", profile: string(models.PDFA2b), rule: Rule_19005_2_6_2_2_t01,
			violating: defaultSpacePDF("", "", strings.Repeat("Zz ", n)),
			twin:      defaultSpacePDF("", "", strings.Repeat("q Q ", n/2)),
		},
		{
			name: "operands", profile: string(models.PDFA1b), rule: Rule_19005_1_6_1_12_t01,
			violating: defaultSpacePDF("", "", strings.Repeat("3000000000 0 m ", n)),
			twin:      defaultSpacePDF("", "", strings.Repeat("1000000000 0 m ", n)),
		},
		{
			name: "untagged items", profile: string(models.PDFUA1), rule: Rule_14289_1_7_1_t03,
			violating: defaultSpacePDF("", "", strings.Repeat("0 0 m S ", n)),
			twin:      defaultSpacePDF("", "", strings.Repeat("q 0 0 Q ", n)),
		},
		{
			name: "values", profile: string(models.PDFA1b), rule: Rule_19005_1_6_1_12_t01,
			violating: defaultSpacePDF("", "", "", "["+strings.Repeat("3000000000 ", n)+"]"),
			twin:      defaultSpacePDF("", "", "", "["+strings.Repeat("1000000000 ", n)+"]"),
		},
	}
}

// hostileViolations is the number of times each of [hostileDocs] fails its
// rule: past [maxRuleInstances] by three orders of magnitude.
const hostileViolations = 100_000

// hostileAllocCeiling bounds what validating a document of [hostileDocs]
// allocates past validating its twin. Building and holding every violation
// took 60 MiB past the twin at 100,000 violations, in the run alone, before
// any copy of the list as errors or as structured values; a violation the run
// does not keep now costs a count.
const hostileAllocCeiling = 16 << 20

// TestValidationOfAHostileDocumentHoldsItsViolationsBounded pins that the
// memory of a validation grows with the document and not with its violations:
// validating each of [hostileDocs] allocates at most [hostileAllocCeiling]
// past validating its twin, of the same size and without the violations. The
// run keeps the first [maxRuleInstances] violations of the rule and counts
// every one.
//
// It is not parallel: runtime.ReadMemStats reports TotalAlloc for the whole
// process, and a parallel test would count what the others allocate.
func TestValidationOfAHostileDocumentHoldsItsViolationsBounded(t *testing.T) {
	alloc := func(data []byte, profile string) (uint64, []Violation, map[Rule]int) {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		kept, found := validateCounted(t, data, profile)
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc, kept, found
	}
	for _, d := range hostileDocs(hostileViolations) {
		t.Run(d.name, func(t *testing.T) {
			hostile, kept, found := alloc(d.violating, d.profile)
			if found[d.rule] != hostileViolations {
				t.Errorf("found %d violations of %s %s t%d, want %d", found[d.rule], d.rule.Specification, d.rule.Clause, d.rule.TestNumber, hostileViolations)
			}
			if got := len(keptOf(kept, d.rule)); got != maxRuleInstances {
				t.Errorf("kept %d violations of the rule, want %d", got, maxRuleInstances)
			}
			twin, _, twinFound := alloc(d.twin, d.profile)
			if twinFound[d.rule] != 0 {
				t.Fatalf("the twin fails the rule %d times", twinFound[d.rule])
			}
			if hostile > twin+hostileAllocCeiling {
				t.Errorf("validation allocated %d MiB, its twin %d MiB: more than %d MiB for its violations", hostile>>20, twin>>20, hostileAllocCeiling>>20)
			}
			t.Logf("allocated %d MiB, twin %d MiB", hostile>>20, twin>>20)
		})
	}
}
