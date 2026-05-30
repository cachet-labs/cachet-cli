package pipeline

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/cachet-labs/cachet-cli/pkg/config"
)

var idPattern = regexp.MustCompile(`^f_[0-9a-fA-F-]{36}$`)

func newFailure(id string) *core.Failure {
	return &core.Failure{
		ID: id,
		Request: core.Request{
			Method: "POST",
			URL:    "/pay",
		},
		Response: core.Response{Status: 500},
		Error:    core.ErrorInfo{Type: "timeout", Message: "upstream timed out"},
	}
}

// TestIngestRegeneratesMaliciousID proves a traversal id from the caller is
// discarded and a safe f_<uuid> is generated, and that nothing escapes the store.
func TestIngestRegeneratesMaliciousID(t *testing.T) {
	dir := t.TempDir()
	store := storage.NewLocalStore(filepath.Join(dir, "recent"))

	f := newFailure("../../etc/passwd")
	out, err := Ingest(f, &config.Config{}, store)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if !idPattern.MatchString(out.ID) {
		t.Errorf("Ingest ID = %q, want safe f_<uuid>", out.ID)
	}
	if out.ID == "../../etc/passwd" {
		t.Errorf("Ingest trusted incoming malicious id")
	}

	stored := filepath.Join(dir, "recent", out.ID+".json")
	if _, err := os.Stat(stored); err != nil {
		t.Errorf("stored file not found in store dir: %v", err)
	}
	// Nothing escaped the store root.
	if _, err := os.Stat(filepath.Join(dir, "passwd.json")); !os.IsNotExist(err) {
		t.Errorf("ingest wrote a file outside the store")
	}
}

// TestIngestAlwaysRegeneratesEvenForValidIncomingID proves the id is always
// regenerated, even when the incoming id is itself well-formed.
func TestIngestAlwaysRegeneratesEvenForValidIncomingID(t *testing.T) {
	dir := t.TempDir()
	store := storage.NewLocalStore(filepath.Join(dir, "recent"))

	incoming := "f_00000000-0000-0000-0000-000000000000"
	out, err := Ingest(newFailure(incoming), &config.Config{}, store)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if out.ID == incoming {
		t.Errorf("Ingest reused incoming id %q; it must always regenerate", incoming)
	}
	if !idPattern.MatchString(out.ID) {
		t.Errorf("regenerated ID = %q, not f_<uuid>", out.ID)
	}
}

// TestIngestRedactsBeforeStore proves invariant #1: redaction runs before the
// failure is written to disk, so secrets never hit the filesystem.
func TestIngestRedactsBeforeStore(t *testing.T) {
	dir := t.TempDir()
	store := storage.NewLocalStore(filepath.Join(dir, "recent"))

	f := newFailure("")
	f.Request.Headers = map[string]string{"Authorization": "Bearer sk-secrettoken1234567890"}
	f.Response.Body = `{"email":"user@example.com"}`

	out, err := Ingest(f, &config.Config{}, store)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "recent", out.ID+".json"))
	if err != nil {
		t.Fatalf("read stored failure: %v", err)
	}
	stored := string(raw)
	if strings.Contains(stored, "sk-secrettoken1234567890") {
		t.Errorf("bearer token leaked to disk:\n%s", stored)
	}
	if strings.Contains(stored, "user@example.com") {
		t.Errorf("email leaked to disk:\n%s", stored)
	}
	if !strings.Contains(stored, "[REDACTED]") {
		t.Errorf("expected redaction marker in stored failure:\n%s", stored)
	}
}

// TestIngestSetsFingerprint proves the fingerprint is computed from the
// (redacted) failure during ingest.
func TestIngestSetsFingerprint(t *testing.T) {
	dir := t.TempDir()
	store := storage.NewLocalStore(filepath.Join(dir, "recent"))
	out, err := Ingest(newFailure(""), &config.Config{}, store)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if out.Fingerprint != "POST:/pay:500:timeout" {
		t.Errorf("fingerprint = %q, want POST:/pay:500:timeout", out.Fingerprint)
	}
}
