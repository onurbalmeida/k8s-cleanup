package helpers

import (
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	day := 24 * time.Hour
	for in, want := range map[string]time.Duration{
		"30m": 30 * time.Minute, "24h": day, "7d": 7 * day, "2w": 14 * day,
		"1d12h": 36 * time.Hour, "1w2d3h4m": 9*day + 3*time.Hour + 4*time.Minute,
		"1.5d": 36 * time.Hour, " 7d ": 7 * day, "0": 0, "0d": 0, "150ms": 150 * time.Millisecond,
	} {
		got, err := ParseDuration(in)
		if err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "7", "d", "7x", "-1h", "-7d", "7 d", "9999999w"} {
		if got, err := ParseDuration(in); err == nil {
			t.Errorf("ParseDuration(%q) = %v; want error", in, got)
		}
	}
}

func TestValidateKinds(t *testing.T) {
	for _, ok := range [][]string{{"pod"}, {"Pods", " jobs "}} {
		if err := ValidateKinds(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range [][]string{nil, {"pvc"}, {"pod", ""}} {
		if err := ValidateKinds(bad); err == nil {
			t.Errorf("%v: want error", bad)
		}
	}
}
