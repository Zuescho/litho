//go:build !race

package pdf

// raceEnabled reports a build with the race detector, which holds
// memory of its own beside the heap.
const raceEnabled = false
