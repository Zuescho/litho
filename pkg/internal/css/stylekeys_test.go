package css

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestFilter(t *testing.T) {
	t.Parallel()
	s, err := Parse(context.Background(), []byte(`p{margin:8px 0} p,.cls{color:red} p.note{color:blue} div p{color:green} `+
		`#id{color:gray} p:first-child{color:gray} @media print{p{color:olive}} .a.b{color:navy} *{color:teal}`), ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	if f := s.Filter(func(keys []string) bool {
		seen = append(seen, strings.Join(keys, ","))
		return true
	}); f != s {
		t.Error("a filter keeping every rule returns a copy")
	}
	want := []string{"p", "p,.cls", "", "", "", "", "", "", ""}
	if !slices.Equal(seen, want) {
		t.Errorf("keys %q, want %q", seen, want)
	}
	f := s.Filter(func(keys []string) bool { return keys == nil })
	if len(f.rules) != 7 || len(s.rules) != 9 {
		t.Errorf("filtered sheet holds %d rules and s %d, want 7 and 9", len(f.rules), len(s.rules))
	}
}
