package compliance

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// twoPageDoc returns the validation context of a document of two pages, each
// with a content stream of its own, read without a run's readings, so that
// every reading outside a page loop parses the content again.
func twoPageDoc(t *testing.T) *validationCtx {
	t.Helper()
	ctx := context.Background()
	doc, catalog := objsDocPDF(t,
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 5 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 6 0 R >>",
		defaultStream("", "0 0 m 10 10 l S"),
		defaultStream("", "1 1 m 20 20 l S"),
	)
	return buildValidationCtx(ctx, doc, catalog, "PDF/A-2b")
}

// TestPageLoopStepsShareOneReading pins that the steps of a page loop are
// handed one reading of the page ([visitPages]), where each reading outside
// the loop, and past what the run's readings keep, parses the content again.
func TestPageLoopStepsShareOneReading(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vctx := twoPageDoc(t)

	first := func(ops []content.Operation) *content.Operation {
		if len(ops) == 0 {
			t.Fatal("page reads no operation")
		}
		return &ops[0]
	}
	if first(vctx.pages[0].parsedOps(ctx)) == first(vctx.pages[0].parsedOps(ctx)) {
		t.Fatal("two readings outside a page loop share their operations; the test reads nothing")
	}

	seen := make([][]*content.Operation, len(vctx.pages))
	step := func(ctx context.Context, i int, p *pageCtx) {
		seen[i] = append(seen[i], first(p.parsedOps(ctx)))
	}
	visitPages(ctx, vctx.pages, step, step, step)
	for i, ops := range seen {
		if len(ops) != 3 {
			t.Fatalf("page %d: %d steps ran, want 3", i+1, len(ops))
		}
		if ops[0] != ops[1] || ops[1] != ops[2] {
			t.Errorf("page %d: the steps read the page %d times, want once", i+1, distinct(ops))
		}
	}
	if seen[0][0] == seen[1][0] {
		t.Error("the second page was handed the first page's reading")
	}
}

// distinct counts the different pointers of ops.
func distinct(ops []*content.Operation) int {
	set := make(map[*content.Operation]bool)
	for _, op := range ops {
		set[op] = true
	}
	return len(set)
}

// TestPageLoopStopsAtTheStepAfterCancellation pins that a page loop checks
// its context before each step, as a check walking the pages alone checks it
// before each page: a step that sees the context done runs no later step, on
// its page or any other.
func TestPageLoopStopsAtTheStepAfterCancellation(t *testing.T) {
	t.Parallel()
	vctx := twoPageDoc(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var ran []int
	visitPages(ctx, vctx.pages,
		func(_ context.Context, i int, _ *pageCtx) { ran = append(ran, 10+i) },
		func(_ context.Context, i int, _ *pageCtx) {
			ran = append(ran, 20+i)
			cancel()
		},
		func(_ context.Context, i int, _ *pageCtx) { ran = append(ran, 30+i) },
	)
	if len(ran) != 2 || ran[0] != 10 || ran[1] != 20 {
		t.Errorf("steps ran %v, want [10 20]", ran)
	}
}

// TestPageChecksJoinInCheckOrder pins that the checks of one page loop state
// their violations into their own slices and finish in the order given
// ([runPageChecks]): a check's violations on a later page come before the
// next check's on an earlier one.
func TestPageChecksJoinInCheckOrder(t *testing.T) {
	t.Parallel()
	vctx := twoPageDoc(t)
	ctx := context.Background()

	var order []string
	check := func(name string, out *[]int) pageCheck {
		return pageCheck{
			step:   func(_ context.Context, i int, _ *pageCtx) { *out = append(*out, i) },
			finish: func(context.Context) { order = append(order, name) },
		}
	}
	var a, b []int
	runPageChecks(ctx, vctx.pages, check("a", &a), check("b", &b))
	if len(a) != 2 || len(b) != 2 || a[1] != 1 || b[0] != 0 {
		t.Errorf("pages a=%v b=%v, want [0 1] each", a, b)
	}
	if len(order) != 2 || order[0] != "a" || order[1] != "b" {
		t.Errorf("finished %v, want [a b]", order)
	}
}

// samePagesPDF builds a document of pages pages, each with a content stream
// of its own holding content.
func samePagesPDF(pages int, content string) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	var kids strings.Builder
	for range pages {
		fmt.Fprintf(&kids, "%d 0 R ", len(objs)+1)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents %d 0 R >>", len(objs)+2),
			defaultStream("", content))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
	return cyclePDF(objs...)
}

// TestPageLoopKeepsTheFirstViolationsOfEachCap pins that the checks of a page
// loop stop at the same finding as a check walking the pages alone: the
// violations a cap keeps are the first ones in page order, and the last one
// kept says how many it left out. Each document passes the caps of one check
// of a page loop: the hex strings a page states
// ([maxContentFormatViolationsPerStream]) and the run's cap on a rule
// ([maxRuleInstances]), for the content stream format check, the device
// colour check, whose finish states what its step counted, the content
// marking check, whose sink keeps its own count across pages, and the
// undetermined text check, which counts its text items across pages.
func TestPageLoopKeepsTheFirstViolationsOfEachCap(t *testing.T) {
	t.Parallel()
	const pages = 3
	cases := []struct {
		name, profile, content string
		rule                   Rule
		// perPage is how many violations of rule a page states.
		perPage int
		// prefix is the context of the n-th violation kept, from 1.
		prefix func(n int) string
	}{{
		name:    "hex strings",
		profile: "PDF/A-2b",
		content: "BT " + strings.Repeat("<414> Tj ", maxContentFormatViolationsPerStream+6) + "ET",
		rule:    hexStringRule("PDF/A-2b"),
		perPage: maxContentFormatViolationsPerStream,
		prefix: func(n int) string {
			return fmt.Sprintf("page %d: ", (n-1)/maxContentFormatViolationsPerStream+1)
		},
	}, {
		name:    "device colour",
		profile: "PDF/A-2b",
		content: strings.Repeat("1 0 0 rg 0 0 1 1 re f\n", 60),
		rule:    deviceFamilies[deviceFamilyIndex("DeviceRGB")].rule(2),
		perPage: -1,
	}, {
		name:    "untagged content",
		profile: "PDF/UA-1",
		content: strings.Repeat("0 0 1 1 re f\n", 60),
		rule:    Rule_14289_1_7_1_t03,
		perPage: 60,
		prefix: func(n int) string {
			return fmt.Sprintf("page %d content item %d ", (n-1)/60+1, n)
		},
	}, {
		name:    "undetermined text",
		profile: "PDF/UA-1",
		content: "BT " + strings.Repeat("(a) Tj ", 60) + "ET",
		rule:    langRequiredRule("PDF/UA-1"),
		perPage: 60,
		prefix: func(n int) string {
			return fmt.Sprintf("catalog, text item %d", n)
		},
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kept, found := validateCounted(t, samePagesPDF(pages, tc.content), tc.profile)
			vs := keptOf(kept, tc.rule)
			perPage := tc.perPage
			if perPage < 0 {
				perPage = found[tc.rule] / pages
			}
			if found[tc.rule] != pages*perPage || perPage*pages <= maxRuleInstances {
				t.Fatalf("found %d violations, want %d a page past %d in all", found[tc.rule], perPage, maxRuleInstances)
			}
			if len(vs) != maxRuleInstances {
				t.Fatalf("kept %d violations, want %d", len(vs), maxRuleInstances)
			}
			for i, v := range vs {
				want := fmt.Sprintf("page %d: ", i/perPage+1)
				if tc.prefix != nil {
					want = tc.prefix(i + 1)
				}
				if !strings.HasPrefix(v.Context, want) {
					t.Fatalf("violation %d reads %q, want it to start %q", i+1, v.Context, want)
				}
			}
			if got, want := vs[len(vs)-1].Omitted, found[tc.rule]-maxRuleInstances; got != want {
				t.Errorf("the last violation kept omits %d, want %d", got, want)
			}
		})
	}
}
