package pdf

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// withBudgetTrace traces the conversion's memory account into *t.
func withBudgetTrace(t **limits.Trace) ConvertOption {
	return convertOption(func(c *convertConfig) {
		c.budgetHook = func(b *limits.Budget) { *t = b.Trace() }
	})
}

// TestConvert_BudgetTraceOfTheCostInputs prints where the memory account of
// each conversion LITHO_BUDGET_TRACE_ROWS names peaks, by what it holds: a
// measurement, run by hand on the generated inputs of `corpus cost` in the
// directory LITHO_BUDGET_TRACE names, skipped without it.
// LITHO_BUDGET_TRACE_LIMIT, in MiB, converts under a lowered budget.
func TestConvert_BudgetTraceOfTheCostInputs(t *testing.T) {
	dir := os.Getenv("LITHO_BUDGET_TRACE")
	if dir == "" {
		t.Skip("LITHO_BUDGET_TRACE names no directory of cost inputs")
	}
	rows := strings.Split(os.Getenv("LITHO_BUDGET_TRACE_ROWS"), ",")
	var l models.Limits
	if v := os.Getenv("LITHO_BUDGET_TRACE_LIMIT"); v != "" {
		var mib int64
		if _, err := fmt.Sscan(v, &mib); err != nil {
			t.Fatal(err)
		}
		l.MaxConvertMemoryBytes = mib << 20
	}
	fonts := convertFontDir(t)
	for _, row := range rows {
		files, err := filepath.Glob(filepath.Join(dir, row, "index.*"))
		if err != nil || len(files) != 1 {
			t.Fatalf("%s: %v, %d documents", row, err, len(files))
		}
		f, err := os.Open(files[0])
		if err != nil {
			t.Fatal(err)
		}
		var tr *limits.Trace
		format := testFormat(strings.TrimPrefix(filepath.Ext(files[0]), "."))
		switch format {
		case "txt":
			format = formatText
		case "md":
			format = formatMarkdown
		}
		_, err = fromFormat(format, f, WithConvertFontDirs(fonts), WithConvertLimits(l), withBudgetTrace(&tr)).WriteTo(context.Background(), io.Discard)
		_ = f.Close() // read-only
		peak, held := tr.Peak()
		var b strings.Builder
		fmt.Fprintf(&b, "%s: peak %.1f MiB (err %v)\n", row, float64(peak)/(1<<20), err)
		for _, e := range held {
			fmt.Fprintf(&b, "  %10.2f MiB  %s\n", float64(e.Bytes)/(1<<20), e.What)
		}
		t.Log(b.String())
	}
}
