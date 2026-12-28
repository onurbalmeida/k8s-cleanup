// Package report aggregates the outcome of a cleanup run.
package report

import (
	"fmt"
	"sort"
	"strings"
)

// Counts holds the totals of a run, or of one kind/state group.
type Counts struct {
	Candidates  int `json:"candidates"`
	Deleted     int `json:"deleted"`
	AlreadyGone int `json:"alreadyGone"`
	Errors      int `json:"errors"`
	// Skipped candidates were left alone: over --max-deletions or interrupted.
	Skipped int `json:"skipped"`
}

// Summary is the result of a run. Groups is keyed by "kind/State".
type Summary struct {
	DryRun bool `json:"dryRun"`
	Counts
	Groups map[string]Counts `json:"groups"`
	// Error is set when the run itself failed, e.g. the scan was forbidden.
	Error string `json:"error,omitempty"`
}

func New(dryRun bool) *Summary {
	return &Summary{DryRun: dryRun, Groups: map[string]Counts{}}
}

// Update applies f to the totals and to the kind/state group.
func (s *Summary) Update(kind, state string, f func(*Counts)) {
	f(&s.Counts)
	key := kind + "/" + state
	g := s.Groups[key]
	f(&g)
	s.Groups[key] = g
}

// Failed reports whether anything went wrong during the run.
func (s *Summary) Failed() bool { return s.Error != "" || s.Errors > 0 }

// Changed reports whether resources were deleted, or would be in a dry-run.
func (s *Summary) Changed() bool {
	if s.DryRun {
		return s.Candidates > s.Skipped
	}
	return s.Deleted > 0
}

// Text renders the summary for humans.
func (s *Summary) Text() string {
	var b strings.Builder
	if s.DryRun {
		fmt.Fprintf(&b, "k8s-cleanup (dry-run): %d would be deleted", s.Candidates-s.Skipped)
	} else {
		fmt.Fprintf(&b, "k8s-cleanup: %d deleted, %d already gone, %d errors", s.Deleted, s.AlreadyGone, s.Errors)
	}
	fmt.Fprintf(&b, ", %d skipped (%d candidates)", s.Skipped, s.Candidates)
	keys := make([]string, 0, len(s.Groups))
	for k := range s.Groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		g := s.Groups[k]
		fmt.Fprintf(&b, "\n• %s: %d candidates, %d deleted, %d errors, %d skipped", k, g.Candidates, g.Deleted, g.Errors, g.Skipped)
	}
	if s.Error != "" {
		fmt.Fprintf(&b, "\nError: %s", s.Error)
	}
	return b.String()
}
