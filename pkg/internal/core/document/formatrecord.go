package document

import (
	"cmp"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// objectFormat is what the record of format violations holds for one object
// beside the instances it keeps: how many of each class it found and does not
// keep, a short list rather than a map since an object holds few classes and
// a document many objects. Its presence marks the object as recorded.
type objectFormat struct {
	dropped []classCount
}

// classCount is a count of the format violations of one class.
type classCount struct {
	class error
	n     int
}

// droppedOf returns the counts of rec as a map, nil when it keeps every
// violation.
func (rec objectFormat) droppedOf() map[error]int {
	if len(rec.dropped) == 0 {
		return nil
	}
	m := make(map[error]int, len(rec.dropped))
	for _, c := range rec.dropped {
		m[c.class] += c.n
	}
	return m
}

// keptViolation is one format violation the record keeps: the object it was
// found in and its place among the object's violations.
type keptViolation struct {
	objNum int
	pos    int
	err    error
}

// compare orders kept violations by object number, then by place: the order
// [Document.FormatViolations] reads them in.
func (k keptViolation) compare(o keptViolation) int {
	return cmp.Or(cmp.Compare(k.objNum, o.objNum), cmp.Compare(k.pos, o.pos))
}

// recordFormatLocked records the violations of objNum: kept, in the order
// the parse found them, and dropped, the counts by class of those it found and
// did not keep ([parser.Parser.WithViolationCap]). The record keeps, for each
// class ([parser.ViolationClass]), the first [limits.MaxViolationsPerRule]
// violations of the document in object-number order and then parse order,
// whatever order the objects are recorded in, and counts every other one on
// its object, so the instances it holds are bounded for the document and its
// counts stay exact. A class answers to one rule of a profile, and a report
// keeps no more of a rule than that bound, so the first ones by class are
// every instance a report shows. The caller holds d.mu.
func (d *Document) recordFormatLocked(objNum int, kept []error, dropped map[error]int) {
	if d.formatViolations == nil {
		d.formatViolations = make(map[int]objectFormat)
	}
	if _, ok := d.formatViolations[objNum]; ok {
		return
	}
	var rec objectFormat
	for _, class := range slices.SortedFunc(maps.Keys(dropped), compareClasses) {
		rec.dropped = append(rec.dropped, classCount{class: class, n: dropped[class]})
	}
	d.formatViolations[objNum] = rec
	for pos, v := range kept {
		d.keepFormatLocked(keptViolation{objNum: objNum, pos: pos, err: v})
	}
}

// keepFormatLocked keeps k among the first violations of its class, or
// counts it, or the last one it displaces, on its object.
func (d *Document) keepFormatLocked(k keptViolation) {
	class := parser.ViolationClass(k.err)
	if d.formatKept == nil {
		d.formatKept = make(map[error][]keptViolation)
	}
	list := d.formatKept[class]
	i, _ := slices.BinarySearchFunc(list, k, keptViolation.compare)
	if len(list) >= limits.MaxViolationsPerRule {
		if i == len(list) {
			d.countDroppedLocked(k.objNum, class)
			return
		}
		last := list[len(list)-1]
		list = list[:len(list)-1]
		d.countDroppedLocked(last.objNum, class)
	}
	d.formatKept[class] = slices.Insert(list, i, k)
}

// countDroppedLocked counts one violation of class on objNum's record.
func (d *Document) countDroppedLocked(objNum int, class error) {
	rec := d.formatViolations[objNum]
	for i := range rec.dropped {
		if rec.dropped[i].class == class {
			rec.dropped[i].n++
			return
		}
	}
	rec.dropped = append(rec.dropped, classCount{class: class, n: 1})
	d.formatViolations[objNum] = rec
}

// compareClasses orders classes by their message, so that a record lists its
// counts in the same order whatever order a map handed them in.
func compareClasses(a, b error) int {
	return cmp.Compare(errorText(a), errorText(b))
}

// errorText returns err's message, "" for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// keptFormatLocked returns the violations the record keeps for objNum, in
// the order the parse found them. The caller holds d.mu.
func (d *Document) keptFormatLocked(objNum int) []error {
	var kept []keptViolation
	for _, list := range d.formatKept {
		i, _ := slices.BinarySearchFunc(list, objNum, func(k keptViolation, n int) int { return cmp.Compare(k.objNum, n) })
		for ; i < len(list) && list[i].objNum == objNum; i++ {
			kept = append(kept, list[i])
		}
	}
	slices.SortFunc(kept, keptViolation.compare)
	out := make([]error, len(kept))
	for i, k := range kept {
		out[i] = k.err
	}
	return out
}

// formatViolationsLocked returns every violation the record keeps, ordered by
// object number, then by the order the object's parse found them. The caller
// must hold d.mu.
func (d *Document) formatViolationsLocked() []error {
	var all []keptViolation
	for _, list := range d.formatKept {
		all = append(all, list...)
	}
	slices.SortFunc(all, keptViolation.compare)
	out := make([]error, len(all))
	for i, k := range all {
		out[i] = k.err
	}
	return out
}
