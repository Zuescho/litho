package remediation

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/models"
)

// TestRemediateRepairsEveryFlaggedPagePastTheCap pins that a remediation
// repairs every page a rule flags, when the rule fails more often than
// validation keeps: group-cs reads the page of each violation of ISO 19005-2,
// 6.2.10 t2 it is given, and validation keeps the first 100 violations of a
// rule. With [fixerClass], validation keeps one violation of each page past
// that cap, so the 150 pages that paint transparency with no blending colour
// space each receive a transparency group.
func TestRemediateRepairsEveryFlaggedPagePastTheCap(t *testing.T) {
	const pages = 150
	bodies := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		"<< /Length 22 >>\nstream\n/G0 gs 0 0 10 10 re f\nendstream",
		"<< /ExtGState << /G0 << /ca 0.5 >> >> >>",
	}
	kids := ""
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", len(bodies)+1+i)
	}
	bodies[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, pages)
	first := len(bodies) + 1
	for range pages {
		bodies = append(bodies, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 3 0 R /Resources 4 0 R >>")
	}
	doc, alloc := newTestDoc(t, buildStructPDF(bodies...))

	report, err := RemediatePDFA(context.Background(), doc, alloc, models.PDFA2b, Options{})
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	flagged := 0
	for _, e := range report.Residual {
		if v, ok := e.(compliance.Violation); ok && v.Rule == compliance.Rule_19005_2_6_2_10_t02 {
			flagged++
		}
	}
	if flagged != 0 {
		t.Errorf("%d violations of 6.2.10 t2 left as residuals, want none", flagged)
	}
	for i := range pages {
		page := pendingDict(t, alloc, first+i)
		group, ok := page["Group"].(ast.PdfDict)
		if !ok || group["CS"] == nil {
			t.Fatalf("page %d: /Group %v, want a transparency group with a blending colour space", i+1, page["Group"])
		}
	}
}

// keptPastTheCap returns the violations of vs a remediation run keeps when
// every rule is past the cap of validation: the first of each rule and
// [fixerClass].
func keptPastTheCap(vs []compliance.Violation) []compliance.Violation {
	type key struct {
		rule  compliance.Rule
		class string
	}
	seen := make(map[key]bool)
	var kept []compliance.Violation
	for _, v := range vs {
		k := key{v.Rule, fixerClass(v)}
		if !seen[k] {
			seen[k] = true
			kept = append(kept, v)
		}
	}
	return kept
}

// TestFixerReadsKeepWhatApplyReads pins that each fixer's reads names all
// that its apply reads of a violation: from the violations a run keeps past
// the cap, one of each rule and class, apply derives the same targets as
// from the whole list, while violations that differ in nothing apply reads
// share a class. Each list repeats some contexts and names items apply does
// not read.
func TestFixerReadsKeepWhatApplyReads(t *testing.T) {
	rgb := compliance.Rule_19005_2_6_2_4_3_t02
	cmyk := compliance.Rule_19005_2_6_2_4_3_t03
	gray := compliance.Rule_19005_2_6_2_4_3_t04
	pageGroup := compliance.Rule_19005_2_6_2_10_t02
	var device, groups, names, schema, embedded, keys, xmp, annots []compliance.Violation
	for i := range 300 {
		page := i%7 + 1
		device = append(device,
			compliance.Violation{Rule: rgb, Context: fmt.Sprintf("page %d: DeviceRGB used without DefaultRGB or RGB OutputIntent", page)},
			compliance.Violation{Rule: cmyk, Context: fmt.Sprintf("page %d: DeviceCMYK used without DefaultCMYK or CMYK OutputIntent", page)},
			compliance.Violation{Rule: gray, Context: fmt.Sprintf("image %d: DeviceGray used", i)},
		)
		groups = append(groups,
			compliance.Violation{Rule: rgb, Context: fmt.Sprintf("page %d: transparency group blending colour space is DeviceRGB without RGB OutputIntent", page)},
			compliance.Violation{Rule: pageGroup, Context: fmt.Sprintf("page %d: transparency without a group (operator %d)", page, i)},
		)
		names = append(names,
			compliance.Violation{Rule: compliance.Rule_19005_2_6_1_13_t04, Context: fmt.Sprintf("object %d: name length 140 exceeds 127", i)},
			compliance.Violation{Rule: compliance.Rule_19005_2_6_1_8_t01, Context: fmt.Sprintf("object %d: name \"\\xe9\" is not valid UTF-8", i)},
		)
		schema = append(schema,
			compliance.Violation{Rule: compliance.Rule_19005_2_6_6_2_3_1_t01, Context: fmt.Sprintf("object %d: http://ns.example.com/x/1.0/:prop%d is not defined (occurrence %d)", i%3+5, i%4, i)},
			compliance.Violation{Rule: compliance.Rule_19005_2_6_6_2_3_1_t01, Context: fmt.Sprintf("http://ns.example.com/x/1.0/:prop%d is not defined (occurrence %d)", i%5, i)},
		)
		embedded = append(embedded,
			compliance.Violation{Rule: compliance.Rule_19005_2_6_8_t05, Context: fmt.Sprintf("object %d: embedded file is not a PDF document", i%9+3)},
			compliance.Violation{Rule: compliance.Rule_19005_2_6_8_t05, Context: fmt.Sprintf("object %d /AF[%d]: embedded file is not a valid PDF", i%4+3, i%2)},
		)
		keys = append(keys,
			compliance.Violation{Rule: compliance.Rule_19005_2_6_1_7_1_t03, Context: fmt.Sprintf("object %d: stream dict contains [F FFilter]", i%11+1)},
			compliance.Violation{Rule: compliance.Rule_19005_2_6_1_7_1_t03, Context: fmt.Sprintf("object %d: stream dict contains [FDecodeParms]", i%6+1)},
		)
		xmp = append(xmp,
			compliance.Violation{Rule: compliance.Rule_19005_2_6_6_2_1_t02, Context: fmt.Sprintf("packet header attribute %d", i)},
			compliance.Violation{Rule: compliance.Rule_19005_2_6_6_2_3_3_t02, Context: fmt.Sprintf("object %d: extension schema field %d", i%3+5, i)},
		)
		annots = append(annots,
			compliance.Violation{Rule: compliance.Rule_19005_1_6_5_3_t03, Context: fmt.Sprintf("page 1, annot %d (Square): /C or /IC colour array not permitted unless the OutputIntent colour space is RGB", i)},
		)
	}
	type summary func(vs []compliance.Violation) string
	cases := []struct {
		name       string
		violations []compliance.Violation
		applyReads summary
		maxKept    int
	}{
		{"output-intent", append(device, annots...), func(vs []compliance.Violation) string {
			device := slices.DeleteFunc(slices.Clone(vs), matchAnnotColor)
			c, r := deviceColorNeeds(device)
			pages, all := defaultCMYKPages(device)
			return fmt.Sprint(c, r, slices.Sorted(maps.Keys(pages)), all, len(device) < len(vs))
		}, 3*7 + 3},
		{"group-cs", groups, func(vs []compliance.Violation) string {
			return fmt.Sprint(slices.Sorted(maps.Keys(flaggedPages(vs, requiresPageGroup))), slices.Sorted(maps.Keys(flaggedPages(vs, flagsDeviceGroup))))
		}, 2 * 7},
		{"name-utf8", names, func(vs []compliance.Violation) string {
			return fmt.Sprint(slices.ContainsFunc(vs, isNameLengthViolation))
		}, 2},
		{"xmp-schema", schema, func(vs []compliance.Violation) string {
			return fmt.Sprint(xmpSchemaTargets(vs))
		}, 3*4 + 5},
		{"xmp-metadata", xmp, func(vs []compliance.Violation) string {
			return fmt.Sprint(slices.ContainsFunc(vs, namesComponentPacket))
		}, 3},
		{"embedded-compliance", embedded, func(vs []compliance.Violation) string {
			var reads []string
			for _, v := range vs {
				if objNum, path, ok := parseEmbeddedObjectContext(v.Context); ok {
					reads = append(reads, fmt.Sprint(objNum, path))
				}
			}
			slices.Sort(reads)
			return fmt.Sprint(slices.Compact(reads))
		}, 9 + 4*2},
		{"stream-file-keys", keys, func(vs []compliance.Violation) string {
			targets := make(map[int][]string)
			for _, v := range vs {
				objNum, ks, _ := parseStreamKeysContext(v.Context)
				for _, k := range ks {
					if !slices.Contains(targets[objNum], string(k)) {
						targets[objNum] = append(targets[objNum], string(k))
					}
				}
			}
			return fmt.Sprint(targets)
		}, 11 + 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kept := keptPastTheCap(tc.violations)
			if got, want := tc.applyReads(kept), tc.applyReads(tc.violations); got != want {
				t.Errorf("apply reads %s of the kept violations, %s of the whole list", got, want)
			}
			if len(kept) > tc.maxKept {
				t.Errorf("kept %d of %d violations, want at most %d: one of each value apply reads", len(kept), len(tc.violations), tc.maxKept)
			}
		})
	}
}
