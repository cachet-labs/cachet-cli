package analytics

import (
	"reflect"
	"testing"
	"time"

	"github.com/cachet-labs/cachet-cli/internal/core"
)

// helper: parse RFC3339 into time.Time, panicking on bad input (test-only).
func ts(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// fixture used by several tests: 4 cases across 3 fingerprints, plus failures.
func fixture() ([]*core.Case, []*core.Failure) {
	cases := []*core.Case{
		{ID: "c1", Fingerprint: "GET:/a:500:timeout", Category: "infra", Confidence: 0.8, CreatedAt: ts("2026-01-01T10:00:00Z")},
		{ID: "c2", Fingerprint: "GET:/a:500:timeout", Category: "infra", Confidence: 0.6, CreatedAt: ts("2026-01-02T10:00:00Z")},
		{ID: "c3", Fingerprint: "POST:/b:400:bad_request", Category: "validation", Confidence: 1.0, CreatedAt: ts("2026-01-03T10:00:00Z")},
		{ID: "c4", Fingerprint: "GET:/c:404:not_found", Category: "infra", Confidence: 0.5, CreatedAt: ts("2026-01-04T10:00:00Z")},
	}
	failures := []*core.Failure{
		{ID: "f1", Fingerprint: "GET:/a:500:timeout", CapturedAt: ts("2026-01-05T10:00:00Z")},
		{ID: "f2", Fingerprint: "GET:/a:500:timeout", CapturedAt: ts("2026-01-06T10:00:00Z")},
		{ID: "f3", Fingerprint: "POST:/b:400:bad_request", CapturedAt: ts("2026-01-02T10:00:00Z")}, // predates c3 -> not a regression
	}
	return cases, failures
}

// TestComputeTotals: totals, distinct fingerprints, and overall avg confidence are correct.
func TestComputeTotals(t *testing.T) {
	cases, failures := fixture()
	r := Compute(cases, failures)

	if r.TotalCases != 4 {
		t.Errorf("TotalCases = %d, want 4", r.TotalCases)
	}
	if r.TotalFailures != 3 {
		t.Errorf("TotalFailures = %d, want 3", r.TotalFailures)
	}
	if r.DistinctFingerprints != 3 {
		t.Errorf("DistinctFingerprints = %d, want 3", r.DistinctFingerprints)
	}
	// mean of 0.8,0.6,1.0,0.5 = 2.9/4 = 0.725
	if got, want := r.AvgConfidence, 0.725; got != want {
		t.Errorf("AvgConfidence = %v, want %v", got, want)
	}
}

// TestComputeByCategory: ByCategory sorted desc by Count, alphabetical on ties.
func TestComputeByCategory(t *testing.T) {
	cases, failures := fixture()
	r := Compute(cases, failures)

	want := []CategoryStat{
		{Category: "infra", Count: 3},
		{Category: "validation", Count: 1},
	}
	if !reflect.DeepEqual(r.ByCategory, want) {
		t.Errorf("ByCategory = %+v, want %+v", r.ByCategory, want)
	}
}

// TestComputeByCategoryTieAlphabetical: equal counts break ties alphabetically.
func TestComputeByCategoryTieAlphabetical(t *testing.T) {
	cases := []*core.Case{
		{ID: "c1", Fingerprint: "fp1", Category: "zeta", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
		{ID: "c2", Fingerprint: "fp2", Category: "alpha", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
		{ID: "c3", Fingerprint: "fp3", Category: "mid", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
	}
	r := Compute(cases, nil)
	want := []CategoryStat{
		{Category: "alpha", Count: 1},
		{Category: "mid", Count: 1},
		{Category: "zeta", Count: 1},
	}
	if !reflect.DeepEqual(r.ByCategory, want) {
		t.Errorf("ByCategory = %+v, want %+v", r.ByCategory, want)
	}
}

// TestTopRecurringOrder: most-frequent fingerprint (cases+failures) comes first.
func TestTopRecurringOrder(t *testing.T) {
	cases, failures := fixture()
	r := Compute(cases, failures)

	if len(r.TopRecurring) != 3 {
		t.Fatalf("len(TopRecurring) = %d, want 3", len(r.TopRecurring))
	}
	// GET:/a:500:timeout has 2 cases + 2 failures = 4, highest.
	if r.TopRecurring[0].Fingerprint != "GET:/a:500:timeout" {
		t.Errorf("TopRecurring[0] = %q, want GET:/a:500:timeout", r.TopRecurring[0].Fingerprint)
	}
	top := r.TopRecurring[0]
	if top.CaseCount != 2 || top.FailureCount != 2 {
		t.Errorf("top counts = case %d fail %d, want 2/2", top.CaseCount, top.FailureCount)
	}
	if top.Category != "infra" {
		t.Errorf("top category = %q, want infra", top.Category)
	}
	// avg confidence of c1(0.8),c2(0.6) = 0.7
	if top.AvgConfidence != 0.7 {
		t.Errorf("top AvgConfidence = %v, want 0.7", top.AvgConfidence)
	}
	if !top.FirstSeen.Equal(ts("2026-01-01T10:00:00Z")) {
		t.Errorf("top FirstSeen = %v, want 2026-01-01T10:00:00Z", top.FirstSeen)
	}
	if !top.LastSeen.Equal(ts("2026-01-06T10:00:00Z")) {
		t.Errorf("top LastSeen = %v, want 2026-01-06T10:00:00Z", top.LastSeen)
	}
}

// TestTopRecurringTieByFingerprint: equal totals break ties by fingerprint string asc.
func TestTopRecurringTieByFingerprint(t *testing.T) {
	cases := []*core.Case{
		{ID: "c1", Fingerprint: "zzz", Category: "x", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
		{ID: "c2", Fingerprint: "aaa", Category: "x", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
		{ID: "c3", Fingerprint: "mmm", Category: "x", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
	}
	r := Compute(cases, nil)
	got := []string{r.TopRecurring[0].Fingerprint, r.TopRecurring[1].Fingerprint, r.TopRecurring[2].Fingerprint}
	want := []string{"aaa", "mmm", "zzz"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("TopRecurring order = %v, want %v", got, want)
	}
}

// TestRegressionsFlagged: a failure after the fix's CreatedAt is a regression; one before is not.
func TestRegressionsFlagged(t *testing.T) {
	cases, failures := fixture()
	regs := Regressions(cases, failures)

	if len(regs) != 1 {
		t.Fatalf("len(regs) = %d, want 1 (only GET:/a regressed)", len(regs))
	}
	if regs[0].Fingerprint != "GET:/a:500:timeout" {
		t.Errorf("regression fp = %q, want GET:/a:500:timeout", regs[0].Fingerprint)
	}
	// LastSeen is the most-recent failure.
	if !regs[0].LastSeen.Equal(ts("2026-01-06T10:00:00Z")) {
		t.Errorf("regression LastSeen = %v, want 2026-01-06T10:00:00Z", regs[0].LastSeen)
	}
}

// TestRegressionsExactBoundary: failure equal to fix time is NOT a regression (strictly after).
func TestRegressionsExactBoundary(t *testing.T) {
	cases := []*core.Case{
		{ID: "c1", Fingerprint: "fp", Category: "x", Confidence: 1, CreatedAt: ts("2026-01-01T10:00:00Z")},
	}
	failures := []*core.Failure{
		{ID: "f1", Fingerprint: "fp", CapturedAt: ts("2026-01-01T10:00:00Z")}, // equal, not after
	}
	if regs := Regressions(cases, failures); len(regs) != 0 {
		t.Errorf("equal-time failure flagged as regression: %+v", regs)
	}
}

// TestRegressionsSortByRecentFailure: sorted by most-recent failure desc, ties by fingerprint.
func TestRegressionsSortByRecentFailure(t *testing.T) {
	cases := []*core.Case{
		{ID: "c1", Fingerprint: "fpA", Category: "x", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
		{ID: "c2", Fingerprint: "fpB", Category: "x", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
		{ID: "c3", Fingerprint: "fpC", Category: "x", Confidence: 1, CreatedAt: ts("2026-01-01T00:00:00Z")},
	}
	failures := []*core.Failure{
		{ID: "f1", Fingerprint: "fpA", CapturedAt: ts("2026-02-01T00:00:00Z")},
		{ID: "f2", Fingerprint: "fpB", CapturedAt: ts("2026-03-01T00:00:00Z")}, // most recent
		{ID: "f3", Fingerprint: "fpC", CapturedAt: ts("2026-02-01T00:00:00Z")}, // ties with fpA -> fingerprint order
	}
	regs := Regressions(cases, failures)
	got := []string{regs[0].Fingerprint, regs[1].Fingerprint, regs[2].Fingerprint}
	// fpB latest first; fpA and fpC tie on time -> alphabetical fpA before fpC.
	want := []string{"fpB", "fpA", "fpC"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("regression order = %v, want %v", got, want)
	}
}

// TestComputeIncludesRegressions: Report.Regressions matches Regressions().
func TestComputeIncludesRegressions(t *testing.T) {
	cases, failures := fixture()
	r := Compute(cases, failures)
	regs := Regressions(cases, failures)
	if !reflect.DeepEqual(r.Regressions, regs) {
		t.Errorf("Report.Regressions = %+v, want %+v", r.Regressions, regs)
	}
}

// TestEmptyInputs: empty/nil slices produce a zero Report with no panic or div-by-zero.
func TestEmptyInputs(t *testing.T) {
	r := Compute(nil, nil)
	if r.TotalCases != 0 || r.TotalFailures != 0 || r.DistinctFingerprints != 0 {
		t.Errorf("empty totals nonzero: %+v", r)
	}
	if r.AvgConfidence != 0 {
		t.Errorf("empty AvgConfidence = %v, want 0", r.AvgConfidence)
	}
	if len(r.ByCategory) != 0 || len(r.TopRecurring) != 0 || len(r.Regressions) != 0 {
		t.Errorf("empty slices not empty: %+v", r)
	}
	if regs := Regressions(nil, nil); len(regs) != 0 {
		t.Errorf("Regressions(nil,nil) = %+v, want empty", regs)
	}
}
