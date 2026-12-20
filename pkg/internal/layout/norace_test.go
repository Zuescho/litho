//go:build !race

package layout

// raceEnabled reports a build with the race detector, which drops some of
// the objects a sync.Pool is given back and so adds allocations to the
// counts a test weighs.
const raceEnabled = false
