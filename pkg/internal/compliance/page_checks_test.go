package compliance

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// The checks below run alone over the pages of a document, as a test calls
// them; a validation run runs them in their group's page loop.

// checkContentStreamFormat runs [contentStreamFormatCheck] over the pages of
// vctx.
func checkContentStreamFormat(ctx context.Context, vctx *validationCtx) []Violation {
	var results []Violation
	if c, ok := contentStreamFormatCheck(vctx, &results); ok {
		runPageChecks(ctx, vctx.pages, c)
	}
	return results
}

// checkContentMarking runs [contentMarkingCheck] over the pages of catalog.
func checkContentMarking(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	var results []Violation
	if c, ok := contentMarkingCheck(ctx, doc, catalog, profile, &results); ok {
		runPageChecks(ctx, collectPageContexts(ctx, doc, catalog), c)
	}
	return results
}

// checkMarkedContentLang runs [markedContentLangCheck] over the pages of
// catalog.
func checkMarkedContentLang(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	var results []Violation
	if c, ok := markedContentLangCheck(ctx, doc, profile, &results); ok {
		runPageChecks(ctx, collectPageContexts(ctx, doc, catalog), c)
	}
	return results
}

// checkSpanMarkedContentLang runs [spanMarkedContentLangCheck] over the pages
// of catalog.
func checkSpanMarkedContentLang(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	var results []Violation
	if c, ok := spanMarkedContentLangCheck(ctx, doc, catalog, profile, &results); ok {
		runPageChecks(ctx, collectPageContexts(ctx, doc, catalog), c)
	}
	return results
}

// checkLangRequired runs [langRequiredCheck] over the pages of catalog.
func checkLangRequired(ctx context.Context, doc *document.Document, catalog ast.PdfDict, profile string) []Violation {
	var results []Violation
	runPageChecks(ctx, collectPageContexts(ctx, doc, catalog), langRequiredCheck(ctx, doc, catalog, profile, &results)...)
	return results
}

// checkStructureTreeLangCoverage runs [structureTreeLangCoverageCheck] over
// the pages of catalog.
func checkStructureTreeLangCoverage(ctx context.Context, doc *document.Document, catalog ast.PdfDict, langRule, validRule Rule) []Violation {
	var results []Violation
	runPageChecks(ctx, collectPageContexts(ctx, doc, catalog), structureTreeLangCoverageCheck(ctx, doc, catalog, langRule, validRule, &results)...)
	return results
}
