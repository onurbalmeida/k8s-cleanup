package helpers

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var dayWeekRe = regexp.MustCompile(`(\d+(?:\.\d+)?)([dw])`)

// ParseDuration extends time.ParseDuration with days ("d") and weeks ("w"),
// which can be combined with the standard units (e.g. "1d12h"). A day is
// always 24 hours. Negative durations are rejected.
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	expanded := dayWeekRe.ReplaceAllStringFunc(s, func(m string) string {
		n, err := strconv.ParseFloat(m[:len(m)-1], 64)
		if err != nil {
			return m
		}
		hours := n * 24
		if m[len(m)-1] == 'w' {
			hours *= 7
		}
		return strconv.FormatFloat(hours, 'f', -1, 64) + "h"
	})
	d, err := time.ParseDuration(expanded)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (examples: 30m, 24h, 7d, 2w, 1d12h)", s)
	}
	if d < 0 {
		return 0, fmt.Errorf("duration %q must not be negative", s)
	}
	return d, nil
}
