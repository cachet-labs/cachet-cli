package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/google/uuid"
)

func TestIndexAddLookup(t *testing.T) {
	dir := t.TempDir()
	idx, err := NewIndex(dir)
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	if err := idx.Add("GET:/x:404:nf", "c_1"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	got := idx.Lookup("GET:/x:404:nf")
	if len(got) != 1 || got[0] != "c_1" {
		t.Errorf("Lookup = %v, want [c_1]", got)
	}
}

func TestIndexCorruptionRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, []byte("{not valid json"), 0o600); err != nil {
		t.Fatalf("seed corrupt: %v", err)
	}

	idx, err := NewIndex(dir)
	if err != nil {
		t.Fatalf("NewIndex on corrupt file should not error, got %v", err)
	}
	if got := idx.Lookup("anything"); got != nil {
		t.Errorf("expected empty index after recovery, got %v", got)
	}

	// A backup of the corrupt file must remain.
	_, errCorrupt := os.Stat(path + ".corrupt")
	_, errBak := os.Stat(path + ".bak")
	if os.IsNotExist(errCorrupt) && os.IsNotExist(errBak) {
		t.Errorf("expected a .corrupt or .bak backup of the corrupt index")
	}

	// The index must be usable again after recovery.
	if err := idx.Add("k", "c_x"); err != nil {
		t.Fatalf("Add after recovery: %v", err)
	}
	if got := idx.Lookup("k"); len(got) != 1 || got[0] != "c_x" {
		t.Errorf("Lookup after recovery = %v, want [c_x]", got)
	}
}

func TestIndexSaveFileMode(t *testing.T) {
	dir := t.TempDir()
	idx, err := NewIndex(dir)
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	if err := idx.Add("k", "c_1"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "index.json"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("index file mode = %o, want 0600", perm)
	}
}

func TestRebuildFromCases(t *testing.T) {
	dir := t.TempDir()
	// Source of truth: a GlobalStore with two cases sharing a fingerprint.
	gs, err := NewGlobalStore(dir)
	if err != nil {
		t.Fatalf("NewGlobalStore: %v", err)
	}
	id1 := "c_" + uuid.New().String()
	id2 := "c_" + uuid.New().String()
	id3 := "c_" + uuid.New().String()
	if err := gs.WriteCase(&core.Case{ID: id1, Fingerprint: "FP_A"}); err != nil {
		t.Fatal(err)
	}
	if err := gs.WriteCase(&core.Case{ID: id2, Fingerprint: "FP_A"}); err != nil {
		t.Fatal(err)
	}
	if err := gs.WriteCase(&core.Case{ID: id3, Fingerprint: "FP_B"}); err != nil {
		t.Fatal(err)
	}

	idx, err := NewIndex(dir)
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	if err := idx.RebuildFromCases(filepath.Join(dir, "cases")); err != nil {
		t.Fatalf("RebuildFromCases: %v", err)
	}
	if got := idx.Lookup("FP_A"); len(got) != 2 {
		t.Errorf("FP_A lookup = %v, want 2 ids", got)
	}
	if got := idx.Lookup("FP_B"); len(got) != 1 || got[0] != id3 {
		t.Errorf("FP_B lookup = %v, want [%s]", got, id3)
	}

	// Rebuild must persist to disk.
	idx2, err := NewIndex(dir)
	if err != nil {
		t.Fatalf("NewIndex reload: %v", err)
	}
	if got := idx2.Lookup("FP_A"); len(got) != 2 {
		t.Errorf("after reload FP_A = %v, want 2 ids", got)
	}
}

func TestIndexAddConcurrent(t *testing.T) {
	dir := t.TempDir()
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			idx, err := NewIndex(dir)
			if err != nil {
				t.Errorf("NewIndex: %v", err)
				return
			}
			if err := idx.Add("FP", "c_"+uuid.New().String()); err != nil {
				t.Errorf("Add: %v", err)
			}
		}(i)
	}
	wg.Wait()

	// Final on-disk index must be valid JSON (not corrupted by races).
	data, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	var m map[string][]string
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("final index is corrupt JSON: %v", err)
	}
}
