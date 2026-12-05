package annotation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/formcalc"
)

// maxCalculationTime bounds the time the calculation scripts of one document
// run, its document-level scripts included. It is an anti-DoS guard, not
// spec-mandated: a script is a program, and `while(true){}` in a field's
// calculate action (ISO 32000-1, 12.6.3, Table 196) ran until the process
// ended, whatever the caller's context said. A real calculation is arithmetic
// over a few fields that runs in well under a millisecond, so one second is
// far above any form's.
const maxCalculationTime = time.Second

// runCalculations runs the calculation scripts of scripts, keyed by the fully
// qualified name of their field, and sets each field's value in formData to
// what its script computes. A script reads the fields of the form, terminals
// naming its terminal fields, through this.getField(name), whose value it may
// assign, and writes its own field's value to event.value, the part of the
// Acrobat JavaScript API calculations use.
//
// The scripts of the fields run lists run once each, in its order (see
// [calculationRun]); a name without a script is skipped.
//
// The scripts run in [formcalc]'s interpreter, which counts every step and
// every value it makes, in the calling goroutine: nothing a script does
// outlives the call, and a run allocates at most [formcalc.MaxMemory].
//
// The scripts are best effort: one that throws, reads a field or a global
// litho does not provide, or uses what the interpreter does not run (a
// regular expression, a class, a generator), leaves its field's value as the
// document stores it. They run under the caller's context, [maxCalculationTime]
// and the memory budget:
//
//   - A done context returns its error, as every other walk of the document
//     does: the caller asked to stop.
//   - A spent budget, of time or of memory, discards every computed value and
//     returns nil. The values the document stores are still the form's, and a
//     script that runs too long must not deny the caller the fields themselves,
//     which is what listing a form is for. Keeping the values computed before
//     the budget ran out would make the answer depend on how fast the machine
//     ran them.
func runCalculations(ctx context.Context, doc *document.Document, scripts map[string]string, run, terminals []string, formData map[string]string) error {
	if len(scripts) == 0 {
		return nil
	}

	values := maps.Clone(formData)
	in := formcalc.New(time.Now().Add(maxCalculationTime), formcalc.NewForm(terminals, values))

	// stopped reports whether err ends the run, and the error to return for
	// it: the caller's, or nil for a spent budget.
	stopped := func(err error) (bool, error) {
		switch {
		case err == nil:
			return false, nil
		case ctx.Err() != nil:
			return true, fmt.Errorf("running form calculations: %w", ctx.Err())
		case errors.Is(err, formcalc.ErrBudget):
			doc.Logger.Debug("form calculations spent their budget; keeping the stored values",
				slog.Duration("time", maxCalculationTime), slog.Int("memory", formcalc.MaxMemory), slog.Any("err", err))
			return true, nil
		}
		return false, nil
	}

	docScripts, scriptsErr := ExtractDocumentScripts(ctx, doc)
	if scriptsErr != nil {
		// This one is the name-tree walk declining to yield scripts at all,
		// a malformed /Names dictionary or a tree past
		// maxDocumentScriptsSize. Field calculations still run, they just run
		// without the document-level scripts.
		doc.Logger.Debug("extracting document-level JavaScript; continuing without it",
			slog.Any("err", scriptsErr))
	}
	for _, script := range docScripts {
		// A document-level script that fails is skipped: PDF scripts commonly
		// reference globals of a viewer litho does not provide.
		if halt, err := stopped(in.Run(ctx, script)); halt {
			return err
		}
	}

	for _, name := range run {
		if _, ok := scripts[name]; !ok {
			continue
		}
		if halt, err := stopped(in.SetEvent()); halt {
			return err
		}
		if halt, err := stopped(in.SetEventTarget(name)); halt {
			return err
		}
		runErr := in.Run(ctx, scripts[name])
		if halt, err := stopped(runErr); halt {
			return err
		}
		if runErr != nil || !in.EventValueSet() {
			continue
		}
		v, err := in.EventValue(ctx)
		if halt, err := stopped(err); halt {
			return err
		}
		if err != nil {
			continue
		}
		if v != "" && v != "undefined" {
			values[name] = v
		}
	}

	maps.Copy(formData, values)
	return nil
}

// calculationRun returns the names of the fields whose calculate actions
// run, in the order they run, from the scripts the field tree holds and the
// names of its terminal fields in document order.
//
// A form with a calculation order runs the fields its /CO array lists, in its
// order, each once: ISO 32000-1, 12.7.2, Table 218 says /CO defines the order
// in which the fields with calculation actions are recalculated, and 12.6.3,
// Table 196, entry C, defers to it. A field with a calculate action that /CO
// does not list is not recalculated, as Acrobat and PDF.js leave it. One pass
// is what a viewer runs when a value changes: fields that feed each other
// each run once, on the values the pass has reached.
//
// A form without /CO, which ISO 32000-1 makes optional, runs every calculate
// action, in document order and then by name ([calculationOrder]): a
// deliberate leniency toward producers that write calculate actions and no
// order, whose fields would otherwise never compute.
func calculationRun(ctx context.Context, doc *document.Document, acroForm ast.PdfDict, col *fieldCollector) ([]string, error) {
	if len(col.calcScripts) == 0 {
		return nil, nil
	}
	coObj, ok := acroForm["CO"]
	if !ok {
		return calculationOrder(col.calcScripts, col.order), nil
	}
	co, err := document.ResolveArray(ctx, doc, coObj)
	if err != nil {
		doc.Logger.Debug("resolving the calculation order; running no calculation", slog.Any("err", err))
		return nil, nil
	}
	run := make([]string, 0, min(len(co), len(col.calcScripts)))
	listed := make(map[string]bool, len(run))
	for i, item := range co {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("reading the calculation order: %w", err)
			}
		}
		// Table 218 lists indirect references to field dictionaries: a
		// direct entry names no field of the tree.
		ref, ok := item.(ast.PdfIndirectRef)
		if !ok {
			continue
		}
		name, ok := col.objNames[ref.ObjectNum]
		if !ok || listed[name] {
			continue
		}
		if _, ok := col.calcScripts[name]; !ok {
			continue
		}
		listed[name] = true
		run = append(run, name)
	}
	return run, nil
}

// calculationOrder returns the names of scripts as the order argument lists
// them, then the ones it does not list, sorted.
func calculationOrder(scripts map[string]string, order []string) []string {
	names := make([]string, 0, len(scripts))
	listed := make(map[string]bool, len(scripts))
	for _, name := range order {
		if _, ok := scripts[name]; ok && !listed[name] {
			listed[name] = true
			names = append(names, name)
		}
	}
	var rest []string
	for name := range scripts {
		if !listed[name] {
			rest = append(rest, name)
		}
	}
	slices.Sort(rest)
	return append(names, rest...)
}
