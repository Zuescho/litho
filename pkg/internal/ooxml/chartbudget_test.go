package ooxml

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestParseChart_ChargesTheValuesOfItsData checks that a chart's values
// are charged as its series hold them, not as the elements that state
// them: 255 series each stating 32,000 points and caching one hold 8
// million values, past a budget of 64 MiB, which the elements alone fit.
func TestParseChart_ChargesTheValuesOfItsData(t *testing.T) {
	var sers strings.Builder
	for i := range 255 {
		sers.WriteString(`<c:ser><c:idx val="` + strconv.Itoa(i) + `"/><c:order val="` + strconv.Itoa(i) + `"/><c:val><c:numLit><c:ptCount val="32000"/><c:pt idx="0"><c:v>1</c:v></c:pt></c:numLit></c:val></c:ser>`)
	}
	files := minimalPackage()
	files["word/charts/chart1.xml"] = chartXML("", "", `<c:lineChart><c:grouping val="standard"/>`+sers.String()+`</c:lineChart>`)
	pkg, err := Open(t.Context(), buildZip(t, files))
	if err != nil {
		t.Fatal(err)
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	if _, err := ParseChart(ctx, pkg, "word/charts/chart1.xml", nil); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("err = %v, want the budget's refusal", err)
	}
	ctx, mem, done = limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	c, err := ParseChart(ctx, pkg, "word/charts/chart1.xml", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Groups[0].Series); n != 255 {
		t.Fatalf("%d series", n)
	}
	if got, least := mem.Held(), int64(255*32000*chartValueCost); got < least {
		t.Errorf("held %d bytes, want at least %d", got, least)
	}
}
