package compliance

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// sharedContentAllocCeiling bounds what validating [sharedContentPDF]
// allocates: 860 MiB at PDF/A-2b and 3.5 GiB at PDF/UA-1 when each page
// decoded and parsed the stream it shares, a few MiB once.
const sharedContentAllocCeiling = 64 << 20

// sharedContentPDF builds a document of pages pages sharing one content
// stream of ops undefined operators of 100 bytes each.
func sharedContentPDF(pages, ops int) []byte {
	data := strings.Repeat(strings.Repeat("Z", 100)+" ", ops)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		defaultStream("", data),
	}
	var kids strings.Builder
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", len(objs)+1+i)
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
	for range pages {
		objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 3 0 R >>")
	}
	return cyclePDF(objs...)
}

// TestPagesSharingAContentStreamReadItOnce pins that a validation decodes and
// parses a content stream its pages share once, whatever the number of pages
// (see [sharedPageContents]): 500 pages sharing a stream of 200 KB allocate at
// most [sharedContentAllocCeiling] at PDF/A-2b and at PDF/UA-1, and the
// stream fails ISO 19005-2, 6.2.2 t1 once per operator, as one page alone
// does.
//
// It is not parallel: runtime.ReadMemStats reports TotalAlloc for the whole
// process, and a parallel test would count what the others allocate.
func TestPagesSharingAContentStreamReadItOnce(t *testing.T) {
	const pages, ops = 500, 2_000
	data := sharedContentPDF(pages, ops)
	for _, profile := range []string{string(models.PDFA2b), string(models.PDFUA1)} {
		t.Run(profile, func(t *testing.T) {
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, found := validateCounted(t, data, profile)
			runtime.ReadMemStats(&after)
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > sharedContentAllocCeiling {
				t.Errorf("validation allocated %d MiB, ceiling %d MiB", alloc>>20, sharedContentAllocCeiling>>20)
			}
			if profile == string(models.PDFA2b) && found[Rule_19005_2_6_2_2_t01] != ops {
				t.Errorf("6.2.2 t1 failed %d times, want %d", found[Rule_19005_2_6_2_2_t01], ops)
			}
		})
	}
}
