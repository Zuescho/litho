package models

import (
	"errors"
	"fmt"
)

// FacturXReport partitions the output of a
// [github.com/gotenberg/litho/pkg/pdf.Reader.ValidateFacturXReport] call into
// hard violations and Schematron advisories. Violations are the PDF/A-3 plus
// hybrid-invoice rule failures that callers must act on; Advisories list
// Schematron rules whose XPath the bundled engine could not evaluate and whose
// verdict is therefore unknown.
//
// Values are immutable once returned; callers may share a FacturXReport
// across goroutines without synchronisation.
type FacturXReport struct {
	// Violations are hard rule failures: PDF/A-3 base, hybrid-invoice
	// AF/XMP/CII checks, and Schematron assertions that fired.
	// JSON leaves them out, an error having no JSON form:
	// [FacturXReport.Structured] gives the violations one.
	Violations []error `json:"-"`
	// Advisories list Schematron rules skipped because the bundled XPath
	// engine does not support the construct the rule uses. Each entry wraps
	// [github.com/gotenberg/litho/pkg/pdf.ErrSchematronRuleSkipped] and names
	// the rule id plus the unsupported construct in its error message.
	// JSON leaves them out: an error has no JSON form.
	Advisories []error `json:"-"`
}

// Structured returns the hard violations as structured [Violation]
// values carrying clause, test number, and severity. Unlike PDF/A and
// PDF/UA, a Factur-X result mixes [SeverityFatal] (PDF/A-3 base and
// fired Schematron asserts) with [SeverityWarning] (soft Schematron
// rules and report notices).
func (rep FacturXReport) Structured() []Violation {
	return toViolations(rep.Violations)
}

// Fatals returns the structured violations whose severity is
// [SeverityFatal]: the failures that make the document non-conformant.
func (rep FacturXReport) Fatals() []Violation {
	return filterBySeverity(rep.Violations, SeverityFatal)
}

// Warnings returns the structured violations whose severity is
// [SeverityWarning]: soft Schematron findings that do not by themselves
// fail conformance.
func (rep FacturXReport) Warnings() []Violation {
	return filterBySeverity(rep.Violations, SeverityWarning)
}

// Severity grades a compliance [Violation]. The token set (Fatal,
// Warning, Info) follows the EN 16931 / Schematron Quality Framework
// convention; it is standards-informed, not a closed vocabulary mandated
// by ISO/IEC 19757-3, whose `@flag` attribute is open-valued.
//
// Only the Factur-X / CII Schematron path produces non-fatal severities
// today, and it distinguishes only Fatal from Warning (Info folds into
// Warning). PDF/A, PDF/UA and WTPDF are binary conformance: every
// violation is Fatal.
// Severity values are immutable and safe for concurrent use.
type Severity int

// Severity levels, ordered most to least serious.
const (
	// SeverityFatal marks a violation that fails conformance.
	SeverityFatal Severity = iota
	// SeverityWarning marks a soft violation: a Schematron assertion the
	// schema author flagged warning/info, or an advisory report firing.
	SeverityWarning
	// SeverityInfo is reserved for purely informational findings. The CII
	// path currently folds info into [SeverityWarning]; no validator emits
	// SeverityInfo yet.
	SeverityInfo
)

// String returns the lowercase severity token ("fatal", "warning", "info").
func (s Severity) String() string {
	switch s {
	case SeverityFatal:
		return "fatal"
	case SeverityWarning:
		return "warning"
	case SeverityInfo:
		return "info"
	default:
		return "unknown"
	}
}

// Violation is a structured compliance violation. It carries the spec
// coordinates (Specification, Clause, TestNumber) and a [Severity]. It
// implements error with the same text as the flat form, so it can be used
// interchangeably.
// Concurrent reads of a value are safe; a write needs synchronization.
//
//nolint:errname // Violation is the domain name; "ViolationError" would be redundant.
type Violation struct {
	// Specification is the ISO standard identifier (e.g. "ISO_19005_1").
	Specification string `json:"specification"`
	// Clause is the standard clause number (e.g. "6.1.2").
	Clause string `json:"clause"`
	// TestNumber identifies the specific test within a clause.
	TestNumber int `json:"testNumber"`
	// Description is the normative requirement text.
	Description string `json:"description"`
	// Message says what failed, in the words of the veraPDF validation
	// profile the rule comes from, with the values found in the document
	// filled in, so that Context need not state them again. It is empty for
	// a rule no veraPDF profile states, and for a rule whose message needs a
	// value the validation does not report.
	Message string `json:"message,omitempty"`
	// Context says where the violation occurred: the page, object,
	// annotation, font, resource name or key path, in the validator's own
	// words. Where Message is empty, or does not state every value found,
	// Context also states the values found there. It is empty for a
	// violation of the document as a whole whose Message states what was
	// found.
	Context string `json:"context"`
	// Severity grades the violation.
	Severity Severity `json:"severity"`
	// Omitted counts the violations of the same rule the validation found
	// past the ones it lists. A validation lists at most 100 violations of
	// a rule, and at most 10,000 in all past the first of each rule, and
	// counts every one: Omitted is set on the last listed violation of a
	// rule that fails more often, and is 0 on every other. Adding 1 plus
	// Omitted over the violations of a rule gives how often it fails.
	Omitted int `json:"omitted,omitempty"`
}

// Error implements the error interface with the same text as the flat
// validation results, so structured and flat forms compare equal: the
// clause and test number, then Message, or Description when Message is
// empty, then Context in brackets when it is not empty, as in
// "clause 6.4 test 6: An ExtGState dictionary contains the ca key (fill
// alpha) with value 0.5 other than 1.0 [page 1, ExtGState H]".
func (v Violation) Error() string {
	text := v.Message
	if text == "" {
		text = v.Description
	}
	if v.Context != "" {
		return fmt.Sprintf("clause %s test %d: %s [%s]", v.Clause, v.TestNumber, text, v.Context)
	}
	return fmt.Sprintf("clause %s test %d: %s", v.Clause, v.TestNumber, text)
}

// structuredViolation is an error that carries a [Violation]: a violation
// of the conformance engine, which [FacturXReport] and [RemediationReport]
// hold as errors.
type structuredViolation interface {
	error
	Structured() Violation
}

// violationOf returns the [Violation] e carries. An error that carries
// none, such as a Schematron advisory, maps to a fatal Violation holding
// its message, so that no information is lost.
func violationOf(e error) Violation {
	if v, ok := errors.AsType[structuredViolation](e); ok {
		return v.Structured()
	}
	return Violation{Description: e.Error(), Severity: SeverityFatal}
}

// toViolations returns the [Violation] each of errs carries, in order.
func toViolations(errs []error) []Violation {
	out := make([]Violation, 0, len(errs))
	for _, e := range errs {
		out = append(out, violationOf(e))
	}
	return out
}

// filterBySeverity returns the [Violation] values errs carry whose
// severity is sev, in order.
func filterBySeverity(errs []error, sev Severity) []Violation {
	var out []Violation
	for _, e := range errs {
		if v := violationOf(e); v.Severity == sev {
			out = append(out, v)
		}
	}
	return out
}

// Unchecked is a kind of part of a document a validation did not look at
// because a limit stopped it, reported through
// [github.com/gotenberg/litho/pkg/pdf.WithUncheckedReport]. The verdict of
// the validation does not count what it did not check: a document with
// Unchecked entries may hold violations no entry of the result lists.
// Concurrent reads of a value are safe; a write needs synchronization.
type Unchecked struct {
	// What says, in a stable sentence, what was not checked and which limit
	// stopped it, such as "forms nested deeper than MaxFormDepth (12) not
	// checked".
	What string `json:"what"`
	// Count is how many times the validation stopped there: a part that
	// several checks read counts once for each.
	Count int `json:"count"`
}
