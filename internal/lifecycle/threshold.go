package lifecycle

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// ThresholdKind is a kind of work that a threshold counts (PROD-LIFE-003).
type ThresholdKind string

// The ThresholdKinds (ARCH-LIFE-005).
const (
	ThresholdProjects ThresholdKind = "projects" // the started Leads
	ThresholdBuild    ThresholdKind = "build"    // the started build Tasks
	ThresholdReview   ThresholdKind = "review"   // the started review Tasks
	ThresholdQA       ThresholdKind = "qa"       // the QA Tasks in Verifying
)

// ThresholdKinds lists every kind in the order that lineup shows them.
var ThresholdKinds = []ThresholdKind{ThresholdProjects, ThresholdBuild, ThresholdReview, ThresholdQA}

// ParseThresholdKind reads a kind as the user types it.
func ParseThresholdKind(s string) (ThresholdKind, error) {
	if k := ThresholdKind(s); slices.Contains(ThresholdKinds, k) {
		return k, nil
	}
	names := make([]string, len(ThresholdKinds))
	for i, k := range ThresholdKinds {
		names[i] = string(k)
	}
	return "", fmt.Errorf("%q is not one of %s", s, strings.Join(names, ", "))
}

// ThresholdOff is the value that turns a threshold off (PROD-LIFE-024).
const ThresholdOff = "off"

// ParseThreshold reads a threshold as the user types it: a whole number of 1
// or more, or off, which is 0 and means no threshold (PROD-LIFE-024).
func ParseThreshold(s string) (int, error) {
	if s == ThresholdOff {
		return 0, nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 1 {
		return n, nil
	}
	return 0, fmt.Errorf("%q is not a whole number of 1 or more, or %s", s, ThresholdOff)
}

// Thresholds is the threshold of each kind of work. A kind that is missing,
// or 0, has no threshold.
type Thresholds map[ThresholdKind]int

// Counts reports whether the kind counts the Task (ARCH-LIFE-005).
func (k ThresholdKind) Counts(t *Task) bool {
	switch k {
	case ThresholdProjects:
		return t.Kind == KindLead && t.Stage.Started()
	case ThresholdBuild:
		return t.Kind == KindBuild && t.Stage.Started()
	case ThresholdReview:
		return t.Kind == KindReview && t.Stage.Started()
	case ThresholdQA:
		return t.Kind == KindQA && t.Stage == Verifying
	}
	return false
}

// OverThresholdError refuses a start at or past a threshold. Count is the
// count before the start.
type OverThresholdError struct {
	Kind      ThresholdKind `json:"kind"`
	Count     int           `json:"count"`
	Threshold int           `json:"threshold"`
}

// Error names the kind and the count, for example "over threshold: build 5/5".
func (e *OverThresholdError) Error() string {
	return fmt.Sprintf("over threshold: %s %d/%d", e.Kind, e.Count, e.Threshold)
}

// thresholdNouns name the work of each kind, many of it.
var thresholdNouns = map[ThresholdKind]string{
	ThresholdProjects: "Projects", ThresholdBuild: "build Tasks", ThresholdReview: "review Tasks", ThresholdQA: "QA Tasks",
}

// Question asks once before a start past the threshold, for example
// "6 build Tasks, threshold 5. Start anyway?" (PROD-LIFE-003).
func (e *OverThresholdError) Question() string {
	return fmt.Sprintf("%d %s, threshold %d. Start anyway?", e.Count+1, thresholdNouns[e.Kind], e.Threshold)
}

// NewBoard is an empty Board with a copy of the thresholds.
func NewBoard(th Thresholds) *Board {
	b := &Board{Thresholds: maps.Clone(th), Tasks: map[string]*Task{}}
	if b.Thresholds == nil {
		b.Thresholds = Thresholds{}
	}
	return b
}

// Count is how much work of the kind the Board holds now.
func (b *Board) Count(k ThresholdKind) int {
	n := 0
	for _, t := range b.Tasks {
		if k.Counts(t) {
			n++
		}
	}
	return n
}

// Check refuses a start of the kind at or past its threshold.
func (b *Board) Check(k ThresholdKind) error {
	n, max := b.Count(k), b.Thresholds[k]
	if max > 0 && n >= max {
		return &OverThresholdError{Kind: k, Count: n, Threshold: max}
	}
	return nil
}
