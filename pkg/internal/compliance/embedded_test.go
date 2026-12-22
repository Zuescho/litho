package compliance

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

func TestCheckFileSpecFUF(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("both F and UF present", func(t *testing.T) {
		t.Parallel()
		fs := fileSpecEntry{
			dict:   ast.PdfDict{"F": ast.PdfString("file.pdf"), "UF": ast.PdfString("file.pdf")},
			objNum: 1,
		}
		results := checkFileSpecFUF(ctx, nopDoc(), fs, 2)
		if len(results) != 0 {
			t.Errorf("expected no violations, got %d: %v", len(results), results)
		}
	})

	t.Run("missing F", func(t *testing.T) {
		t.Parallel()
		fs := fileSpecEntry{
			dict:   ast.PdfDict{"UF": ast.PdfString("file.pdf")},
			objNum: 2,
		}
		results := checkFileSpecFUF(ctx, nopDoc(), fs, 3)
		if len(results) == 0 {
			t.Error("expected violation for missing /F key")
		}
	})

	t.Run("missing UF", func(t *testing.T) {
		t.Parallel()
		fs := fileSpecEntry{
			dict:   ast.PdfDict{"F": ast.PdfString("file.pdf")},
			objNum: 3,
		}
		results := checkFileSpecFUF(ctx, nopDoc(), fs, 4)
		if len(results) == 0 {
			t.Error("expected violation for missing /UF key")
		}
	})

	t.Run("both missing", func(t *testing.T) {
		t.Parallel()
		fs := fileSpecEntry{
			dict:   ast.PdfDict{},
			objNum: 4,
		}
		results := checkFileSpecFUF(ctx, nopDoc(), fs, 2)
		if len(results) == 0 {
			t.Error("expected violation for both /F and /UF missing")
		}
	})
}

func TestCheckAFRelationship(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Objects 2-6 back the indirect-reference cases; object 99 is absent to
	// exercise dangling references.
	doc, _ := objsDocPDF(t,
		"<< /Type /Catalog >>",
		"/C2PA_Manifest",
		"/ADBE_Contact_Private",
		"/Custom_Rel",
		"null",
		"(Source)",
	)

	t.Run("part 2 skips check", func(t *testing.T) {
		t.Parallel()
		fs := fileSpecEntry{dict: ast.PdfDict{}, objNum: 1}
		results := checkAFRelationship(ctx, doc, fs, 2)
		if len(results) != 0 {
			t.Errorf("expected no violations for part 2, got %d: %v", len(results), results)
		}
	})

	parts := []struct {
		name     string
		part     int
		wantRule Rule
	}{
		{"part 3", 3, Rule_19005_3_6_8_t03},
		{"part 4", 4, Rule_19005_4_6_9_t04},
	}

	cases := []struct {
		name        string
		dict        ast.PdfDict
		wantContext string // empty means no violation expected
	}{
		// Standard ISO 32000-2 §14.13 values.
		{"standard Source", ast.PdfDict{"AFRelationship": ast.PdfName("Source")}, ""},
		{"standard Data", ast.PdfDict{"AFRelationship": ast.PdfName("Data")}, ""},
		{"standard Unspecified", ast.PdfDict{"AFRelationship": ast.PdfName("Unspecified")}, ""},
		// Registered second-class (ISO 32000-2 Annex E) and custom names.
		{"second-class C2PA_Manifest", ast.PdfDict{"AFRelationship": ast.PdfName("C2PA_Manifest")}, ""},
		{"second-class ADBE_Contact_Private", ast.PdfDict{"AFRelationship": ast.PdfName("ADBE_Contact_Private")}, ""},
		{"custom name", ast.PdfDict{"AFRelationship": ast.PdfName("Custom_Rel")}, ""},
		{"indirect ref to C2PA_Manifest", ast.PdfDict{"AFRelationship": ast.PdfIndirectRef{ObjectNum: 2}}, ""},
		{"indirect ref to ADBE_Contact_Private", ast.PdfDict{"AFRelationship": ast.PdfIndirectRef{ObjectNum: 3}}, ""},
		{"indirect ref to custom name", ast.PdfDict{"AFRelationship": ast.PdfIndirectRef{ObjectNum: 4}}, ""},
		// Empty PDF name `/` (ISO 32000-1 §7.3.5); passes veraPDF 1.30.0.
		{"empty name", ast.PdfDict{"AFRelationship": ast.PdfName("")}, ""},
		// Absent, null (ISO 32000-1 §7.3.7), undefined ref (7.3.10), and non-name types.
		{"absent key", ast.PdfDict{}, "missing AFRelationship key"},
		{"direct null", ast.PdfDict{"AFRelationship": ast.PdfNull{}}, "missing AFRelationship key"},
		{"indirect ref to null", ast.PdfDict{"AFRelationship": ast.PdfIndirectRef{ObjectNum: 5}}, "missing AFRelationship key"},
		{"dangling ref", ast.PdfDict{"AFRelationship": ast.PdfIndirectRef{ObjectNum: 99}}, "missing AFRelationship key"},
		{"string value", ast.PdfDict{"AFRelationship": ast.PdfString("Source")}, "AFRelationship is not a name"},
		{"indirect ref to string", ast.PdfDict{"AFRelationship": ast.PdfIndirectRef{ObjectNum: 6}}, "AFRelationship is not a name"},
		{"int value", ast.PdfDict{"AFRelationship": ast.PdfInt(1)}, "AFRelationship is not a name"},
		{"array value", ast.PdfDict{"AFRelationship": ast.PdfArray{ast.PdfName("Source")}}, "AFRelationship is not a name"},
	}

	for _, p := range parts {
		for _, tc := range cases {
			t.Run(p.name+" "+tc.name, func(t *testing.T) {
				t.Parallel()
				fs := fileSpecEntry{dict: tc.dict, objNum: 10}
				results := checkAFRelationship(ctx, doc, fs, p.part)
				if tc.wantContext == "" {
					if len(results) != 0 {
						t.Errorf("expected no violations, got %d: %v", len(results), results)
					}
					return
				}
				if len(results) != 1 {
					t.Fatalf("expected 1 violation, got %d: %v", len(results), results)
				}
				if results[0].Rule != p.wantRule {
					t.Errorf("rule = %s/%s/t%d, want %s/%s/t%d",
						results[0].Rule.Specification, results[0].Rule.Clause, results[0].Rule.TestNumber,
						p.wantRule.Specification, p.wantRule.Clause, p.wantRule.TestNumber)
				}
				if !strings.Contains(results[0].Context, tc.wantContext) {
					t.Errorf("context %q does not contain %q", results[0].Context, tc.wantContext)
				}
			})
		}
	}

	t.Run("part 4 filespec without EF skips 6.9 t4", func(t *testing.T) {
		t.Parallel()
		plainDoc, catalog := objsDocPDF(t,
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
			"<< /Type /Filespec /F (external.pdf) >>",
		)

		got4 := checkEmbeddedGroup(ctx, buildValidationCtx(ctx, plainDoc, catalog, "PDF/A-4"))
		if hasRule(got4, Rule_19005_4_6_9_t04) {
			t.Errorf("part 4 filespec without /EF must not fire 6.9 t4, got %v", got4)
		}

		got3 := checkEmbeddedGroup(ctx, buildValidationCtx(ctx, plainDoc, catalog, "PDF/A-3b"))
		if !hasRule(got3, Rule_19005_3_6_8_t03) {
			t.Errorf("part 3 filespec without /EF must fire 6.8 t3, got %v", got3)
		}
	})
}

func TestResolveNamesDict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("missing Names key", func(t *testing.T) {
		t.Parallel()
		catalog := ast.PdfDict{}
		_, has := resolveNamesDict(ctx, nopDoc(), catalog)
		if has {
			t.Error("expected has=false when /Names missing")
		}
	})

	t.Run("Names present", func(t *testing.T) {
		t.Parallel()
		catalog := ast.PdfDict{
			"Names": ast.PdfDict{"EmbeddedFiles": ast.PdfNull{}},
		}
		d, has := resolveNamesDict(ctx, nopDoc(), catalog)
		if !has {
			t.Error("expected has=true when /Names present")
		}
		if d == nil {
			t.Error("expected non-nil dict")
		}
	})
}

// TestCheckCatalogAF_Part3Scope pins the PDF/A-3 §6.8 t4 scope: every
// /Type /Filespec dict must be associated through the catalog /AF array,
// whether or not it carries /EF or /AFRelationship. A plain filespec with
// neither key is still a file specification, so part 3 requires its
// association. PDF/A-4 narrows the rule to embedded files that carry an
// /AFRelationship, so a loose filespec stays exempt there.
func TestCheckCatalogAF_Part3Scope(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	loose := fileSpecEntry{dict: ast.PdfDict{"F": ast.PdfString("x.pdf")}, objNum: 20}

	got3 := checkCatalogAF(ctx, nopDoc(), ast.PdfDict{}, []fileSpecEntry{loose}, 3)
	if len(got3) == 0 {
		t.Error("part 3: loose filespec without /AF association must fail t4")
	}

	got4 := checkCatalogAF(ctx, nopDoc(), ast.PdfDict{}, []fileSpecEntry{loose}, 4)
	if len(got4) != 0 {
		t.Errorf("part 4: loose filespec stays exempt, got %v", got4)
	}
}

// TestCheckCatalogAF_Part4NullAFRelationship pins that the PDF/A-4 branch of
// [checkCatalogAF] treats null (ISO 32000-1, 7.3.7), undefined (7.3.10), and
// non-name /AFRelationship entries as absent rather than declared.
func TestCheckCatalogAF_Part4NullAFRelationship(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	doc, _ := objsDocPDF(t,
		"<< /Type /Catalog >>",
		"null",
	)

	cases := []struct {
		name      string
		val       ast.PdfObject
		wantCount int
	}{
		{"direct null", ast.PdfNull{}, 0},
		{"indirect null", ast.PdfIndirectRef{ObjectNum: 2}, 0},
		{"dangling ref", ast.PdfIndirectRef{ObjectNum: 99}, 0},
		{"non-name string", ast.PdfString("Source"), 0},
		{"valid second-class name", ast.PdfName("C2PA_Manifest"), 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fs := fileSpecEntry{
				dict:   ast.PdfDict{"AFRelationship": tc.val},
				objNum: 20,
				hasEF:  true,
			}
			got := checkCatalogAF(ctx, doc, ast.PdfDict{}, []fileSpecEntry{fs}, 4)
			if len(got) != tc.wantCount {
				t.Errorf("checkCatalogAF(part=4) returned %d violations (%v), want %d", len(got), got, tc.wantCount)
			}
		})
	}
}
