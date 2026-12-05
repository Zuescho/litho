//go:build !race

package docx

// raceEnabled reports a build with the race detector, whose instrumentation
// allocates past what the converter itself holds.
const raceEnabled = false
