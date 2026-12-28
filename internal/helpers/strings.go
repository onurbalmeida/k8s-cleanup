package helpers

import (
	"errors"
	"fmt"
	"strings"
)

func normalizeKind(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.TrimSuffix(s, "s")
}

func HasKind(kinds []string, k string) bool {
	nk := normalizeKind(k)
	for _, x := range kinds {
		if normalizeKind(x) == nk {
			return true
		}
	}
	return false
}

// ValidateKinds rejects empty lists and kinds that are not supported, so a typo
// does not silently result in nothing being cleaned up.
func ValidateKinds(kinds []string) error {
	if len(kinds) == 0 {
		return errors.New("at least one kind is required (pod, job)")
	}
	for _, k := range kinds {
		switch normalizeKind(k) {
		case "pod", "job":
		default:
			return fmt.Errorf("unsupported kind %q (supported: pod, job)", k)
		}
	}
	return nil
}

func ParseKV(s string) (string, string) {
	if s == "" {
		return "", ""
	}
	parts := strings.SplitN(s, "=", 2)
	if len(parts) == 1 {
		return strings.TrimSpace(parts[0]), ""
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
}
