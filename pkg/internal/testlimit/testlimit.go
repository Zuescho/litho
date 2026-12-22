// Package testlimit bounds the time a test lets an operation take.
//
// Such a test guards against a cost that grows out of proportion with its
// input, which passes its limit many times over. The limit itself is set for a
// developer's machine: a shared CI runner, or the race detector on one, takes a
// few times longer for the same work.
package testlimit

import (
	"os"
	"time"
)

// ciFactor is how much longer a CI runner may take.
const ciFactor = 4

// Duration returns the time a test allows an operation that takes at most d on
// a developer's machine: d there, and [ciFactor] times d where the environment
// variable CI is set, as GitHub Actions sets it.
func Duration(d time.Duration) time.Duration {
	if os.Getenv("CI") != "" {
		return ciFactor * d
	}
	return d
}
