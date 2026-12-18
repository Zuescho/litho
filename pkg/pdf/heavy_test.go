package pdf

import (
	"runtime/debug"
	"testing"
)

// heavyTests is the slot the tests that composite or rasterise whole
// pages take while they run: each holds a few hundred megabytes alone and
// up to 1.8 GB under the race detector, and two of them beside the
// package's other parallel tests passed 4 GB.
var heavyTests = make(chan struct{}, 1)

// oneHeavyAtATime makes t, a parallel test, wait for [heavyTests] and give
// the slot back when it ends. While t holds it, the collector runs at a
// quarter of the live heap rather than at all of it: the heap, and the race
// detector's shadow of it, stay near what the tests hold. t starts no
// parallel subtest: one would wait for a slot of -parallel that the tests
// waiting here hold.
func oneHeavyAtATime(t *testing.T) {
	t.Helper()
	heavyTests <- struct{}{}
	gc := debug.SetGCPercent(25)
	t.Cleanup(func() {
		debug.SetGCPercent(gc)
		<-heavyTests
	})
}
