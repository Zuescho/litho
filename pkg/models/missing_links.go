package models

// MissingLinksReport describes what
// [github.com/gotenberg/litho/pkg/pdf.Writer.AddMissingLinks] did. The Writer
// fills it when it applies the edit: in
// [github.com/gotenberg/litho/pkg/pdf.Writer.WriteTo], or earlier in a
// [github.com/gotenberg/litho/pkg/pdf.Writer.Redact] or a remediation queued
// after AddMissingLinks, since those apply the edits queued before them. Until
// then Applied is false and the other fields are zero.
//
// Values must not be shared across goroutines without synchronization: the
// Writer fills one on the goroutine that calls the method applying the edit, so
// read it after that call returns.
type MissingLinksReport struct {
	// Applied reports whether the Writer applied the edit. It stays false when
	// the call that would apply it failed before reaching it. It says the edit
	// ran, not that the output was written: the applying call's error says
	// that.
	Applied bool `json:"applied"`
	// Added is the number of links added.
	Added int `json:"added"`
	// Skipped is the number of links a tagged document lacks and did not get,
	// as none of its Link structure elements waits for them.
	Skipped int `json:"skipped"`
}
