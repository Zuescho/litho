package odt

import (
	"strings"
	"testing"
)

// TestTableFormula_WritersCalculator locks Writer's calculator on the
// formulas of a text table whose stored results are stale: its
// functions and their edges, its list functions and what follows them,
// numbers and groups written one after another, its truths, and names
// nothing defines. Each formula reads table D.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, each formula below,
//     storing 999 in a cell of no data style, prints the value wanted,
//     but for those litho keeps: mod 7|0.4 prints 7 and int 3000000000
//     2147483647 (machine-dependent integer casts), 1 EQ 0, 2 <> 3 an
//     error, 1,234+1 1235.
func TestTableFormula_WritersCalculator(t *testing.T) {
	t.Parallel()
	cases := []struct{ f, want string }{
		{"ooow:sin 0.5", "0.48"},
		{"ooow:cos 1", "0.54"},
		{"ooow:tan 0.5", "0.55"},
		{"ooow:atan(0-1)", "-0.79"},
		{"ooow:asin 0.5", "0.52"},
		{"ooow:asin(0-1)", faultyFormula},
		{"ooow:asin(0-0.5)", "-0.52"},
		{"ooow:acos 1", faultyFormula},
		{"ooow:acos(0-1)", faultyFormula},
		{"ooow:acos 0.999", "0.04"},
		{"ooow:asin 2", faultyFormula},
		{"ooow:sin pi", "0"},
		{"ooow:cos pi", "-1"},
		{"ooow:sin(<D.A1>)", "0.91"},
		{"ooow:2*sin 1", "1.68"},
		{"ooow:mod <D.C1>|<D.A1>", "1"},
		{"ooow:mod 7.5|2", "0"},
		{"ooow:mod 7.4|2", "1"},
		{"ooow:mod 6.5|4", "3"},
		{"ooow:mod(0-7)|2", "-1"},
		{"ooow:mod 7|0", faultyFormula},
		{"ooow:mod 7|0.4", "999"},
		{"ooow:mod 2.5|1", "0"},
		{"ooow:mod <D.A1:C1>", "2"},
		{"ooow:mod(7|3)+1", "2"},
		{"ooow:7 mod 3 + 1", "4"},
		{"ooow:mod 7|3|2", "1"},
		{"ooow:mod 3000000000|7", "1"},
		{"ooow:mod <D.A1:D1>", faultyFormula},
		{"ooow:2.345 round 2", "2.35"},
		{"ooow:2.355 round 2", "2.36"},
		{"ooow:1.005 round 2", "1.01"},
		{"ooow:1234 round (0-2)", "1200"},
		{"ooow:5 round 21", faultyFormula},
		{"ooow:5 round 20", "5"},
		{"ooow:2.5 round 0.7", "3"},
		{"ooow:0.125 round 2", "0.13"},
		{"ooow:(0-1.5) round 0", "-2"},
		{"ooow:<D.C1>/<D.B1> round 1", "1.7"},
		{"ooow:int 2.7", "2"},
		{"ooow:int(0-2.7)", "-2"},
		{"ooow:int 3000000000", "999"},
		{"ooow:int 1e10", "999"},
		{"ooow:sign(0-0.5)", "-1"},
		{"ooow:sign 3", "1"},
		{"ooow:abs(0-2)*2", "4"},
		{"ooow:sqrt 2", "1.41"},
		{"ooow:sqrt 0", "0"},
		{"ooow:int 2.7+1", "3"},
		{"ooow:sqrt 9^2", "9"},
		{"ooow:(0-2)^0.5", faultyFormula},
		{"ooow:0^(0-1)", faultyFormula},
		{"ooow:(0-2)^3", "-8"},
		{"ooow:2^0.5", "1.41"},
		{"ooow:0^0", "1"},
		{"ooow:10^400", faultyFormula},
		{"ooow:not 0", "1"},
		{"ooow:not 3", "0"},
		{"ooow:not(1 L 2)", "0"},
		{"ooow:!0", "1"},
		{"ooow:! 1", "0"},
		{"ooow:not not 0", "0"},
		{"ooow:true+1", "2"},
		{"ooow:true EQ 1", "0"},
		{"ooow:true EQ (0-1)", "1"},
		{"ooow:1 EQ 1 EQ 1", "0"},
		{"ooow:1 EQ 1 EQ (0-1)", "1"},
		{"ooow:(1 EQ 1) EQ 1", "0"},
		{"ooow:2 G 1 + 0", "1"},
		{"ooow:(2 G 1)*5", "5"},
		{"ooow:(2 G 1) G 0", "0"},
		{"ooow:false+1", "1"},
		{"ooow:true*3", "3"},
		{"ooow:2 G 1 L 0", "1"},
		{"ooow:1 2", "2"},
		{"ooow:2 3 + 1", faultyFormula},
		{"ooow:<D.A1> 4 + 1", faultyFormula},
		{"ooow:2 (3)", "3"},
		{"ooow:(2) 3", "2"},
		{"ooow:sum <D.A1:C1> 7", "10"},
		{"ooow:4 <D.A1>", "2"},
		{"ooow:2*3 4+1", faultyFormula},
		{"ooow:1;2", "2"},
		{"ooow:2 3;", faultyFormula},
		{"ooow:zzz(1)", faultyFormula},
		{"ooow:abc + 1", "1"},
		{"ooow:ln 10+1", faultyFormula},
		{"ooow:x_1+1", "1"},
		{"ooow:a.b+1", "1"},
		{"ooow:pi*2", "6.28"},
		{"ooow:e", "2.72"},
		{"ooow:Pi", "3.14"},
		{"ooow:PI*1", "3.14"},
		{"ooow:mean2+1", "1"},
		{"ooow:mean <D.A1:C1>-1", "3"},
		{"ooow:mean <D.A1:C1>|1", "2.75"},
		{"ooow:average <D.A1:C3>-1", "8.14"},
		{"ooow:mean(<D.A1:C1>) mul 2", "6.67"},
		{"ooow:mean <D.A1:C1> + <D.A2:C2>", "6.83"},
		{"ooow:1+mean(<D.A1:C1>)+1", "3.75"},
		{"ooow:average <D.A2:D2>", "10.33"},
		{"ooow:average <D.D1>|<D.D2>", faultyFormula},
		{"ooow:count <D.D1:D2>", "0"},
		{"ooow:count <D.D1>", "0"},
		{"ooow:count <D.A1:C1>+1", "4"},
		{"ooow:count <D.A1:C1>-1", "3"},
		{"ooow:mean <D.D1>", "0"},
		{"ooow:mean <D.A1:C1> L 4", "0"},
		{"ooow:average(<D.A1:B1>)*(<D.A1>+<D.B1>)", "8.33"},
		{"ooow:mean(<D.A1>+<D.B1>)", "2.5"},
		{"ooow:count(<D.A1>+<D.B1>|<D.C1>)", "3"},
		{"ooow:(50)%", "50"},
		{"ooow:50%%", "0.5"},
		{"ooow:2*50%", "1"},
		{"ooow:50% + 1", "1.5"},
		{"ooow:<D.A1>%+1", faultyFormula},
		{"ooow:50 phd * 2", "1"},
		{"ooow:min <D.A1:C1>|1", "1"},
		{"ooow:max 2|<D.A1:C1>", "5"},
		{"ooow:min 4|9 + 1|2", "5"},
		{"ooow:product <D.A1:D1>", "30"},
		{"ooow:product <D.A1:C1>+1", "31"},
		{"ooow:max <D.A1:C1>*2", "10"},
		{"ooow:min(1|2)|0", "0"},
		{"ooow:sum 1|2 * 3", "7"},
		{"ooow:(2+)", "2"},
		{"ooow:()", "0"},
		{"ooow:()+1", "1"},
		{"ooow:1 EQ", "999"},
		{"ooow:2 < 3", "1"},
		{"ooow:3 > 2", "1"},
		{"ooow:2 >= 2", "1"},
		{"ooow:2 <> 3", "999"},
		{"ooow:1,234+1", "999"},
		{"ooow:.5+1", "1.5"},
		{"ooow:2#3", faultyFormula},
		{"ooow:2 & 3", faultyFormula},
		{"ooow:2 <= 3", "1"},
		{"ooow:1 == 1", "1"},
		{"ooow:2 != 2", "0"},
		{"ooow:0.1+0.2 EQ 0.3", "0.1"},
		{"ooow:1/3*3 EQ 1", "1"},
	}
	var rows strings.Builder
	for _, tc := range cases {
		rows.WriteString(`<table:table-row>` + fcell(tc.f) + `</table:table-row>`)
	}
	body := dataTable + `<table:table table:name="F"><table:table-column/>` + rows.String() + `</table:table>`
	got, _ := tableTexts(t, doc{body: body}, "F")
	if len(got) != len(cases) {
		t.Fatalf("%d cells, want %d", len(got), len(cases))
	}
	for i, tc := range cases {
		if got[i] != tc.want {
			t.Errorf("%s prints %q, want %q", tc.f, got[i], tc.want)
		}
	}
}

// TestTableFormula_ReadsFifteenDigits locks a cell's value read by a
// formula as Writer writes it into the formula: its 15 significant
// digits.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, A1 0.1+0.2 read by
//     <A1> EQ 0.3 prints 1, A1 1/3 read by <A1>*3 EQ 1 prints 0, A1 -3
//     read by mod <A1>|2 prints -1, by <A1>^2 9 and by 0-<A1>^2 -9.
func TestTableFormula_ReadsFifteenDigits(t *testing.T) {
	t.Parallel()
	row := func(cells ...string) string {
		return `<table:table-row>` + strings.Join(cells, "") + `</table:table-row>`
	}
	body := `<table:table table:name="T"><table:table-column table:number-columns-repeated="4"/>` +
		row(fcell("ooow:0.1+0.2"), fcell("ooow:<A1> EQ 0.3"), `<table:table-cell/>`, `<table:table-cell/>`) +
		row(fcell("ooow:1/3"), fcell("ooow:<A2>*3 EQ 1"), `<table:table-cell/>`, `<table:table-cell/>`) +
		row(vcell("-3"), fcell("ooow:mod <A3>|2"), fcell("ooow:<A3>^2"), fcell("ooow:0-<A3>^2")) +
		`</table:table>`
	got, _ := tableTexts(t, doc{body: body}, "T")
	if want := "0.3|1|||0.33|0|||-3|-1|9|-9"; strings.Join(got, "|") != want {
		t.Errorf("cells %q, want %q", strings.Join(got, "|"), want)
	}
}
