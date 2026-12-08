package signature

import (
	"bytes"
	"context"
	"fmt"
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
	evaluateMDP(ctx, doc, sig, &result)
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
	objects, _, err := parseAppendedObjects(ctx, doc, int64(len(certifiedFormPDF(2))), int64(len(data)))
	if err != nil || len(objects) == 0 {
		t.Fatalf("read %d objects, %v", len(objects), err)
	}
	last := objects[len(objects)-1]
	if last.ObjNum != 9 || len(last.Type) > warn.MaxShown || !strings.HasSuffix(last.Type, "...") {
		t.Errorf("object %d keeps a /Type of %d bytes, want it cut to %d", last.ObjNum, len(last.Type), warn.MaxShown)
	}
}
