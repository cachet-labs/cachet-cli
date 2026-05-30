// Package analytics computes cross-case insight (recurrence, category trends,
// and regressions) from resolved cases and recent failures. All functions are
// pure: they operate on the slices passed in and never touch the filesystem.
package analytics

import (
	"sort"
	"time"

	"github.com/cachet-labs/cachet-cli/internal/core"
)

// FingerprintStat aggregates cases and failures sharing one fingerprint.
type FingerprintStat struct {
	Fingerprint   string
	CaseCount     int
	FailureCount  int
	Category      string
	FirstSeen     time.Time
	LastSeen      time.Time
	AvgConfidence float64
}

// CategoryStat counts resolved cases in a single category.
type CategoryStat struct {
	Category string
	Count    int
}

// Report is the full analytics rollup over a set of cases and failures.
type Report struct {
	TotalCases           int
	TotalFailures        int
	DistinctFingerprints int
	ByCategory           []CategoryStat
	TopRecurring         []FingerprintStat
	Regressions          []FingerprintStat
	AvgConfidence        float64
}

// fpAgg is the mutable per-fingerprint accumulator used during Compute.
type fpAgg struct {
	fingerprint  string
	caseCount    int
	failureCount int
	category     string
	firstSeen    time.Time
	lastSeen     time.Time
	confSum      float64
	confCount    int
}

func (a *fpAgg) observe(at time.Time) {
	if a.firstSeen.IsZero() || at.Before(a.firstSeen) {
		a.firstSeen = at
	}
	if a.lastSeen.IsZero() || at.After(a.lastSeen) {
		a.lastSeen = at
	}
}

func (a *fpAgg) avgConfidence() float64 {
	if a.confCount == 0 {
		return 0
	}
	return a.confSum / float64(a.confCount)
}

func (a *fpAgg) stat() FingerprintStat {
	return FingerprintStat{
		Fingerprint:   a.fingerprint,
		CaseCount:     a.caseCount,
		FailureCount:  a.failureCount,
		Category:      a.category,
		FirstSeen:     a.firstSeen,
		LastSeen:      a.lastSeen,
		AvgConfidence: a.avgConfidence(),
	}
}

// aggregate folds cases and failures into one fpAgg per fingerprint.
// Category is taken from the most-recently-created case for that fingerprint.
func aggregate(cases []*core.Case, failures []*core.Failure) map[string]*fpAgg {
	aggs := make(map[string]*fpAgg)

	get := func(fp string) *fpAgg {
		a := aggs[fp]
		if a == nil {
			a = &fpAgg{fingerprint: fp}
			aggs[fp] = a
		}
		return a
	}

	// Track the latest case CreatedAt per fingerprint so Category reflects the
	// most recent resolution.
	latestCaseAt := make(map[string]time.Time)

	for _, c := range cases {
		if c == nil {
			continue
		}
		a := get(c.Fingerprint)
		a.caseCount++
		a.confSum += c.Confidence
		a.confCount++
		a.observe(c.CreatedAt)
		if prev, ok := latestCaseAt[c.Fingerprint]; !ok || !c.CreatedAt.Before(prev) {
			latestCaseAt[c.Fingerprint] = c.CreatedAt
			a.category = c.Category
		}
	}

	for _, f := range failures {
		if f == nil {
			continue
		}
		a := get(f.Fingerprint)
		a.failureCount++
		a.observe(f.CapturedAt)
	}

	return aggs
}

// Compute builds a full Report from resolved cases and recent failures.
// It is safe to call with nil or empty slices.
func Compute(cases []*core.Case, failures []*core.Failure) Report {
	aggs := aggregate(cases, failures)

	r := Report{
		TotalCases:           countNonNilCases(cases),
		TotalFailures:        countNonNilFailures(failures),
		DistinctFingerprints: len(aggs),
	}

	// Overall average confidence across all cases.
	var confSum float64
	var confCount int
	for _, c := range cases {
		if c == nil {
			continue
		}
		confSum += c.Confidence
		confCount++
	}
	if confCount > 0 {
		r.AvgConfidence = confSum / float64(confCount)
	}

	// ByCategory: count cases per category, sorted desc by count, ties alphabetical.
	catCounts := make(map[string]int)
	for _, c := range cases {
		if c == nil {
			continue
		}
		catCounts[c.Category]++
	}
	r.ByCategory = make([]CategoryStat, 0, len(catCounts))
	for cat, n := range catCounts {
		r.ByCategory = append(r.ByCategory, CategoryStat{Category: cat, Count: n})
	}
	sort.Slice(r.ByCategory, func(i, j int) bool {
		if r.ByCategory[i].Count != r.ByCategory[j].Count {
			return r.ByCategory[i].Count > r.ByCategory[j].Count
		}
		return r.ByCategory[i].Category < r.ByCategory[j].Category
	})

	// TopRecurring: every fingerprint, sorted desc by (failures+cases), ties by fingerprint asc.
	r.TopRecurring = make([]FingerprintStat, 0, len(aggs))
	for _, a := range aggs {
		r.TopRecurring = append(r.TopRecurring, a.stat())
	}
	sort.Slice(r.TopRecurring, func(i, j int) bool {
		ti := r.TopRecurring[i].FailureCount + r.TopRecurring[i].CaseCount
		tj := r.TopRecurring[j].FailureCount + r.TopRecurring[j].CaseCount
		if ti != tj {
			return ti > tj
		}
		return r.TopRecurring[i].Fingerprint < r.TopRecurring[j].Fingerprint
	})

	r.Regressions = Regressions(cases, failures)

	return r
}

// Regressions returns fingerprints that were resolved (>=1 case) but have a
// failure captured strictly after that fingerprint's most-recent case — i.e. it
// broke again after being fixed. Sorted by most-recent failure desc, ties by
// fingerprint asc. Safe with nil/empty inputs.
func Regressions(cases []*core.Case, failures []*core.Failure) []FingerprintStat {
	aggs := aggregate(cases, failures)

	// Most-recent case CreatedAt per fingerprint (only fingerprints with a case).
	latestCaseAt := make(map[string]time.Time)
	for _, c := range cases {
		if c == nil {
			continue
		}
		if prev, ok := latestCaseAt[c.Fingerprint]; !ok || c.CreatedAt.After(prev) {
			latestCaseAt[c.Fingerprint] = c.CreatedAt
		}
	}

	// Most-recent failure CapturedAt per fingerprint.
	latestFailAt := make(map[string]time.Time)
	for _, f := range failures {
		if f == nil {
			continue
		}
		if prev, ok := latestFailAt[f.Fingerprint]; !ok || f.CapturedAt.After(prev) {
			latestFailAt[f.Fingerprint] = f.CapturedAt
		}
	}

	var regs []FingerprintStat
	for fp, fixedAt := range latestCaseAt {
		failAt, ok := latestFailAt[fp]
		if !ok {
			continue
		}
		if failAt.After(fixedAt) {
			regs = append(regs, aggs[fp].stat())
		}
	}

	sort.Slice(regs, func(i, j int) bool {
		fi := latestFailAt[regs[i].Fingerprint]
		fj := latestFailAt[regs[j].Fingerprint]
		if !fi.Equal(fj) {
			return fi.After(fj)
		}
		return regs[i].Fingerprint < regs[j].Fingerprint
	})

	return regs
}

func countNonNilCases(cases []*core.Case) int {
	n := 0
	for _, c := range cases {
		if c != nil {
			n++
		}
	}
	return n
}

func countNonNilFailures(failures []*core.Failure) int {
	n := 0
	for _, f := range failures {
		if f != nil {
			n++
		}
	}
	return n
}
