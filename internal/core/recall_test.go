package core

import "testing"

// TestScoreFingerprintExactMatch verifies an identical fingerprint scores the maximum.
func TestScoreFingerprintExactMatch(t *testing.T) {
	if got := ScoreFingerprint("GET:/users/:id:404:not_found", "GET:/users/:id:404:not_found"); got != 7 {
		t.Errorf("exact match score = %d, want 7", got)
	}
}

// TestScoreFingerprintSameRouteDifferentStatus verifies a same-route candidate
// outranks an unrelated one even when the status differs.
func TestScoreFingerprintSameRouteDifferentStatus(t *testing.T) {
	query := "POST:/users/:id:500:timeout"
	sameRoute := ScoreFingerprint(query, "POST:/users/:id:503:upstream")
	unrelated := ScoreFingerprint(query, "GET:/health:200:ok")
	if sameRoute <= unrelated {
		t.Errorf("same-route score %d should exceed unrelated score %d", sameRoute, unrelated)
	}
	if unrelated != 0 {
		t.Errorf("unrelated score = %d, want 0", unrelated)
	}
}

// TestRankCasesDropsZero verifies unrelated cases are removed and ranking is by score.
func TestRankCasesDropsZero(t *testing.T) {
	cases := []*Case{
		{Fingerprint: "GET:/a:200:ok"},
		{Fingerprint: "POST:/users/:id:500:timeout"},
	}
	ranked := RankCases("POST:/users/:id:500:timeout", cases)
	if len(ranked) != 1 {
		t.Fatalf("ranked len = %d, want 1", len(ranked))
	}
	if ranked[0].Fingerprint != "POST:/users/:id:500:timeout" {
		t.Errorf("ranked[0] = %q, want the matching fingerprint", ranked[0].Fingerprint)
	}
}

// TestRankCasesOrdersByScore verifies higher-scoring cases come first. The
// query shares route+method+status-class with the strong candidate but differs
// in error type from the weak one, so the strong candidate must rank first.
func TestRankCasesOrdersByScore(t *testing.T) {
	query := "POST:/users/:id:500:timeout"
	cases := []*Case{
		{Fingerprint: "POST:/users/:id:500:validation"}, // route+method+statusclass = 5 (errtype differs)
		{Fingerprint: "POST:/users/:id:500:timeout"},    // exact = 7
	}
	ranked := RankCases(query, cases)
	if len(ranked) != 2 {
		t.Fatalf("ranked len = %d, want 2", len(ranked))
	}
	if ranked[0].Fingerprint != "POST:/users/:id:500:timeout" {
		t.Errorf("highest-scoring case should rank first, got %q", ranked[0].Fingerprint)
	}
}
