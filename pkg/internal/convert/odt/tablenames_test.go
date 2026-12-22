package odt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// TestTableFormula_VariablesByPlace locks the value a table formula
// reads from a variable: the one its last set before the table gives,
// computed from the set's formula. A variable input in the document, a
// set in a frame anchored to the page, or a name of the document's
// statistics keeps the stored value.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, the formulas below
//     that litho computes print the value wanted where their variables
//     are set around their tables as here, a set in a frame anchored to
//     a paragraph before the table counting.
func TestTableFormula_VariablesByPlace(t *testing.T) {
	t.Parallel()
	set := func(name, formula, value string) string {
		return `<text:p><text:variable-set text:name="` + name + `" text:formula="` + formula + `" office:value-type="float" office:value="` + value + `">` + value + `</text:variable-set></text:p>`
	}
	n := 0
	table := func(f string) string {
		n++
		return fmt.Sprintf(`<table:table table:name="T%d"><table:table-column table:number-columns-repeated="2"/><table:table-row>`, n) +
			vcell("2") + fcell("ooow:"+f) + `</table:table-row></table:table>`
	}
	body := `<text:variable-decls><text:variable-decl office:value-type="float" text:name="myvar"/>` +
		`<text:variable-decl office:value-type="float" text:name="later"/><text:variable-decl office:value-type="float" text:name="twice"/>` +
		`<text:variable-decl office:value-type="float" text:name="derived"/><text:variable-decl office:value-type="float" text:name="nevers"/>` +
		`<text:variable-decl office:value-type="string" text:name="svar"/><text:variable-decl office:value-type="float" text:name="typed"/>` +
		`<text:variable-decl office:value-type="float" text:name="inframe"/><text:variable-decl office:value-type="float" text:name="onpage"/></text:variable-decls>` +
		set("myvar", "ooow:100", "100") + table("<A1>+myvar") +
		set("myvar", "ooow:200", "200") + table("<A1>+myvar") + table("<A1>+MYVAR") +
		table("<A1>+later") + set("later", "ooow:300", "300") +
		set("twice", "ooow:10", "10") + table("<A1>+twice") + set("twice", "ooow:20", "20") +
		set("derived", "ooow:myvar*2", "5") + table("<A1>+derived") +
		`<text:p><text:variable-set text:name="svar" office:value-type="string" office:string-value="42">42</text:variable-set></text:p>` + table("<A1>+svar") +
		table("<A1>+nevers") +
		`<text:p><text:variable-input text:name="typed" office:value-type="float" office:value="4">4</text:variable-input></text:p>` + table("<A1>+typed") +
		table("<A1>+page") +
		`<text:p>f <draw:frame text:anchor-type="paragraph" svg:width="3cm" svg:height="1cm"><draw:text-box>` + set("inframe", "ooow:9", "9") + `</draw:text-box></draw:frame></text:p>` + table("<A1>+inframe") +
		`<text:p>f <draw:frame text:anchor-type="page" svg:width="3cm" svg:height="1cm"><draw:text-box>` + set("onpage", "ooow:9", "9") + `</draw:text-box></draw:frame></text:p>` + table("<A1>+onpage")
	b := newTestBuilder(t, doc{body: body})
	root, _ := b.document(odfBody(b))
	var got []string
	walkNodes(root, func(k *layout.Node) {
		if k.Role == "TD" {
			got = append(got, nodeText(k))
		}
	})
	want := "2|102|2|202|2|202|2|2|2|12|2|402|2|44|2|2|2|999|2|999|2|11|2|999"
	if strings.Join(got, "|") != want {
		t.Errorf("cells %q, want %q", strings.Join(got, "|"), want)
	}
}

// variableSetsChildEnv names the case [TestTableFormula_VariableSetsChild]
// runs.
const variableSetsChildEnv = "LITHO_VARIABLE_SETS_CHILD"

// TestTableFormula_VariableSetsAreBounded locks [maxVariableSets] and the
// cost of computing variables: a document of more sets than the cap
// keeps the stored value of a formula naming one, and one at the cap,
// each set's formula of the longest length reading the variable set
// before, computes in bounded time and memory. Each case runs in a child
// process of the test binary, killed past its time.
func TestTableFormula_VariableSetsAreBounded(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("builds documents of ten thousand variable fields")
	}
	for _, name := range []string{"past-cap", "at-cap"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTableFormula_VariableSetsChild$", "-test.count=1")
			cmd.Env = append(os.Environ(), variableSetsChildEnv+"="+name, "GOMEMLIMIT=1GiB", "GOMAXPROCS=2")
			out, err := cmd.CombinedOutput()
			var result string
			sc := bufio.NewScanner(bytes.NewReader(out))
			for sc.Scan() {
				if line, ok := strings.CutPrefix(sc.Text(), "VARIABLE-SETS "); ok {
					result = line
				}
			}
			if result == "" {
				t.Fatalf("child (%v): %.2000s", err, out)
			}
			var status, seconds, heapMiB float64
			if _, serr := fmt.Sscanf(result, "%g %g %g", &status, &seconds, &heapMiB); serr != nil {
				t.Fatalf("reading %q: %v", result, serr)
			}
			if name == "past-cap" && wstatus(status) != wRefused {
				t.Errorf("a formula naming a variable past the cap is %v, want refused", wstatus(status))
			}
			if name == "at-cap" && wstatus(status) != wOK {
				t.Errorf("a formula naming a variable at the cap is %v, want computed", wstatus(status))
			}
			if seconds > testlimit.Duration(30*time.Second).Seconds() {
				t.Errorf("computing took %.1f s", seconds)
			}
			if heapMiB > 512 {
				t.Errorf("computing holds %.0f MiB", heapMiB)
			}
		})
	}
}

// TestTableFormula_VariableSetsChild is the child of
// [TestTableFormula_VariableSetsAreBounded]: it skips unless the parent
// names a case, and prints the formula's status, the seconds it took and
// the heap in use after it.
func TestTableFormula_VariableSetsChild(t *testing.T) {
	name := os.Getenv(variableSetsChildEnv)
	if name == "" {
		t.Skip("run by TestTableFormula_VariableSetsAreBounded")
	}
	sets := maxVariableSets
	if name == "past-cap" {
		sets++
	}
	attr := func(space, local, v string) xml.Attr {
		return xml.Attr{Name: xml.Name{Space: space, Local: local}, Value: v}
	}
	// Each set adds ones to the variable until its formula is as long
	// as a formula may be.
	formula := "ooow:x" + strings.Repeat("+1", (maxTableFormulaLen-len("ooow:x"))/2)
	body := &odf.Element{Name: xml.Name{Space: odf.NSOffice, Local: "text"}}
	for range sets {
		set := &odf.Element{Name: xml.Name{Space: odf.NSText, Local: "variable-set"}, Attr: []xml.Attr{
			attr(odf.NSText, "name", "x"), attr(odf.NSText, "formula", formula), attr(odf.NSOffice, "value-type", "float"),
		}}
		body.Children = append(body.Children, &odf.Element{Name: xml.Name{Space: odf.NSText, Local: "p"}, Children: []*odf.Element{set}})
	}
	tab := formulaTable("T", 1, func(int) ([]xml.Attr, string) {
		return []xml.Attr{tableAttr("formula", "ooow:x+1")}, "0"
	})
	body.Children = append(body.Children, tab)
	b := &builder{ctx: context.Background(), warned: map[string]bool{}, body: body}
	start := time.Now()
	r := b.tableFormula(tab, tab.Children[0].Children[0])
	took := time.Since(start).Seconds()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Printf("VARIABLE-SETS %d %g %g\n", r.st, took, float64(ms.HeapInuse)/(1<<20))
}
