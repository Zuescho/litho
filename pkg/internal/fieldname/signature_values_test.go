package fieldname

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestSignatureValuesSigned pins what counts as a signature: every signature
// dictionary but one that holds no /Contents, or room for one that no
// /ByteRange of the file goes with.
func TestSignatureValuesSigned(t *testing.T) {
	t.Parallel()
	const fileSize = 1000
	ints := func(v ...ast.PdfInt) ast.PdfArray {
		arr := make(ast.PdfArray, len(v))
		for i, n := range v {
			arr[i] = n
		}
		return arr
	}
	ref := func(n int) ast.PdfIndirectRef { return ast.PdfIndirectRef{ObjectNum: n} }
	usable := ints(0, 100, 200, 800)
	zeros := ast.PdfString(strings.Repeat("\x00", 64))
	objs := map[int]ast.PdfObject{
		1: ast.PdfDict{"Contents": ast.PdfString("0\x03"), "ByteRange": usable},
		2: ast.PdfDict{"Contents": zeros},
		3: zeros,
		4: usable,
		5: ast.PdfInt(100),
	}
	errDamaged := errors.New("damaged")
	resolve := func(obj ast.PdfObject) (ast.PdfObject, error) {
		r, isRef := obj.(ast.PdfIndirectRef)
		switch {
		case !isRef:
			return obj, nil
		case r.ObjectNum == 99:
			return nil, errDamaged
		}
		return objs[r.ObjectNum], nil
	}
	for name, tc := range map[string]struct {
		value ast.PdfObject
		want  bool
	}{
		"a CMS object":                       {ref(1), true},
		"a damaged CMS object":               {ast.PdfDict{"Contents": ast.PdfString("\x00\x00garbage")}, true},
		"a CMS object with no /ByteRange":    {ast.PdfDict{"Contents": ast.PdfString("0\x03")}, true},
		"an unknown filter":                  {ast.PdfDict{"Filter": ast.PdfName("Acme.Sign"), "SubFilter": ast.PdfName("acme.v1"), "Contents": ast.PdfString("x")}, true},
		"zeros a usable range goes with":     {ast.PdfDict{"Contents": zeros, "ByteRange": usable}, true},
		"the same, each through a reference": {ast.PdfDict{"Contents": ref(3), "ByteRange": ref(4)}, true},
		"a range through references":         {ast.PdfDict{"Contents": zeros, "ByteRange": ast.PdfArray{ast.PdfInt(0), ref(5)}}, true},
		"a /Contents that does not read":     {ast.PdfDict{"Contents": ref(99)}, true},
		"a /Contents that leads nowhere":     {ast.PdfDict{"Contents": ref(98)}, true},
		"a /Contents of another type":        {ast.PdfDict{"Contents": ast.PdfName("x")}, true},
		"zeros, a range that does not read":  {ast.PdfDict{"Contents": zeros, "ByteRange": ref(99)}, true},

		"no value":                          {nil, false},
		"a null value":                      {ast.PdfNull{}, false},
		"not a dictionary":                  {ast.PdfString("x"), false},
		"no /Contents":                      {ast.PdfDict{"Type": ast.PdfName("Sig"), "ByteRange": usable}, false},
		"a null /Contents":                  {ast.PdfDict{"Contents": ast.PdfNull{}}, false},
		"zeros through a reference":         {ref(2), false},
		"an empty /Contents":                {ast.PdfDict{"Contents": ast.PdfString("")}, false},
		"zeros, a range of zeros":           {ast.PdfDict{"Contents": zeros, "ByteRange": ints(0, 0, 0, 0)}, false},
		"zeros, a range past the file":      {ast.PdfDict{"Contents": zeros, "ByteRange": ints(0, 9999999999, 9999999999, 9999999999)}, false},
		"zeros, a negative range":           {ast.PdfDict{"Contents": zeros, "ByteRange": ints(0, 100, 200, -1)}, false},
		"zeros, a range of names":           {ast.PdfDict{"Contents": zeros, "ByteRange": ast.PdfArray{ast.PdfInt(0), ast.PdfName("**********")}}, false},
		"zeros, a range of an odd length":   {ast.PdfDict{"Contents": zeros, "ByteRange": ints(0, 100, 200)}, false},
		"zeros, a range that is not a list": {ast.PdfDict{"Contents": zeros, "ByteRange": ast.PdfInt(4)}, false},
	} {
		values := NewSignatureValues(fileSize, resolve)
		for range 2 {
			if got := values.Signed(tc.value); got != tc.want {
				t.Errorf("%s: Signed = %v, want %v", name, got, tc.want)
			}
		}
	}
}

// TestSignatureValuesReadsAnObjectOnce pins that dictionaries sharing one
// /Contents and one /ByteRange read them once.
func TestSignatureValuesReadsAnObjectOnce(t *testing.T) {
	t.Parallel()
	reads := make(map[int]int)
	values := NewSignatureValues(1000, func(obj ast.PdfObject) (ast.PdfObject, error) {
		ref, isRef := obj.(ast.PdfIndirectRef)
		if !isRef {
			return obj, nil
		}
		reads[ref.ObjectNum]++
		switch ref.ObjectNum {
		case 1:
			return ast.PdfString(strings.Repeat("\x00", 64)), nil
		case 2:
			return ast.PdfArray{ast.PdfInt(0), ast.PdfInt(0)}, nil
		}
		return ast.PdfDict{"Contents": ast.PdfIndirectRef{ObjectNum: 1}, "ByteRange": ast.PdfIndirectRef{ObjectNum: 2}}, nil
	})
	for range 100 {
		for num := 3; num < 6; num++ {
			if values.Signed(ast.PdfIndirectRef{ObjectNum: num}) {
				t.Fatal("Signed = true for a placeholder")
			}
		}
	}
	for num := 1; num < 6; num++ {
		if reads[num] != 1 {
			t.Errorf("object %d read %d times, want once", num, reads[num])
		}
	}
}
