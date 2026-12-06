package lifecycle

import "testing"

// PROD-LIFE-024: a threshold is a whole number of 1 or more, or off, which
// is no threshold.
func TestParseThresholdTakesANumberOrOff(t *testing.T) {
	for in, want := range map[string]int{"off": 0, "1": 1, "6": 6} {
		if got, err := ParseThreshold(in); err != nil || got != want {
			t.Errorf("ParseThreshold(%q) = %d %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"0", "-1", "x", "Off", "", "2.5"} {
		if got, err := ParseThreshold(in); err == nil {
			t.Errorf("ParseThreshold(%q) = %d, want an error", in, got)
		}
	}
}
