package mutations

import (
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestWithoutCryptFilters pins how the encryption sweep takes a Crypt filter
// out of a stream dictionary: the filter goes with its own parameters, every
// other filter keeps its own, and a dictionary naming none is left alone.
func TestWithoutCryptFilters(t *testing.T) {
	t.Parallel()

	predictor := ast.PdfDict{"Predictor": ast.PdfInt(12), "Columns": ast.PdfInt(4)}
	identity := ast.PdfDict{"Type": ast.PdfName("CryptFilterDecodeParms"), "Name": ast.PdfName("Identity")}
	for _, tc := range []struct {
		name string
		in   ast.PdfDict
		want ast.PdfDict
	}{
		{
			name: "the filter alone, by name",
			in:   ast.PdfDict{"Type": ast.PdfName("Metadata"), "Filter": ast.PdfName("Crypt"), "DecodeParms": identity},
			want: ast.PdfDict{"Type": ast.PdfName("Metadata")},
		},
		{
			name: "the filter alone, in an array",
			in:   ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("Crypt")}},
			want: ast.PdfDict{},
		},
		{
			name: "before another filter, parameters as an array",
			in: ast.PdfDict{
				"Filter":      ast.PdfArray{ast.PdfName("Crypt"), ast.PdfName("FlateDecode")},
				"DecodeParms": ast.PdfArray{identity, predictor},
			},
			want: ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("FlateDecode")}, "DecodeParms": ast.PdfArray{predictor}},
		},
		{
			name: "only nulls left",
			in: ast.PdfDict{
				"Filter": ast.PdfArray{ast.PdfName("Crypt"), ast.PdfName("FlateDecode")},
				"DP":     ast.PdfArray{identity, ast.PdfNull{}},
			},
			want: ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("FlateDecode")}},
		},
		{
			name: "one dictionary, the Crypt filter's",
			in: ast.PdfDict{
				"Filter":      ast.PdfArray{ast.PdfName("Crypt"), ast.PdfName("FlateDecode")},
				"DecodeParms": identity,
			},
			want: ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("FlateDecode")}},
		},
		{
			name: "one dictionary, the first filter's",
			in: ast.PdfDict{
				"Filter":      ast.PdfArray{ast.PdfName("FlateDecode"), ast.PdfName("Crypt")},
				"DecodeParms": predictor,
			},
			want: ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("FlateDecode")}, "DecodeParms": predictor},
		},
		{
			name: "no Crypt filter",
			in:   ast.PdfDict{"Filter": ast.PdfName("FlateDecode"), "DecodeParms": predictor},
			want: ast.PdfDict{"Filter": ast.PdfName("FlateDecode"), "DecodeParms": predictor},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := withoutCryptFilters(tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("withoutCryptFilters(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
