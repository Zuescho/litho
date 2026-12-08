package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// signedObject is one object a section of [signedFile] defines.
type signedObject struct {
	num  int
	body string
}

// byteRangeHole is the place of a signature dictionary's /ByteRange end in a
// section [signedFile.section] writes: ten digits the section patches once
// it knows where it ends.
const byteRangeHole = "/ByteRange [0 1 1 0000000000]"

// signedFile builds a file of sections, the first a full one and each other
// an incremental update (ISO 32000-1, 7.5.6) chained by /Prev. A signature
// dictionary that writes [byteRangeHole] covers the file up to the end of the
// section that writes it.
type signedFile struct {
	buf  bytes.Buffer
	prev int
	size int
}

// section appends a section defining objs.
func (f *signedFile) section(objs ...signedObject) {
	first := f.buf.Len() == 0
	if first {
		f.buf.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	}
	offs := make([]int, len(objs))
	holes := []int(nil)
	for i, o := range objs {
		offs[i] = f.buf.Len()
		fmt.Fprintf(&f.buf, "%d 0 obj\n", o.num)
		if at := strings.Index(o.body, byteRangeHole); at >= 0 {
			holes = append(holes, f.buf.Len()+at+len(byteRangeHole)-11)
		}
		fmt.Fprintf(&f.buf, "%s\nendobj\n", o.body)
		f.size = max(f.size, o.num+1)
	}
	xref := f.buf.Len()
	f.buf.WriteString("xref\n")
	if first {
		f.buf.WriteString("0 1\n0000000000 65535 f\r\n")
	}
	for i, o := range objs {
		fmt.Fprintf(&f.buf, "%d 1\n%010d 00000 n\r\n", o.num, offs[i])
	}
	prev := ""
	if !first {
		prev = fmt.Sprintf(" /Prev %d", f.prev)
	}
	fmt.Fprintf(&f.buf, "trailer\n<< /Size %d /Root 1 0 R%s >>\nstartxref\n%d\n%%%%EOF\n", f.size, prev, xref)
	f.prev = xref
	end := fmt.Sprintf("%010d", f.buf.Len()-1)
	data := f.buf.Bytes()
	for _, at := range holes {
		copy(data[at:at+10], end)
	}
}

// signatureValue is a signature dictionary under a DocMDP transform of
// policy P=2 that covers the section writing it.
const signatureValue = "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached " + byteRangeHole +
	" /Contents <30> /Reference [<< /Type /SigRef /TransformMethod /DocMDP /TransformParams << /Type /TransformParams /P 2 /V /1.2 >> >>] >>"

// certifiedBase starts a file certified at P=2: the catalog (1), its page
// tree (2) and page (3), the signature field (4) and its value (5), the form
// (6) and a text field (7).
func certifiedBase() *signedFile {
	f := &signedFile{}
	f.section(
		signedObject{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm 6 0 R >>"},
		signedObject{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		signedObject{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R 7 0 R] >>"},
		signedObject{4, "<< /Type /Annot /Subtype /Widget /FT /Sig /T (s0) /Rect [0 0 0 0] /P 3 0 R /V 5 0 R >>"},
		signedObject{5, signatureValue},
		signedObject{6, "<< /Fields [4 0 R 7 0 R] /SigFlags 3 >>"},
		signedObject{7, "<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [20 20 120 40] /P 3 0 R >>"},
	)
	return f
}

// certifiedThen returns a certified file followed by one update defining
// objs.
func certifiedThen(objs ...signedObject) []byte {
	f := certifiedBase()
	f.section(objs...)
	return f.buf.Bytes()
}

// flatNumbers returns an array of n reals.
func flatNumbers(n int) string {
	return "[" + strings.Repeat("0.5 ", n) + "]"
}

// nestedNumbers returns arrays nested 9,990 deep, the innermost holding n
// reals.
func nestedNumbers(n int) string {
	return strings.Repeat("[", 9_990) + strings.Repeat("0.5 ", n) + strings.Repeat("]", 9_990)
}

// manyKeys returns a dictionary of n entries.
func manyKeys(n int) string {
	var b strings.Builder
	b.WriteString("<<")
	for i := range n {
		b.WriteString(" /k")
		b.WriteString(strconv.Itoa(i))
		b.WriteString(" 0.5")
	}
	b.WriteString(" >>")
	return b.String()
}

// headerStrings returns an array of n strings, each holding an object header
// and an array opening.
func headerStrings(n int) string {
	return "[" + strings.Repeat("(9 0 obj [) ", n) + "]"
}

// signedUpdates returns a certified file followed by n updates, each adding
// a signature field and its value, signed over the file up to its end.
func signedUpdates(n int) []byte {
	f := certifiedBase()
	fields := []string{"4 0 R", "7 0 R"}
	for i := range n {
		widget, value := 8+2*i, 9+2*i
		fields = append(fields, fmt.Sprintf("%d 0 R", widget))
		f.section(
			signedObject{widget, fmt.Sprintf("<< /Type /Annot /Subtype /Widget /FT /Sig /T (s%d) /Rect [0 0 0 0] /P 3 0 R /V %d 0 R >>", i+1, value)},
			signedObject{value, signatureValue},
			signedObject{6, "<< /Fields [" + strings.Join(fields, " ") + "] /SigFlags 3 >>"},
		)
	}
	return f.buf.Bytes()
}

// signedForm returns a certified file whose form holds n signature fields
// more, all signed over the first section, whose page reaches objects
// numbered objects through its resources, and an update after it that fills
// in the text field.
func signedForm(n, objects int) []byte {
	f := &signedFile{}
	fields := []string{"4 0 R", "7 0 R"}
	objs := []signedObject{
		{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm 6 0 R >>"},
		{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{4, "<< /Type /Annot /Subtype /Widget /FT /Sig /T (s0) /Rect [0 0 0 0] /P 3 0 R /V 5 0 R >>"},
		{5, signatureValue},
		{7, "<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [20 20 120 40] /P 3 0 R >>"},
	}
	for i := range n {
		widget := 8 + i
		fields = append(fields, fmt.Sprintf("%d 0 R", widget))
		objs = append(objs, signedObject{widget, fmt.Sprintf("<< /Type /Annot /Subtype /Widget /FT /Sig /T (s%d) /Rect [0 0 0 0] /P 3 0 R /V 5 0 R >>", i+1)})
	}
	first := 8 + n
	var refs strings.Builder
	for i := range objects {
		fmt.Fprintf(&refs, "%d 0 R ", first+i)
		objs = append(objs, signedObject{first + i, "[1]"})
	}
	objs = append(objs,
		signedObject{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Reach [" + refs.String() + "] >> /Annots [4 0 R 7 0 R] >>"},
		signedObject{6, "<< /Fields [" + strings.Join(fields, " ") + "] /SigFlags 3 >>"},
	)
	f.section(objs...)
	f.section(signedObject{7, "<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [20 20 120 40] /P 3 0 R /V (Jane) >>"})
	return f.buf.Bytes()
}

// emptyDictStream returns an object stream of n objects, each a dictionary
// holding an empty array, numbered from first, compressed.
func emptyDictStream(first, n int) string {
	var header, body bytes.Buffer
	for i := range n {
		fmt.Fprintf(&header, "%d %d ", first+i, body.Len())
		body.WriteString("<</A[]>>")
	}
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression) //nolint:errcheck // a valid level
	zw.Write(header.Bytes())                               //nolint:errcheck // a bytes.Buffer does not fail
	zw.Write(body.Bytes())                                 //nolint:errcheck // a bytes.Buffer does not fail
	zw.Close()                                             //nolint:errcheck // a bytes.Buffer does not fail
	return fmt.Sprintf("<< /Type /ObjStm /N %d /First %d /Filter /FlateDecode /Length %d >>\nstream\n%s\nendstream", n, header.Len(), z.Len(), z.Bytes())
}

// verifyCall sums up what VerifySignatures answers: how many signatures, and
// how many of them pass their policy.
func verifyCall(ctx context.Context, r *Reader) (string, error) {
	results, err := r.VerifySignatures(ctx, nil)
	valid := 0
	for _, res := range results {
		if res.MDPValid {
			valid++
		}
	}
	return fmt.Sprintf("%d signatures, %d within policy", len(results), valid), err
}

// The documents certified at P=2 whose policy check held what an object
// written after the signature parses to, read the updates once a signature
// or once a header, or compared the revisions once a signature. A check that
// cannot read what was appended, or stops at a bound, reports the signature
// as not within policy. Every case skips the race detector: the child measures
// memory and time, and pkg/internal/signature holds the race coverage of the
// code.
func init() {
	cases := map[string]objectBudgetCase{
		// One appended object of 4 million reals, a 16 MB file, parsed to
		// 128 MB with no bound.
		"appended flat array, VerifySignatures": {
			build: func() []byte { return certifiedThen(signedObject{9, flatNumbers(4_000_000)}) },
			opts:  objectBudgetLimits,
			call:  verifyCall,
			want:  "1 signatures, 0 within policy",
			race:  true,
		},
		// The same reals inside arrays nested 9,990 deep.
		"appended nested arrays, VerifySignatures": {
			build: func() []byte { return certifiedThen(signedObject{9, nestedNumbers(4_000_000)}) },
			opts:  objectBudgetLimits,
			call:  verifyCall,
			want:  "1 signatures, 0 within policy",
			race:  true,
		},
		// A dictionary of a million entries, a 12 MB file.
		"appended dictionary of a million keys, VerifySignatures": {
			build: func() []byte { return certifiedThen(signedObject{9, manyKeys(1_000_000)}) },
			opts:  objectBudgetLimits,
			call:  verifyCall,
			want:  "1 signatures, 0 within policy",
			race:  true,
		},
		// An object stream of 2.5 million small dictionaries, decoded to 57
		// MB under the 64 MiB stream budget from 11 MB: every object was kept
		// parsed, past 1.5 GiB.
		"appended object stream at the stream budget, VerifySignatures": {
			build: func() []byte { return certifiedThen(signedObject{9, emptyDictStream(10, 2_500_000)}) },
			opts:  objectBudgetLimits,
			call:  verifyCall,
			want:  "1 signatures, 0 within policy",
			race:  true,
		},
		// 100,000 strings, each holding a header and an array opening, in a
		// 1.2 MB file: each header's parse read the rest of the array, past
		// 50 s.
		"appended headers inside strings, VerifySignatures": {
			build:     func() []byte { return certifiedThen(signedObject{9, headerStrings(100_000)}) },
			call:      verifyCall,
			want:      "1 signatures, 0 within policy",
			timeBound: 5 * time.Second,
			race:      true,
		},
		// 400 signatures, each over the revision its own update makes:
		// every signature scanned and parsed the updates after it, 9.6 s.
		"400 signatures over their own revisions, VerifySignatures": {
			build:     func() []byte { return signedUpdates(400) },
			call:      verifyCall,
			want:      "401 signatures, 401 within policy",
			timeBound: 5 * time.Second,
			race:      true,
		},
		// 300 signatures over one revision of a page reaching 100,000
		// objects: each signature read the revision and walked them again,
		// 49 s. The checks stop at the work bound, and the signatures past
		// it are not within policy.
		"300 signatures over a large page, VerifySignatures": {
			build:     func() []byte { return signedForm(300, 100_000) },
			call:      verifyCall,
			want:      "301 signatures, 13 within policy",
			timeBound: 10 * time.Second,
			race:      true,
		},
	}
	for name, c := range cases {
		objectBudgetCases[name] = c
	}
}
