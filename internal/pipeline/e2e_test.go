package pipeline_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/pipeline"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/cachet-labs/cachet-cli/pkg/config"
)

// rawBearer and rawEmail are the secrets seeded into the captured failure. The
// whole point of STEP 1 is to prove these literal strings never reach disk.
const (
	rawBearer = "Bearer sk-live-supersecrettoken1234567890"
	rawEmail  = "victim@example.com"
)

// newFailure builds a fresh POST /pay failure carrying a Bearer token in a
// request header and an email address in the request body. status and errType
// are parameterised so STEP 4 can build a near-identical-but-not-exact failure.
func newFailure(status int, errType string) *core.Failure {
	return &core.Failure{
		// ID is deliberately a junk value: Ingest must regenerate it.
		ID: "f_caller-supplied-should-be-discarded",
		Request: core.Request{
			URL:    "/pay",
			Method: "POST",
			Headers: map[string]string{
				"Authorization": rawBearer,
				"Content-Type":  "application/json",
			},
			Body: `{"amount":100,"customer_email":"` + rawEmail + `"}`,
		},
		Response: core.Response{
			Status: status,
			Body:   `{"error":"gateway timeout"}`,
		},
		Error: core.ErrorInfo{
			Type:    errType,
			Message: "upstream call to " + rawEmail + " timed out",
		},
	}
}

// TestCaptureVerifyAskMemoryLoop exercises the full capture -> verify -> ask
// learning flywheel against the REAL internal packages (no cobra, no network),
// using only TempDir-rooted storage so nothing touches the real home dir.
//
// STEP 1 (CAPTURE):       pipeline.Ingest redacts-before-disk and regenerates a
//
//	fresh f_<uuid>; the stored JSON has the secrets masked.
//
// STEP 2 (VERIFY):        a fixed strict-format resolver response is parsed into
//
//	a Case, persisted to the global store, and indexed.
//
// STEP 3 (EXACT RECALL):  a second identical failure's fingerprint hits the
//
//	index, the case loads, and BuildPrompt injects it.
//
// STEP 4 (TIERED RECALL): a near-identical failure (different status + error
//
//	type) misses the exact index but RankCases still
//	surfaces the stored case with score > 0.
func TestCaptureVerifyAskMemoryLoop(t *testing.T) {
	tmp := t.TempDir()

	// Empty config => default redactors only (proves no-config redaction works).
	cfg := &config.Config{}

	// All three stores are rooted under tmp; nothing resolves ~/.cachet.
	local := storage.NewLocalStore(filepath.Join(tmp, "recent"))
	global, err := storage.NewGlobalStore(tmp) // writes to <tmp>/cases
	if err != nil {
		t.Fatalf("NewGlobalStore(%q): %v", tmp, err)
	}
	idx, err := storage.NewIndex(tmp) // writes to <tmp>/index.json
	if err != nil {
		t.Fatalf("NewIndex(%q): %v", tmp, err)
	}

	// ---------------------------------------------------------------------
	// STEP 1 — CAPTURE: redact-before-disk + fresh ID.
	// ---------------------------------------------------------------------
	first := newFailure(500, "timeout")
	// Snapshot the caller-supplied ID before Ingest: Ingest mutates f.ID in
	// place, so reading first.ID after the call would just echo the new ID.
	suppliedID := first.ID
	captured, err := pipeline.Ingest(first, cfg, local)
	if err != nil {
		t.Fatalf("STEP 1: pipeline.Ingest: %v", err)
	}

	// 1a) The returned ID must be a freshly generated f_<uuid>, NOT the junk
	//     value the caller supplied.
	if !strings.HasPrefix(captured.ID, "f_") {
		t.Fatalf("STEP 1: captured ID %q must start with f_", captured.ID)
	}
	if captured.ID == suppliedID {
		t.Fatalf("STEP 1: Ingest must regenerate the ID, got caller-supplied %q", captured.ID)
	}
	// f_ + a 36-char UUID = 38 chars.
	if len(captured.ID) != len("f_")+36 {
		t.Fatalf("STEP 1: captured ID %q is not f_<uuid> (len %d, want %d)",
			captured.ID, len(captured.ID), len("f_")+36)
	}

	// 1b) A fingerprint must have been computed.
	wantFP := "POST:/pay:500:timeout"
	if captured.Fingerprint != wantFP {
		t.Fatalf("STEP 1: fingerprint = %q, want %q", captured.Fingerprint, wantFP)
	}

	// 1c) The file must exist in recent/ at the regenerated ID.
	storedPath := filepath.Join(tmp, "recent", captured.ID+".json")
	rawBytes, err := os.ReadFile(storedPath)
	if err != nil {
		t.Fatalf("STEP 1: expected stored failure at %s: %v", storedPath, err)
	}
	stored := string(rawBytes)

	// 1d) Redaction-before-disk: the raw secrets must NOT be on disk, and the
	//     redaction marker MUST be present. This is the load-bearing assertion
	//     for invariant #1 (redaction is always first).
	if strings.Contains(stored, "supersecrettoken1234567890") {
		t.Fatalf("STEP 1: raw bearer token leaked to disk at %s:\n%s", storedPath, stored)
	}
	if strings.Contains(stored, rawEmail) {
		t.Fatalf("STEP 1: raw email %q leaked to disk at %s:\n%s", rawEmail, storedPath, stored)
	}
	if !strings.Contains(stored, "[REDACTED]") {
		t.Fatalf("STEP 1: stored failure has no [REDACTED] marker; redaction did not run:\n%s", stored)
	}

	// Sanity: we can read it back through the store API too.
	if _, err := local.ReadFailure(captured.ID); err != nil {
		t.Fatalf("STEP 1: ReadFailure(%q): %v", captured.ID, err)
	}

	// ---------------------------------------------------------------------
	// STEP 2 — VERIFY: parse a fixed resolver response into a Case, persist
	// it, and index it. This mirrors exactly what cmd/verify does after the
	// LLM call, minus the network.
	// ---------------------------------------------------------------------
	const wantRootCause = "The payment gateway timed out because no upstream deadline was set."
	const wantFix = "Add an HTTP client timeout and retry the /pay upstream call with backoff."
	resolverResp := strings.Join([]string{
		"Root Cause: " + wantRootCause,
		"Fix: " + wantFix,
		"Category: timeout",
		"Confidence: 0.9",
	}, "\n")

	c, err := core.ParseResolverResponse(resolverResp, captured.Fingerprint)
	if err != nil {
		t.Fatalf("STEP 2: ParseResolverResponse: %v", err)
	}
	if c.RootCause != wantRootCause {
		t.Fatalf("STEP 2: parsed RootCause = %q, want %q", c.RootCause, wantRootCause)
	}
	if c.Fix != wantFix {
		t.Fatalf("STEP 2: parsed Fix = %q, want %q", c.Fix, wantFix)
	}
	if c.Category != "timeout" {
		t.Fatalf("STEP 2: parsed Category = %q, want %q", c.Category, "timeout")
	}
	if c.Confidence != 0.9 {
		t.Fatalf("STEP 2: parsed Confidence = %v, want 0.9", c.Confidence)
	}
	if !strings.HasPrefix(c.ID, "c_") {
		t.Fatalf("STEP 2: case ID %q must start with c_", c.ID)
	}
	if c.Fingerprint != captured.Fingerprint {
		t.Fatalf("STEP 2: case fingerprint = %q, want %q (must match the captured failure)",
			c.Fingerprint, captured.Fingerprint)
	}

	if err := global.WriteCase(c); err != nil {
		t.Fatalf("STEP 2: WriteCase: %v", err)
	}
	if err := idx.Add(c.Fingerprint, c.ID); err != nil {
		t.Fatalf("STEP 2: index.Add: %v", err)
	}

	// 2a) The case persisted to <tmp>/cases/<id>.json.
	casePath := filepath.Join(tmp, "cases", c.ID+".json")
	if _, err := os.Stat(casePath); err != nil {
		t.Fatalf("STEP 2: expected persisted case at %s: %v", casePath, err)
	}
	gotCase, err := global.ReadCase(c.ID)
	if err != nil {
		t.Fatalf("STEP 2: ReadCase(%q): %v", c.ID, err)
	}
	if gotCase.RootCause != wantRootCause || gotCase.Fix != wantFix {
		t.Fatalf("STEP 2: round-tripped case mismatch: root=%q fix=%q", gotCase.RootCause, gotCase.Fix)
	}

	// 2b) The case is discoverable via the index by its fingerprint.
	if got := idx.Lookup(c.Fingerprint); len(got) != 1 || got[0] != c.ID {
		t.Fatalf("STEP 2: index.Lookup(%q) = %v, want [%s]", c.Fingerprint, got, c.ID)
	}

	// ---------------------------------------------------------------------
	// STEP 3 — ASK / EXACT RECALL: a second IDENTICAL failure shares the
	// fingerprint, hits the index, loads the case, and BuildPrompt injects
	// the remembered Root Cause / Fix.
	// ---------------------------------------------------------------------
	second := newFailure(500, "timeout")
	captured2, err := pipeline.Ingest(second, cfg, local)
	if err != nil {
		t.Fatalf("STEP 3: pipeline.Ingest (second): %v", err)
	}
	if captured2.ID == captured.ID {
		t.Fatalf("STEP 3: second capture reused the first ID %q; IDs must be unique", captured2.ID)
	}
	if captured2.Fingerprint != captured.Fingerprint {
		t.Fatalf("STEP 3: identical failure should share fingerprint; got %q vs %q",
			captured2.Fingerprint, captured.Fingerprint)
	}

	caseIDs := idx.Lookup(captured2.Fingerprint)
	if len(caseIDs) == 0 {
		t.Fatalf("STEP 3: exact index lookup for %q returned no cases; recall did not fire",
			captured2.Fingerprint)
	}
	recalled := make([]*core.Case, 0, len(caseIDs))
	for _, id := range caseIDs {
		rc, err := global.ReadCase(id)
		if err != nil {
			t.Fatalf("STEP 3: ReadCase(%q): %v", id, err)
		}
		recalled = append(recalled, rc)
	}

	prompt := core.BuildPrompt(captured2, recalled)
	if !strings.Contains(prompt, wantRootCause) && !strings.Contains(prompt, wantFix) {
		t.Fatalf("STEP 3: BuildPrompt did not inject remembered case; "+
			"prompt missing both Root Cause and Fix:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Past Resolved Cases") {
		t.Fatalf("STEP 3: prompt has no 'Past Resolved Cases' section; memory was not injected:\n%s", prompt)
	}

	// ---------------------------------------------------------------------
	// STEP 4 — TIERED RECALL (the key differentiator): a near-identical
	// failure with a DIFFERENT status (503) and a synonym error type
	// ("read_timeout") that normalizes back to "timeout". Same route, same
	// status class (5xx), same method. The fingerprint differs only in the
	// status number, so exact index lookup MUST miss, yet RankCases MUST
	// still surface the stored case with a positive score.
	// ---------------------------------------------------------------------
	near := newFailure(503, "read_timeout")
	captured3, err := pipeline.Ingest(near, cfg, local)
	if err != nil {
		t.Fatalf("STEP 4: pipeline.Ingest (near): %v", err)
	}

	// The near-failure must NOT share the exact fingerprint (otherwise this
	// step would just be re-testing exact recall).
	if captured3.Fingerprint == captured.Fingerprint {
		t.Fatalf("STEP 4: near-failure unexpectedly shares the exact fingerprint %q; "+
			"choose inputs that differ so tiered recall is actually exercised", captured3.Fingerprint)
	}
	wantNearFP := "POST:/pay:503:timeout"
	if captured3.Fingerprint != wantNearFP {
		t.Fatalf("STEP 4: near fingerprint = %q, want %q", captured3.Fingerprint, wantNearFP)
	}

	// Exact index lookup must miss for the near fingerprint.
	if got := idx.Lookup(captured3.Fingerprint); len(got) != 0 {
		t.Fatalf("STEP 4: exact lookup for near fingerprint %q should miss, got %v",
			captured3.Fingerprint, got)
	}

	// Fall back to tiered recall over ALL cases on disk.
	allCases, err := global.ListCases()
	if err != nil {
		t.Fatalf("STEP 4: ListCases: %v", err)
	}
	if len(allCases) == 0 {
		t.Fatalf("STEP 4: ListCases returned nothing; expected the case stored in STEP 2")
	}

	ranked := core.RankCases(captured3.Fingerprint, allCases)
	if len(ranked) == 0 {
		t.Fatalf("STEP 4: RankCases surfaced no near-matches; tiered recall failed to "+
			"close the gap for query %q over %d case(s)", captured3.Fingerprint, len(allCases))
	}

	// The previously-stored case must be the top-ranked near-match.
	if ranked[0].ID != c.ID {
		t.Fatalf("STEP 4: top-ranked case = %q, want the stored case %q", ranked[0].ID, c.ID)
	}

	// And its score against the near query must be strictly positive (shared
	// route +3, error type +2, method +1, status class +1 => 7; without the
	// status NUMBER match it would be 7 here since classes match too).
	score := core.ScoreFingerprint(captured3.Fingerprint, ranked[0].Fingerprint)
	if score <= 0 {
		t.Fatalf("STEP 4: ScoreFingerprint(%q, %q) = %d, want > 0",
			captured3.Fingerprint, ranked[0].Fingerprint, score)
	}
}
