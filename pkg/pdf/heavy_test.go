package pdf

import (
	"runtime/debug"
	"sync"
	"testing"
)

// heavyTests holds the slots the tests that composite or rasterise whole
// pages take while they run, two: each holds a few hundred megabytes alone
// and up to 1.8 GB under the race detector, and with no bound on them the
// package passed 4 GB at the default parallelism.
var heavyTests = make(chan struct{}, 2)

// heavyGC counts the tests holding a slot of [heavyTests], and keeps the
// collector's setting from before the first of them took one.
var heavyGC struct {
	sync.Mutex
	holders int
	percent int
}

// takeHeavySlot makes t, a parallel test, wait for a slot of [heavyTests]
// and give it back when it ends. While any test holds a slot, the collector
// runs at a quarter of the live heap rather than at all of it: the heap, and
// the race detector's shadow of it, stay near what the tests hold. t starts
// no parallel subtest: one would wait for a slot of -parallel that the tests
// waiting here hold.
func takeHeavySlot(t *testing.T) {
	t.Helper()
	heavyTests <- struct{}{}
	heavyGC.Lock()
	if heavyGC.holders == 0 {
		heavyGC.percent = debug.SetGCPercent(25)
	}
	heavyGC.holders++
	heavyGC.Unlock()
	t.Cleanup(func() {
		heavyGC.Lock()
		heavyGC.holders--
		if heavyGC.holders == 0 {
			debug.SetGCPercent(heavyGC.percent)
		}
		heavyGC.Unlock()
		<-heavyTests
	})
}
