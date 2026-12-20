package annotation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/formcalc"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxCalculationSteps bounds the work the calculation scripts of one document
// do, its document-level scripts included, in the steps of [formcalc]'s
// interpreter. It is an anti-DoS guard, not spec-mandated: a script is a
// program, and `while(true){}` in a field's calculate action (ISO 32000-1,
// 12.6.3, Table 196) ran until the process ended, whatever the caller's
// context said. A step count, not a clock, so whether a form's values compute
// depends on the form alone, never on the machine or its load. A real
// calculation is arithmetic over a few fields in a few hundred steps, so
// [formcalc.MaxSteps], about a second of the slowest steps, is far above any
// form's.
//
// # Corpus evidence
//
//   - pdfjs: 15 documents run calculations; the most steps one takes is
//     3,092 (issue18801.pdf), and the next 863 (issue13132.pdf).
const maxCalculationSteps = formcalc.MaxSteps

// maxCalculationErrorText bounds the bytes of the reasons one
// [runCalculations] reports, the text of every field's reason summed. It is a
// memory guard, not spec-mandated: a reason quotes what the document gives, a
// thrown message or a field name, each cut to [warn.MaxShown] bytes, and a
// form of many failing fields would otherwise make the reasons as long as
// itself. A real form reports a few reasons of under a hundred bytes each, so
// 1 MiB is far above any. Past it, a field reports [reasonLeftOut], one
// shared text.
const maxCalculationErrorText = 1 << 20

// reasonBudget is the reason of every field whose calculation was due when
// the calculations of the form spent their budget. It names no script: which
// one was running when the budget ran out is no help to the reader, who
// learns that the form's scripts as a whole do too much.
const reasonBudget = "the form's calculations spent their budget of 50,000,000 steps and 32 MiB, and no computed value is kept"

// reasonLeftOut is the reason of a field whose calculation failed once the
// reasons of the form hold [maxCalculationErrorText] bytes.
const reasonLeftOut = "the calculation failed; its reason is left out, as the reasons of this form passed 1 MiB"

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
// document stores it, and the reasons runCalculations returns, keyed by field
// name, say why. A script that leaves event.value empty, null or undefined
// keeps the stored value too, and is no failure. A document-level script that
// fails is skipped and reported nowhere: a field script that needed what it
// declares fails on its own and says so. The scripts run under the caller's
// context, [maxCalculationSteps] and the memory budget:
//
//   - A done context returns its error, as every other walk of the document
//     does: the caller asked to stop.
//   - A spent budget, of steps or of memory, discards every computed value,
//     gives every field run lists [reasonBudget] and returns no error. The
//     values the document stores are still the form's, and a script that
//     runs too long must not deny the caller the fields themselves, which is
//     what listing a form is for. Keeping the values computed before the
//     budget ran out, or the reasons of the scripts that failed before it,
//     would hand the caller half a calculation.
func runCalculations(ctx context.Context, doc *document.Document, scripts map[string]string, run, terminals []string, formData map[string]string) (map[string]string, error) {
	if len(scripts) == 0 {
		return nil, nil
	}

	values := maps.Clone(formData)
	in := formcalc.New(maxCalculationSteps, formcalc.NewForm(terminals, values))
	reasons := calculationReasons{byName: map[string]string{}}

	// stopped reports whether err ends the run, and the reasons and the error
	// to return for it: the caller's error, or every field's budget reason
	// for a spent budget.
	stopped := func(err error) (bool, map[string]string, error) {
		switch {
		case err == nil:
			return false, nil, nil
		case ctx.Err() != nil:
			return true, nil, fmt.Errorf("running form calculations: %w", ctx.Err())
		case errors.Is(err, formcalc.ErrBudget):
			doc.Logger.Debug("form calculations spent their budget; keeping the stored values",
				slog.Uint64("steps", maxCalculationSteps), slog.Int("memory", formcalc.MaxMemory), slog.Any("err", err))
			spent := make(map[string]string, len(run))
			for _, name := range run {
				if _, ok := scripts[name]; ok {
					spent[name] = reasonBudget
				}
			}
			return true, spent, nil
		}
		return false, nil, nil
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
		if halt, spent, err := stopped(in.Run(ctx, script)); halt {
			return spent, err
		}
	}

	for _, name := range run {
		if _, ok := scripts[name]; !ok {
			continue
		}
		if halt, spent, err := stopped(in.SetEvent()); halt {
			return spent, err
		}
		if halt, spent, err := stopped(in.SetEventTarget(name)); halt {
			return spent, err
		}
		runErr := in.Run(ctx, scripts[name])
		if halt, spent, err := stopped(runErr); halt {
			return spent, err
		}
		if runErr != nil {
			reasons.add(name, runErr)
			continue
		}
		if !in.EventValueSet() {
			continue
		}
		v, err := in.EventValue(ctx)
		if halt, spent, err := stopped(err); halt {
			return spent, err
		}
		if err != nil {
			reasons.add(name, err)
			continue
		}
		if v != "" && v != "undefined" {
			values[name] = v
		}
	}

	maps.Copy(formData, values)
	return reasons.byName, nil
}

// calculationReasons collects the reasons of the calculations of one
// [runCalculations] that failed, within [maxCalculationErrorText].
type calculationReasons struct {
	byName map[string]string
	// text counts the bytes of the reasons held, [reasonLeftOut] aside.
	text int
}

// add records why the calculation of the field name failed with err.
func (r *calculationReasons) add(name string, err error) {
	reason := calculationReason(err)
	if r.text+len(reason) > maxCalculationErrorText {
		reason = reasonLeftOut
	} else {
		r.text += len(reason)
	}
	r.byName[name] = reason
}

// calculationReason returns the text of err as a field's reason: at most
// [warn.MaxMessage] bytes of valid UTF-8, with every control, format and line
// or paragraph separator character read as a space, so that a thrown message
// can neither break nor reorder a line of a log. The text of a [formcalc]
// error quotes the script's own texts cut to [warn.MaxShown] bytes, and never
// converts a thrown value the way the script would, so making it runs no
// script code outside the budget.
func calculationReason(err error) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, warn.Message(strings.ToValidUTF8(err.Error(), "\uFFFD")))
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
		return calculationOrder(col.calcScripts, col.names()), nil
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
