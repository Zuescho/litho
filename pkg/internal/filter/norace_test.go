//go:build !race

package filter

// raceEnabled reports a build with the race detector, under which a decoder
// allocates more of its own than the tests that measure allocation allow.
const raceEnabled = false
