package compliance

import "context"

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
