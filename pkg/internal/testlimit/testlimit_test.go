package testlimit

import (
	"testing"
	"time"
)

func TestDuration(t *testing.T) {
	for _, tc := range []struct {
		ci   string
		want time.Duration
	}{{"", time.Second}, {"true", 4 * time.Second}} {
		t.Setenv("CI", tc.ci)
		if got := Duration(time.Second); got != tc.want {
			t.Errorf("with CI=%q, Duration(1s) = %v, want %v", tc.ci, got, tc.want)
		}
	}
}
