package odt

import (
	"context"
	"encoding/xml"
	"math"
	"testing"
)

// FuzzTableFormula computes arbitrary formulas over a small table: it
// must neither panic nor loop, and a computed value is finite.
func FuzzTableFormula(f *testing.F) {
	f.Add("ooow:sum(<A1>|<A2>)<A1:A3>+mean <A1:A2>*2^3^-1")
	f.Add("ooow:sum(<A1>|<A")
	f.Add("ooow:mod <A1:A3>|5 round 2 + sin pi * 1e300 round 20")
	f.Add("ooow:mean(1)+count <A1>|<A2> L 1 EQ true; not zz(1) 2 3")
	f.Fuzz(func(t *testing.T, formula string) {
		tab := formulaTable("T", 4, func(r int) ([]xml.Attr, string) {
			if r == 3 {
				return []xml.Attr{tableAttr("formula", formula)}, "0"
			}
			return nil, "12"
		})
		b := &builder{ctx: context.Background(), warned: map[string]bool{}}
		r := b.tableFormula(tab, tab.Children[3].Children[0])
		if r.st == wOK && (math.IsNaN(r.v) || math.IsInf(r.v, 0)) {
			t.Fatalf("%q computes %v", formula, r.v)
		}
	})
}
