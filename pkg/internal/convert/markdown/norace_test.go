//go:build !race

package markdown

// raceEnabled reports a build with the race detector, whose instrumentation
// allocates past what the parser itself holds.
const raceEnabled = false
