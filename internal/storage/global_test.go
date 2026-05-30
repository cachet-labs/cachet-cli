package storage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/google/uuid"
)

func TestGlobalStoreRoundTrip(t *testing.T) {
	s, err := NewGlobalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewGlobalStore: %v", err)
	}
	id := "c_" + uuid.New().String()
	c := &core.Case{ID: id, Fingerprint: "GET:/x:404:nf", RootCause: "d", Fix: "f"}
	if err := s.WriteCase(c); err != nil {
		t.Fatalf("WriteCase: %v", err)
	}
	got, err := s.ReadCase(id)
	if err != nil {
		t.Fatalf("ReadCase: %v", err)
	}
	if got.ID != id || got.Fix != "f" {
		t.Errorf("round trip mismatch: %+v", got)
	}
}

func TestGlobalStoreWriteFileMode(t *testing.T) {
	dir := t.TempDir()
	s, err := NewGlobalStore(dir)
	if err != nil {
		t.Fatalf("NewGlobalStore: %v", err)
	}
	id := "c_" + uuid.New().String()
	if err := s.WriteCase(&core.Case{ID: id}); err != nil {
		t.Fatalf("WriteCase: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "cases", id+".json"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("case file mode = %o, want 0600", perm)
	}
}

func TestGlobalStoreCasesDirMode(t *testing.T) {
	dir := t.TempDir()
	if _, err := NewGlobalStore(dir); err != nil {
		t.Fatalf("NewGlobalStore: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "cases"))
	if err != nil {
		t.Fatalf("stat cases: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("cases dir mode = %o, want 0700", perm)
	}
}

func TestGlobalStoreRejectsTraversal(t *testing.T) {
	s, err := NewGlobalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewGlobalStore: %v", err)
	}
	bad := []string{"../escaped", "../../x", "c_../../x", "/etc/passwd", "a/b"}
	for _, id := range bad {
		if _, err := s.ReadCase(id); err == nil {
			t.Errorf("ReadCase(%q) = nil error, want rejection", id)
		}
		if err := s.WriteCase(&core.Case{ID: id}); err == nil {
			t.Errorf("WriteCase(id=%q) = nil error, want rejection", id)
		}
	}
}
