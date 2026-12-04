//go:build !race

package odt

// raceEnabled reports a build with the race detector, whose instrumentation
// allocates past what the builder itself holds.
const raceEnabled = false
