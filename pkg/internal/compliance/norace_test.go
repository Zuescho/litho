//go:build !race

package compliance

// raceEnabled reports a build with the race detector, under which a
// validation runs several times slower.
const raceEnabled = false
