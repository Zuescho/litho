package signature

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// boundLimits gives a document a 16 MiB object bound: the floor of
// limits.MaxObjectBytes, under a 64 MiB stream budget.
var boundLimits = models.Limits{MaxStreamBytes: 64 << 20}

// pastTheBound is an object that parses to 19 MB, past the 16 MiB bound of
// [boundLimits]: 600,000 reals of 32 bytes each.
var pastTheBound = "[" + strings.Repeat("0.5 ", 600_000) + "]"

// openLimited opens data under [boundLimits].
func openLimited(t *testing.T, data []byte) *document.Document {
	t.Helper()
	doc, err := document.NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(boundLimits))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// limitedVerdict evaluates, under [boundLimits], the policy of a signature
// covering the first signedEnd bytes of data.
func limitedVerdict(ctx context.Context, t *testing.T, data []byte, signedEnd, policy int) models.SignatureValidation {
	t.Helper()
	doc := openLimited(t, data)
	sig := models.Signature{MDPPolicy: policy, ByteRange: [4]int64{0, 1, 1, int64(signedEnd) - 1}}
	var result models.SignatureValidation
	evaluateMDP(ctx, doc, sig, newAppendedUpdates(doc, []models.Signature{sig}), &result)
	return result
}

// TestEvaluateMDP_AppendedObjectPastTheBound pins that an object appended
// after signing whose parse would hold past the object bound is reported: the
// checks cannot read it, so it cannot pass as no change. Unbounded, its parse
// held what it was written to make, and an untyped object passed at P=2.
func TestEvaluateMDP_AppendedObjectPastTheBound(t *testing.T) {
	base := certifiedFormPDF(2)
	data := appendUpdate(t, base, updatedObject{9, pastTheBound})
	result := limitedVerdict(context.Background(), t, data, len(base), 2)
	if result.MDPValid || !strings.Contains(result.MDPInfo, "unable to parse appended data: object 9") {
		t.Errorf("MDPValid = %v, MDPInfo %q: want the refused object 9 reported", result.MDPValid, result.MDPInfo)
	}

	// A signature made after the update does not cover the object, and the
	// update after it is judged as before.
	signedAgain := len(data)
	data = appendUpdate(t, data, updatedObject{6, "<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [20 20 120 40] /P 3 0 R /V (Jane) >>"})
	doc := openLimited(t, data)
	first := models.Signature{MDPPolicy: 2, ByteRange: [4]int64{0, 1, 1, int64(len(base)) - 1}}
	second := models.Signature{MDPPolicy: 2, ByteRange: [4]int64{0, 1, 1, int64(signedAgain) - 1}}
	updates := newAppendedUpdates(doc, []models.Signature{first, second})
	var r1, r2 models.SignatureValidation
	evaluateMDP(context.Background(), doc, first, updates, &r1)
	evaluateMDP(context.Background(), doc, second, updates, &r2)
	if r1.MDPValid {
		t.Errorf("the first signature passed: %q", r1.MDPInfo)
	}
	if !r2.MDPValid {
		t.Errorf("the second signature failed: %q", r2.MDPInfo)
	}
}

// TestEvaluateMDP_PackedObjectPastTheBound pins that an appended object
// stream holding an object past the bound is reported as unread, where the
// object was left out and the stream passed.
func TestEvaluateMDP_PackedObjectPastTheBound(t *testing.T) {
	base := certifiedFormPDF(2)
	data := packedUpdate(t, base, 9, []updatedObject{{10, pastTheBound}}, nil, true, nil, "")
	result := limitedVerdict(context.Background(), t, data, len(base), 2)
	if result.MDPValid || !strings.Contains(result.MDPInfo, "object 9 is an object stream whose objects could not be read") {
		t.Errorf("MDPValid = %v, MDPInfo %q: want object stream 9 reported unread", result.MDPValid, result.MDPInfo)
	}
}

// TestEvaluateMDP_HeadersReadOverAndOver pins that headers whose parses read
// the same appended bytes again and again stop the check: an array of strings
// each opening an object and an array made every parse read the rest of the
// array.
func TestEvaluateMDP_HeadersReadOverAndOver(t *testing.T) {
	base := certifiedFormPDF(2)
	data := appendUpdate(t, base, updatedObject{9, "[" + strings.Repeat("(9 0 obj [) ", 200) + "]"})
	result := mdpVerdict(t, data, len(base), 2)
	if result.MDPValid || !strings.Contains(result.MDPInfo, errAppendedReads.Error()) {
		t.Errorf("MDPValid = %v, MDPInfo %q: want the reads bound reported", result.MDPValid, result.MDPInfo)
	}

	// Two such strings read the array a few times over, within the bound.
	data = appendUpdate(t, base, updatedObject{9, "[" + strings.Repeat("(9 0 obj [) ", 2) + strings.Repeat("0 ", 400) + "]"})
	if result := mdpVerdict(t, data, len(base), 2); !result.MDPValid {
		t.Errorf("MDPInfo %q: want the update within policy", result.MDPInfo)
	}
}

// TestEvaluateMDP_VerificationWorkSpent pins that a verification whose work
// is spent reports the signatures it could not check as not within policy.
func TestEvaluateMDP_VerificationWorkSpent(t *testing.T) {
	base := certifiedFormPDF(2)
	data := appendUpdate(t, base, updatedObject{6, "<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [20 20 120 40] /P 3 0 R /V (Jane) >>"})
	if result := mdpVerdict(t, data, len(base), 2); !result.MDPValid {
		t.Fatalf("MDPInfo %q: want the form fill within policy", result.MDPInfo)
	}
	// Every budget short of what the check spends stops it somewhere, and
	// each such stop reports the signature.
	for left := 0; ; left++ {
		if left > 10_000 {
			t.Fatal("the check spends more than 10,000")
		}
		ctx := context.WithValue(context.Background(), verificationWorkKey{}, &verificationWork{left: left})
		doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatal(err)
		}
		sig := models.Signature{MDPPolicy: 2, ByteRange: [4]int64{0, 1, 1, int64(len(base)) - 1}}
		var result models.SignatureValidation
		evaluateMDP(ctx, doc, sig, newAppendedUpdates(doc, []models.Signature{sig}), &result)
		if result.MDPValid {
			break
		}
		if !strings.Contains(result.MDPInfo, "not checked: "+errVerificationWork.Error()) {
			t.Fatalf("with %d left: MDPInfo %q: want the spent work reported", left, result.MDPInfo)
		}
	}
}

// TestAppendedUpdates_SharedReadAgreesWithOwnRead pins that a signature takes
// from the read its verification shares exactly what reading the bytes after
// its own end finds, wherever that end falls: inside a marker, an object or an
// object stream. An end inside an object header reads nothing.
func TestAppendedUpdates_SharedReadAgreesWithOwnRead(t *testing.T) {
	base := certifiedFormPDF(2)
	data := appendUpdate(t, base,
		updatedObject{6, "<< /Type /Annot /Subtype /Widget /FT /Tx /T (name) /Rect [20 20 120 40] /P 3 0 R /V (112 0 obj) >>"},
		updatedObject{112, "<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Length 9 >>\nstream\n12 0 obj\nendstream"},
	)
	data = packedUpdate(t, data, 20, []updatedObject{{21, "<< /Type /Annot /Subtype /Text /Rect [0 0 1 1] >>"}, {22, "<< /FT /Tx /T (b) >>"}}, nil, true, nil, "")
	data = appendUpdate(t, data, updatedObject{8, "<< /Type /Annot /Subtype /Text /Rect [0 0 1 1] /Contents (%%EOF 3 0 obj) >>"})

	ctx := context.Background()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	first := models.Signature{MDPPolicy: 2, ByteRange: [4]int64{0, 1, 1, int64(len(base)) - 1}}
	shared := newAppendedUpdates(doc, []models.Signature{first})
	inside, across := 0, 0
	for end := int64(len(base)); end < int64(len(data)); end++ {
		gotObjects, gotEnds, gotErr := shared.after(ctx, end)
		if _, ok := shared.tail.headerAcross(end); ok {
			inside++
			if gotErr == nil || !strings.Contains(gotErr.Error(), "end inside the object header") {
				t.Fatalf("from byte %d, inside a header: the shared read gives %v", end, gotErr)
			}
			continue
		}
		if bytes.Contains(data[max(0, end-4):min(int64(len(data)), end+4)], []byte("%%EOF")) {
			across++
		}
		wantObjects, wantEnds, wantErr := readAppended(ctx, doc, end, int64(len(data))).from(end)
		if len(gotObjects) == 0 && len(wantObjects) == 0 {
			gotObjects, wantObjects = nil, nil
		}
		if len(gotEnds) == 0 && len(wantEnds) == 0 {
			gotEnds, wantEnds = nil, nil
		}
		if !reflect.DeepEqual(gotObjects, wantObjects) || !reflect.DeepEqual(gotEnds, wantEnds) || !reflect.DeepEqual(gotErr, wantErr) {
			t.Fatalf("from byte %d: the shared read gives %v %v %v, the own read %v %v %v", end, gotObjects, gotEnds, gotErr, wantObjects, wantEnds, wantErr)
		}
	}
	if inside == 0 || across == 0 {
		t.Errorf("%d ends fell inside a header and %d near a marker, want some of each", inside, across)
	}
}

// TestDescribeAppended_KeepsShortNames pins that a description keeps a long
// name cut, so many descriptions of objects of long names hold little.
func TestDescribeAppended_KeepsShortNames(t *testing.T) {
	long := strings.Repeat("N", 1<<20)
	data := appendUpdate(t, certifiedFormPDF(2), updatedObject{9, fmt.Sprintf("<< /Type /%s >>", long)})
	ctx := context.Background()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	objects, _, err := readAppended(ctx, doc, int64(len(certifiedFormPDF(2))), int64(len(data))).from(0)
	if err != nil || len(objects) == 0 {
		t.Fatalf("read %d objects, %v", len(objects), err)
	}
	last := objects[len(objects)-1]
	if last.ObjNum != 9 || len(last.Type) > warn.MaxShown || !strings.HasSuffix(last.Type, "...") {
		t.Errorf("object %d keeps a /Type of %d bytes, want it cut to %d", last.ObjNum, len(last.Type), warn.MaxShown)
	}
}

// TestUnfinished pins which errors stop a check at a bound.
func TestUnfinished(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{fmt.Errorf("walking: %w", errVerificationWork), true},
		{fmt.Errorf("object 3: %w", document.ErrObjectTooLarge), true},
		{document.ErrNoRevision, false},
		{errors.New("damaged"), false},
	} {
		if got := unfinished(tc.err); got != tc.want {
			t.Errorf("unfinished(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
