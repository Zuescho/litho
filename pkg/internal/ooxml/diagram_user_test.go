package ooxml

import (
	"testing"
)

// TestDiagramUserVariables states the user-defined variables a layout
// node sets for its descendants (21.4.7.21 userA to userZ): a factor of a
// length of the first shape laid out under a name, or of a spacing set
// the same way; one whose shape is not laid out yet does not resolve and
// asks for a second layout.
func TestDiagramUserVariables(t *testing.T) {
	e := &engine{root: &DiagramShape{Kids: []*DiagramShape{{Group: true, Kids: []*DiagramShape{{Name: "box", W: 1000, H: 500}}}}}}
	cons := []DiagramConstraint{
		{Type: "sp", For: "des", RefFor: "des", RefForName: "box", RefType: "w", Factor: 0.4},
		{Type: "userA", For: "des", RefFor: "des", RefForName: "box", RefType: "w", Factor: 1},
		{Type: "userB", For: "des", RefFor: "des", RefType: "sp", Factor: 1},
		{Type: "userC", For: "des", RefFor: "des", RefForName: "box", RefType: "h", Factor: 2},
		{Type: "userD", For: "des", RefFor: "des", RefForName: "later", RefType: "w", Factor: 1},
	}
	got := e.userVars(cons)
	want := map[string]int64{"userA": 1000, "userB": 400, "userC": 1000}
	if len(got) != len(want) {
		t.Fatalf("variables %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d, want %d", k, got[k], v)
		}
	}
	if !e.pending {
		t.Error("a variable of a shape not laid out yet asks for no second layout")
	}
	e.known = map[string][2]int64{"later": {300, 100}}
	if v := e.userVars(cons)["userD"]; v != 300 {
		t.Errorf("userD = %d from the earlier layout's sizes, want 300", v)
	}
}
