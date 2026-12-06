package pdf

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

// hostileFormPDF builds a one-page document whose interactive form lists the
// fields fields, numbered from 4 on, with acroForm added to its dictionary,
// and holds the objects extra after them.
func hostileFormPDF(acroForm string, fields []string, extra ...string) []byte {
	refs := make([]string, len(fields))
	for i := range fields {
		refs[i] = fmt.Sprintf("%d 0 R", i+4)
	}
	objs := append([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [" + strings.Join(refs, " ") + "] " + acroForm + " >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
	}, append(fields, extra...)...)
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offs := make([]int, len(objs))
	for i, body := range objs {
		offs[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offs {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// hostileField is a text field named name storing value, whose calculate
// action runs script when it is not empty and scripts is set.
func hostileField(scripts bool, name, value, script string) string {
	s := "<< /FT /Tx /T (" + name + ") /V (" + value + ")"
	if scripts && script != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`).Replace(script)
		s += " /AA << /C << /S /JavaScript /JS (" + escaped + ") >> >>"
	}
	return s + " >>"
}

// hostileParent is a field named name whose /Kids are n terminal text fields
// written directly, each storing 1.
func hostileParent(name string, n int) string {
	var b strings.Builder
	b.WriteString("<< /T (" + name + ") /Kids [")
	for i := range n {
		fmt.Fprintf(&b, "<< /FT /Tx /T (k%d) /V (1) >>", i)
	}
	b.WriteString("] >>")
	return b.String()
}

// hostileParentOf is [hostileParent] with its kids written as objects of their
// own, numbered from first on: it returns the parent and the kids.
func hostileParentOf(name string, n, first int) (string, []string) {
	var b strings.Builder
	b.WriteString("<< /T (" + name + ") /Kids [")
	kids := make([]string, n)
	for i := range n {
		fmt.Fprintf(&b, "%d 0 R ", first+i)
		kids[i] = fmt.Sprintf("<< /FT /Tx /T (k%d) /V (1) >>", i)
	}
	b.WriteString("] >>")
	return b.String(), kids
}

// repeatRef returns the array of n references, cycling through refs.
func repeatRef(n int, refs ...string) string {
	var b strings.Builder
	b.WriteString("[")
	for i := range n {
		b.WriteString(refs[i%len(refs)] + " ")
	}
	b.WriteString("]")
	return b.String()
}

// hostileFormCases are hostile forms, not one hostile script: the document
// each builds, and the value FormFields must report for its field "total".
// Each runs in a child process of the harness of
// [TestFormFieldsCalculationsStayInTheirBudget], and again without its
// calculate actions, under the name with [hostileQuietSuffix]: walking a field
// tree of a million fields costs memory of its own, which the calculations
// must not add much to.
var hostileFormCases = map[string]struct {
	// build builds the form, with its calculate actions when scripts is set.
	build func(scripts bool) []byte
	want  string
}{
	// A million names in one AFSimple_Calculate: splitting them spends the
	// memory budget, and the field keeps its stored value.
	"a million names": {func(scripts bool) []byte {
		return hostileFormPDF("", []string{
			hostileField(scripts, "v", "1", ""),
			hostileField(scripts, "total", "9", `AFSimple_Calculate("SUM", "v,".repeat(1000000) + "v");`),
		})
	}, "9"},
	// The control: a hundred thousand names, within the budget, sum.
	"a hundred thousand names": {func(scripts bool) []byte {
		return hostileFormPDF("", []string{
			hostileField(scripts, "v", "1", ""),
			hostileField(scripts, "total", "9", `AFSimple_Calculate("SUM", "v,".repeat(100000) + "v");`),
		})
	}, "100001"},
	// A parent of as many fields as the walk of the field tree reads, the
	// field "total" and the parent counted: one more fails the listing with
	// ErrFormTooLarge. The sum reads them all.
	// Its kids are objects of their own: written directly, they would pass
	// the bound on what one object's parse holds and the parent would read
	// as damaged.
	"a parent of 262,142 fields": {func(scripts bool) []byte {
		parent, kids := hostileParentOf("p", 262142, 6)
		return hostileFormPDF("", []string{
			hostileField(scripts, "total", "9", `AFSimple_Calculate("SUM", ["p"]);`),
			parent,
		}, kids...)
	}, "262142"},
	// Two thousand sums over a parent of fifty thousand fields: the memory
	// the reads are charged spends the budget, and every field keeps its
	// stored value.
	"many sums of a large parent": {func(scripts bool) []byte {
		fields := []string{hostileParent("p", 50000), hostileField(scripts, "total", "9", "")}
		for i := range 2000 {
			fields = append(fields, hostileField(scripts, fmt.Sprintf("s%d", i), "0", `AFSimple_Calculate("SUM", ["p"]);`))
		}
		return hostileFormPDF("", fields)
	}, "9"},
	// A calculation order naming a field a million times runs it once.
	"an order naming a field a million times": {func(scripts bool) []byte {
		return hostileFormPDF("/CO "+repeatRef(1000000, "4 0 R"), []string{
			hostileField(scripts, "total", "0", `event.value = AFMakeNumber(getField("total").value) + 1;`),
		})
	}, "1"},
	// Fields that feed each other, named in turn half a million times each,
	// run one pass.
	"fields feeding each other": {func(scripts bool) []byte {
		return hostileFormPDF("/CO "+repeatRef(1000000, "4 0 R", "5 0 R"), []string{
			hostileField(scripts, "total", "1", `event.value = AFMakeNumber(getField("other").value) + 1;`),
			hostileField(scripts, "other", "1", `event.value = AFMakeNumber(getField("total").value) + 1;`),
		})
	}, "2"},
	// A hundred thousand fields that throw distinct long messages: the
	// memory the messages and the scripts are charged spends the budget, and
	// every field reports the budget alone.
	"a hundred thousand throwing fields": {func(scripts bool) []byte {
		fields := []string{hostileField(scripts, "total", "9", `throw "total" + "m".repeat(1000);`)}
		for i := range 100000 {
			fields = append(fields, hostileField(scripts, fmt.Sprintf("f%d", i), "0", fmt.Sprintf(`throw "%d" + "m".repeat(1000);`, i)))
		}
		return hostileFormPDF("", fields)
	}, "9"},
	// Fifty thousand fields whose scripts are refused before they run,
	// which charges the budget nothing: the reasons stop at their own cap.
	// Their scripts, 13 MB, keep within the text a listing makes: a hundred
	// thousand pass it and fail the listing with ErrFormTooLarge.
	"fifty thousand refused fields": {func(scripts bool) []byte {
		nested := func(d int) string { return strings.Repeat("[", d) + strings.Repeat("]", d) }
		fields := []string{hostileField(scripts, "total", "9", nested(129))}
		for i := range 50000 {
			fields = append(fields, hostileField(scripts, fmt.Sprintf("f%d", i), "0", nested(129+i%4)))
		}
		return hostileFormPDF("", fields)
	}, "9"},
}

// hostileFormsRaceSkipped names the hostile forms whose run the race
// detector skips: a hundred thousand failing fields take three times the
// wall bound under it, and its memory beside the heap blurs the peak they
// measure. The interpreter and the reasons they reach run under the race
// detector in the unit tests of formcalc and annotation.
var hostileFormsRaceSkipped = map[string]bool{
	"a hundred thousand throwing fields": true,
	"fifty thousand refused fields":      true,
}

// hostileQuietSuffix names the run of a hostile form without its calculate
// actions.
const hostileQuietSuffix = " (no scripts)"

// hostileFormDocument returns the document of the hostile form case name, or
// of its run without calculate actions, or of the hostile listing case name,
// and whether there is such a case.
func hostileFormDocument(name string) ([]byte, bool) {
	if lc, ok := hostileListingCases[name]; ok {
		return lc.build(), true
	}
	base, quiet := strings.CutSuffix(name, hostileQuietSuffix)
	hc, ok := hostileFormCases[base]
	if !ok {
		return nil, false
	}
	return hc.build(!quiet), true
}

// TestFormFieldsHostileFormsStayInTheirBudget pins that the calculations of
// a hostile form, many fields or a long calculation order rather than one
// long-running script, cost what the godoc of FormFields promises: the call
// takes at most calculationWallBound and maps at most calculationMemoryBound
// more than the same form without its calculate actions, whose field tree
// alone takes time and memory to walk.
func TestFormFieldsHostileFormsStayInTheirBudget(t *testing.T) {
	if os.Getenv(calculationChildEnv) != "" {
		t.Skip("child process")
	}
	// Not parallel: a child walking a large field tree maps hundreds of
	// MiB, and one at a time keeps the run within a small machine.

	for name, tc := range hostileFormCases {
		t.Run(name, func(t *testing.T) {
			if raceEnabled && hostileFormsRaceSkipped[name] {
				t.Skip("too slow under the race detector to hold the wall bound")
			}
			quiet := runCalculationChild(t, name+hostileQuietSuffix)
			res := runCalculationChild(t, name)
			t.Logf("%s: returned=%v wall=%v (%v without scripts) value=%q reasons=%d of %d bytes peak=%d MiB (%d MiB without scripts) killed=%q err=%q",
				name, res.Returned, res.Wall, quiet.Wall, res.Value, res.Reasons, res.ReasonText, res.PeakTotal>>20, quiet.PeakTotal>>20, res.Killed, res.Err)
			if quiet.Killed != "" || !quiet.Returned {
				t.Fatalf("the form without scripts: killed=%q returned=%v", quiet.Killed, quiet.Returned)
			}
			switch {
			case res.Killed != "":
				t.Fatalf("the child passed its %s guard", res.Killed)
			case !res.Returned:
				t.Fatalf("FormFields had not returned after %v", res.Wall)
			}
			if res.Wall > quiet.Wall+calculationWallBound {
				t.Errorf("FormFields returned after %v, %v without scripts, past %v more", res.Wall, quiet.Wall, calculationWallBound)
			}
			if res.PeakTotal > quiet.PeakTotal+calculationMemoryBound {
				t.Errorf("the process mapped %d MiB more while FormFields ran, %d MiB without scripts, past %d MiB more",
					res.PeakTotal>>20, quiet.PeakTotal>>20, calculationMemoryBound>>20)
			}
			if res.Err != "" {
				t.Errorf("FormFields: %s", res.Err)
			}
			if res.Value != tc.want {
				t.Errorf("total = %q, want %q", res.Value, tc.want)
			}
			checkCalculationReasons(t, res)
		})
	}
}
