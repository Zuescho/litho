// Package formcalc runs the calculation scripts of an interactive form (ISO
// 32000-1, 12.6.3, Table 196; 12.6.4.16) in an interpreter of its own, with a
// bounded cost.
//
// A calculation script is JavaScript a stranger's document carries. The
// interpreter runs the part of the language calculation scripts use:
// declarations, functions and closures, the statements of structured
// programming, the operators, objects and arrays, the conversions of ECMA-262,
// and a small library (Math, Number, String, parseInt, parseFloat, the string,
// number and array methods that take no regular expression), over a [Form]:
// the fields getField hands out, event.value and event.target, and the
// functions of Acrobat's AForm.js calculations call (AFSimple_Calculate,
// AFMakeNumber, AFSimple, AFMakeArrayFromList). A script that
// uses anything else (a regular expression, a class, a generator, a getter, a
// label, destructuring, eval) does not run: it fails as a script that throws
// does.
//
// Every step is counted against one step budget for the whole run, the text a
// step reads counted by its length, and the caller's context is polled every
// few hundred steps; every value the scripts create is charged, before it is
// made, to one memory budget for the whole run. No call of the interpreter
// runs work it does not count, so its cost has a bound whatever the script:
// the step budget in work, the memory budget in memory, and its call and
// nesting limits in stack. Neither budget reads a clock: a script stops at the
// same step on every machine. The interpreter starts no goroutine.
package formcalc
