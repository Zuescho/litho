package ods

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/text"
)

// TestRead_ResultsInRulesAndCharts checks that the rules of the conditional
// formats and the charts take the results of the formulas, whatever the file
// stores for them: a chain of a hundred cells, whose first holds 100, the
// range of a colour scale, a data bar and a share of its values, and operands
// that name a cell, in the rules of LibreOffice and those of a cell style.
func TestRead_ResultsInRulesAndCharts(t *testing.T) {
	t.Parallel()
	dir := filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts", "liberation-2.1.5")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
	}
	fonts, err := text.NewFonts(context.Background(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	const n = 100
	for name, stored := range map[string]string{
		"no result":       `/>`,
		"another program": ` office:value-type="float" office:value="7"><text:p>7</text:p></table:table-cell>`,
	} {
		var rows strings.Builder
		for r := 1; r <= n; r++ {
			f := "1"
			if r < n {
				f = fmt.Sprintf("[.A%d]+1", r+1)
			}
			rows.WriteString(`<table:table-row><table:table-cell table:style-name="ce1" table:formula="of:=` + f + `"` + stored)
			if r == 1 {
				rows.WriteString(`<table:table-cell><draw:frame svg:width="2in" svg:height="1in"><draw:object><office:document office:mimetype="application/vnd.oasis.opendocument.chart" ` +
					`xmlns:chart="urn:oasis:names:tc:opendocument:xmlns:chart:1.0"><office:body><office:chart><chart:chart chart:class="chart:bar" svg:width="2in" svg:height="1in"><chart:plot-area>` +
					`<chart:series chart:values-cell-range-address="S.A1:S.A3"/></chart:plot-area></chart:chart></office:chart></office:body></office:document></draw:object></draw:frame></table:table-cell>`)
			}
			rows.WriteString(`</table:table-row>`)
		}
		format := func(rule string) string {
			return `<calcext:conditional-format calcext:target-range-address="S.A1:S.A100">` + rule + `</calcext:conditional-format>`
		}
		formats := `<calcext:conditional-formats>` +
			format(`<calcext:color-scale><calcext:color-scale-entry calcext:value="0" calcext:type="minimum" calcext:color="#ff0000"/><calcext:color-scale-entry calcext:value="0" calcext:type="maximum" calcext:color="#00ff00"/></calcext:color-scale>`) +
			format(`<calcext:data-bar><calcext:formatting-entry calcext:value="[$S.$A$100]" calcext:type="number"/><calcext:formatting-entry calcext:value="50" calcext:type="percent"/></calcext:data-bar>`) +
			format(`<calcext:condition calcext:apply-style-name="Default" calcext:value="top-percent(10)" calcext:base-cell-address="S.A1"/>`) +
			format(`<calcext:condition calcext:apply-style-name="Default" calcext:value="between([.$A$90],[.$A$1])" calcext:base-cell-address="S.A1"/>`) +
			`</calcext:conditional-formats>`
		style := `<style:style style:name="ce1" style:family="table-cell"><style:map style:condition="cell-content()&gt;[.$A$90]" style:apply-style-name="Default" style:base-cell-address="S.A1"/></style:style>`
		for _, tc := range []struct {
			formats string
			want    [][]float64
		}{
			{formats, [][]float64{{1, n}, {1, 50.5}, {n / 10}, {11, n}}},
			{"", [][]float64{{11}}},
		} {
			f := flat{auto: style, body: table("S", rows.String()+tc.formats)}
			opts := office.Options{}
			doc, _, err := Read(t.Context(), f.bytes(), fonts, opts)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sheet.Convert(t.Context(), doc, fonts, opts); err != nil {
				t.Fatal(err)
			}
			sh := doc.Sheets[0]
			if len(sh.Conditional) != len(tc.want) {
				t.Fatalf("%s: %d formats, want %d", name, len(sh.Conditional), len(tc.want))
			}
			for i, c := range sh.Conditional {
				var got []float64
				for _, v := range c.Rules[0].Values {
					got = append(got, v.Number)
				}
				if !slices.Equal(got, tc.want[i]) || c.Rules[0].Formula != "" {
					t.Errorf("%s, format %d: %v, formula %q, want %v", name, i, got, c.Rules[0].Formula, tc.want[i])
				}
			}
			if len(sh.Drawings) != 1 || sh.Drawings[0].Chart == nil {
				t.Fatalf("%s: drawings %+v", name, sh.Drawings)
			}
			if got := sh.Drawings[0].Chart.Cells("S.A1:S.A3"); !slices.Equal(got, []chart.Value{chart.Num(100), chart.Num(99), chart.Num(98)}) {
				t.Errorf("%s: the chart draws %+v", name, got)
			}
		}
	}
}
