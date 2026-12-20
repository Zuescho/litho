package html

import (
	"strings"
	"testing"
)

// TestOptions_MediaFeatureErrorNamesTheFirstName pins that options with
// several feature names that are not lowercase fail naming the first in
// byte order, the same one on every call.
func TestOptions_MediaFeatureErrorNamesTheFirstName(t *testing.T) {
	o := Options{MediaFeatures: map[string]string{}}
	for _, n := range []string{"Zeta", "Alpha", "Mu", "Omega", "Beta", "Kappa", "Delta", "Pi"} {
		o.MediaFeatures[n] = "x"
	}
	for range 20 {
		_, err := o.withDefaults()
		if err == nil || !strings.Contains(err.Error(), `"Alpha"`) {
			t.Fatalf("withDefaults() = %v, want an error naming \"Alpha\"", err)
		}
	}
}
