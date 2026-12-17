package compliance

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// maxRuleInstances caps the violations of one rule a validation run keeps:
// [limits.MaxViolationsPerRule], which says why, and which bounds the record
// of format violations the checks read the same way.
const maxRuleInstances = limits.MaxViolationsPerRule

// maxKeptViolations caps the violations a validation run keeps beyond the
// first of each rule. Anti-DoS guard, not spec-mandated: [maxRuleInstances]
// bounds one rule, and this bounds a document that fails a hundred rules a
// hundred times each. The first violation of every failing rule is kept past
// it, so no failing rule goes unlisted, and the rule tables bound how many
// those are.
const maxKeptViolations = 10_000

// InstanceClass tells, for a caller of a validation that reads more of a
// violation than its rule, which violations past [maxRuleInstances] it needs
// kept. It returns "" for a violation the caller reads nothing of beyond its
// rule, and otherwise a class: the run keeps the first violation of each rule
// and class, past the cap, so the caller reads every class it would have read
// in the whole list. It must be safe for concurrent use.
type InstanceClass func(Violation) string

// maxClassMemo caps the classes a sink or a run remembers by rule and
// context, so a class is asked once per distinct pair. Anti-DoS guard, not
// spec-mandated: the contexts of a rule's violations repeat (a heading out of
// order, an operator undefined, a page painting a device colour), while a
// document whose every violation names its own object would fill an unbounded
// memo with as many entries as violations. Past it, a class is asked anew for
// each violation. At a few hundred bytes a pair, the memo holds at most a few
// tens of MiB.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100171.pdf: its 749180 violations at PDF/A-2b
//     read 5301 distinct pairs.
const maxClassMemo = 1 << 16

type instanceClassKey struct{}

// WithInstanceClass returns ctx under which a validation keeps, past
// [maxRuleInstances], the first violation of each rule and class classOf
// names. A run under it builds every violation it finds, which it needs to
// classify, and keeps only what the class asks: the memory it holds still
// grows with the classes, not with the violations.
func WithInstanceClass(ctx context.Context, classOf InstanceClass) context.Context {
	return context.WithValue(ctx, instanceClassKey{}, classOf)
}

func instanceClassFrom(ctx context.Context) InstanceClass {
	classOf, _ := ctx.Value(instanceClassKey{}).(InstanceClass)
	return classOf
}

type runTallyKey struct{}

// runTally counts, per rule, the violations the checks of one validation run
// found and did not build (see [violationSink]). It is safe for concurrent
// use: the check groups run on goroutines of their own.
type runTally struct {
	mu      sync.Mutex
	dropped map[Rule]int
}

// withRunTally returns ctx carrying a new tally for one validation run. A run
// nested in another, the validation of an embedded PDF, counts in its own.
func withRunTally(ctx context.Context) (context.Context, *runTally) {
	t := &runTally{}
	return context.WithValue(ctx, runTallyKey{}, t), t
}

func (t *runTally) add(dropped map[Rule]int) {
	if len(dropped) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dropped == nil {
		t.dropped = make(map[Rule]int, len(dropped))
	}
	for rule, n := range dropped {
		t.dropped[rule] += n
	}
}

func (t *runTally) droppedOf(rule Rule) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dropped[rule]
}

// classSeen names one class of one rule a run or a sink has kept.
type classSeen struct {
	rule  Rule
	class string
}

// classMemo asks an [InstanceClass] once for each distinct rule and context,
// up to [maxClassMemo] pairs. It belongs to one goroutine.
type classMemo struct {
	classOf InstanceClass
	memo    map[classSeen]string
}

func (m *classMemo) class(v Violation) string {
	k := classSeen{v.Rule, v.Context}
	if c, ok := m.memo[k]; ok {
		return c
	}
	c := m.classOf(v)
	if len(m.memo) < maxClassMemo {
		if m.memo == nil {
			m.memo = make(map[classSeen]string)
		}
		m.memo[k] = c
	}
	return c
}

// keepsClass reports whether v, past the cap of its rule, is the first of its
// class seen keeps, and records it there.
func (m *classMemo) keepsClass(v Violation, seen *map[classSeen]bool) bool {
	if m.classOf == nil {
		return false
	}
	class := m.class(v)
	if class == "" || (*seen)[classSeen{v.Rule, class}] {
		return false
	}
	if *seen == nil {
		*seen = make(map[classSeen]bool)
	}
	(*seen)[classSeen{v.Rule, class}] = true
	return true
}

// violationSink collects the violations a check states one per element,
// operator or object, and keeps as many as the run would: the first
// [maxRuleInstances] of each rule, and, under [WithInstanceClass], the first
// of each class past them. It counts the others into the run's tally without
// building them. Keeping each rule's first violations here keeps the first
// ones of the whole run (see [boundViolations]): the run keeps a rule's first
// violations in the order the checks state them, which the sink's are the
// first of. Outside a validation run (a test calling a check directly), it
// keeps every violation. A sink belongs to one goroutine.
type violationSink struct {
	tally   *runTally
	classes classMemo
	kept    map[Rule]int
	dropped map[Rule]int
	seen    map[classSeen]bool
	// out receives the violations the sink keeps.
	out *[]Violation
}

func newViolationSink(ctx context.Context) *violationSink {
	tally, _ := ctx.Value(runTallyKey{}).(*runTally)
	return &violationSink{tally: tally, classes: classMemo{classOf: instanceClassFrom(ctx)}, out: new([]Violation)}
}

// full reports whether the sink keeps no more violations of rule unless
// their class asks for it.
func (s *violationSink) full(rule Rule) bool {
	return s.tally != nil && s.kept[rule] >= maxRuleInstances
}

// skips reports whether the sink counts a violation of rule without keeping
// it, whatever its context: the rule is past the cap and no class asks for
// more. A check that builds a context beyond a format asks it first, and
// counts the violation with [violationSink.drop].
func (s *violationSink) skips(rule Rule) bool {
	return s.full(rule) && s.classes.classOf == nil
}

// add keeps or counts each of vs.
func (s *violationSink) add(vs ...Violation) {
	for _, v := range vs {
		s.keep(v)
	}
}

// addf states a violation of rule whose context is format applied to args. A
// violation the sink would not keep is counted and its context never
// formatted.
func (s *violationSink) addf(rule Rule, format string, args ...any) {
	if s.skips(rule) {
		s.drop(rule)
		return
	}
	s.keep(Violation{Rule: rule, Context: fmt.Sprintf(format, args...)})
}

// addValuesf is [violationSink.addf] for a violation whose message states
// values.
func (s *violationSink) addValuesf(rule Rule, values []any, format string, args ...any) {
	if s.skips(rule) {
		s.drop(rule)
		return
	}
	s.keep(Violation{Rule: rule, Context: fmt.Sprintf(format, args...), values: values})
}

// addLocatedf is [violationSink.addValuesf] for a violation located at where
// ([locatedAt]).
func (s *violationSink) addLocatedf(rule Rule, values []any, where, format string, args ...any) {
	if s.skips(rule) {
		s.drop(rule)
		return
	}
	s.keep(Violation{Rule: rule, Context: fmt.Sprintf(format, args...), values: values, where: where, located: true})
}

// keep keeps v while its rule is under the cap, then the first violation of
// each class past it, and counts the others. A class kept under the cap may
// be kept once more past it, which the run's bound drops again.
func (s *violationSink) keep(v Violation) {
	switch {
	case !s.full(v.Rule):
		if s.tally != nil {
			if s.kept == nil {
				s.kept = make(map[Rule]int)
			}
			s.kept[v.Rule]++
		}
		*s.out = append(*s.out, v)
	case s.classes.keepsClass(v, &s.seen):
		*s.out = append(*s.out, v)
	default:
		s.drop(v.Rule)
	}
}

// dropN counts n violations of rule without keeping them.
func (s *violationSink) dropN(rule Rule, n int) {
	if n <= 0 {
		return
	}
	if s.dropped == nil {
		s.dropped = make(map[Rule]int)
	}
	s.dropped[rule] += n
}

func (s *violationSink) drop(rule Rule) {
	if s.dropped == nil {
		s.dropped = make(map[Rule]int)
	}
	s.dropped[rule]++
}

// keptAndDropped returns the violations the sink kept and, per rule, how many
// it dropped, without counting them into the run's tally: for a finding the
// run reports later, as many times as it reaches it (see [reachedFindings]),
// which counts them then with [countDropped].
func (s *violationSink) keptAndDropped() ([]Violation, map[Rule]int) {
	dropped := s.dropped
	s.dropped = nil
	return *s.out, dropped
}

// countDropped counts dropped, times over, into the tally of the validation
// run ctx carries.
func countDropped(ctx context.Context, dropped map[Rule]int, times int) {
	tally, _ := ctx.Value(runTallyKey{}).(*runTally)
	if tally == nil || len(dropped) == 0 {
		return
	}
	scaled := make(map[Rule]int, len(dropped))
	for rule, n := range dropped {
		scaled[rule] = n * times
	}
	tally.add(scaled)
}

// violations returns the violations the sink kept, in the order they were
// stated, and counts the ones it dropped into the run's tally. Call it once,
// when the check is done.
func (s *violationSink) violations() []Violation {
	if s.tally != nil {
		s.tally.add(s.dropped)
		s.dropped = nil
	}
	return *s.out
}

// boundViolations returns the violations a run keeps of violations, the
// whole run's in the order its checks stated them: the first
// [maxRuleInstances] of each rule, no more than [maxKeptViolations] past the
// first of each, and, under classOf, the first of each rule and class past
// those. A rule keeps its first violation always, so the set of failing rules
// is the run's. It also returns how many violations of each rule the run
// found, the ones the sinks dropped (tally) included, states on the last
// kept violation of each rule it cut how many it left out
// ([Violation.Omitted]), and logs at Debug each rule it cut.
func boundViolations(violations []Violation, tally *runTally, classOf InstanceClass, logger *slog.Logger) ([]Violation, map[Rule]int) {
	kept := make(map[Rule]int)
	found := make(map[Rule]int)
	last := make(map[Rule]int)
	classes := classMemo{classOf: classOf}
	var seen map[classSeen]bool
	extra := 0
	out := violations[:0]
	for _, v := range violations {
		found[v.Rule]++
		var keep bool
		switch n := kept[v.Rule]; {
		case n == 0:
			keep = true
		case n < maxRuleInstances && extra < maxKeptViolations:
			keep = true
			extra++
		default:
			keep = classes.keepsClass(v, &seen)
		}
		if !keep {
			continue
		}
		kept[v.Rule]++
		last[v.Rule] = len(out)
		out = append(out, v)
	}
	if len(out) < len(violations) {
		// The kept violations leave the array the run gathered them in, which
		// holds as many as it found.
		out = slices.Clone(out)
	}
	for rule := range found {
		found[rule] += tally.droppedOf(rule)
		if found[rule] > kept[rule] {
			out[last[rule]].Omitted = found[rule] - kept[rule]
			logger.Debug("compliance: violations of a rule past the cap",
				"specification", rule.Specification, "clause", rule.Clause, "test", rule.TestNumber,
				"found", found[rule], "kept", kept[rule])
		}
	}
	return out, found
}
