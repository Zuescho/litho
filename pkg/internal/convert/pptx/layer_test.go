package pptx

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// phTree returns a layout of placeholders, each of the type and index
// given ("" for no type or no index).
func phTree(t *testing.T, phs [][2]string) *layer {
	t.Helper()
	var b strings.Builder
	b.WriteString(`<p:sldLayout xmlns:p="` + nsP + `"><p:cSld><p:spTree>`)
	for i, ph := range phs {
		var at string
		if ph[0] != "" {
			at += ` type="` + ph[0] + `"`
		}
		if ph[1] != "" {
			at += ` idx="` + ph[1] + `"`
		}
		fmt.Fprintf(&b, `<p:sp><p:nvSpPr><p:cNvPr id="%d" name="p%d"/><p:cNvSpPr/><p:nvPr><p:ph%s/></p:nvPr></p:nvSpPr></p:sp>`, i+2, i, at)
	}
	b.WriteString(`</p:spTree></p:cSld></p:sldLayout>`)
	root, err := ooxml.Parse(context.Background(), []byte(b.String()), nil)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return newLayer("layout", root, nil)
}

// findScan is find's rule read as a scan of the layer's placeholders in
// document order: the first of the same type and index, of the same type,
// of the second type with the index, of the second type, of the index.
func findScan(l *layer, p placeholder) *ooxml.Element {
	second := ""
	switch p.typ {
	case "ctrTitle":
		second = "title"
	case "subTitle", "obj":
		second = "body"
	}
	var choice [5]*ooxml.Element
	for _, k := range l.phs {
		q, _ := phOf(k)
		sameIdx := !p.skip && p.hasIdx == q.hasIdx && (!p.hasIdx || p.idx == q.idx)
		slot := -1
		switch {
		case q.typ == p.typ && sameIdx:
			slot = 0
		case q.typ == p.typ:
			slot = 1
		case second != "" && q.typ == second && sameIdx:
			slot = 2
		case second != "" && q.typ == second:
			slot = 3
		case sameIdx:
			slot = 4
		}
		if slot >= 0 && choice[slot] == nil {
			choice[slot] = k
		}
	}
	for _, k := range choice {
		if k != nil {
			return k
		}
	}
	return nil
}

// TestFind_MatchesTheScan finds every placeholder a slide may ask for as a
// scan of the layout in document order finds it, by type, index, the
// second type and the skipped index.
func TestFind_MatchesTheScan(t *testing.T) {
	types := []string{"", "title", "ctrTitle", "body", "subTitle", "obj", "dt", "ftr", "sldNum", "pic"}
	idxs := []string{"", "0", "1", "2", "10", "4294967295", "x"}
	var phs [][2]string
	for i := range 60 {
		phs = append(phs, [2]string{types[i*7%len(types)], idxs[i*3%len(idxs)]})
	}
	l := phTree(t, phs)
	for _, typ := range types {
		for _, idx := range idxs {
			p := phTree(t, [][2]string{{typ, idx}})
			q, ok := phOf(p.phs[0])
			if !ok {
				t.Fatalf("no placeholder for %q %q", typ, idx)
			}
			if got, want := l.find(q), findScan(l, q); got != want {
				t.Errorf("type %q idx %q: find %p, scan %p", typ, idx, got, want)
			}
		}
	}
}

// TestFind_AnswersFromTheIndex answers find from the layer's placeholder
// index once built, without a scan of the layout's placeholders: a slide
// of n placeholders on a layout of n costs n lookups, not n scans of n.
func TestFind_AnswersFromTheIndex(t *testing.T) {
	var phs [][2]string
	for i := range 1000 {
		phs = append(phs, [2]string{"body", fmt.Sprint(i)})
	}
	l := phTree(t, phs)
	want := map[int]*ooxml.Element{}
	for i := range 1000 {
		want[i] = findScan(l, placeholder{typ: "body", typed: true, idx: i, hasIdx: true})
	}
	l.index()
	l.phs = nil
	for i := range 1000 {
		if got := l.find(placeholder{typ: "body", typed: true, idx: i, hasIdx: true}); got == nil || got != want[i] {
			t.Fatalf("idx %d: find %p after the index was built, want %p", i, got, want[i])
		}
	}
}
