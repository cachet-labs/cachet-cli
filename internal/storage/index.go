package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/cachet-labs/cachet-cli/internal/core"
)

// Index maps fingerprints to the case IDs that resolved them.
type Index struct {
	path string
	data map[string][]string
}

// NewIndex loads or creates the fingerprint index at ~/.cachet/index.json.
// If the existing index file is corrupt (unparseable JSON), it is backed up
// to <path>.corrupt and a fresh empty index is returned instead of erroring,
// so that one bad write can never permanently brick lookups. The index can be
// repopulated later from the cases on disk via RebuildFromCases.
func NewIndex(homeDir string) (*Index, error) {
	path := filepath.Join(homeDir, "index.json")
	idx := &Index{path: path, data: make(map[string][]string)}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return idx, nil
		}
		return nil, fmt.Errorf("read index: %w", err)
	}
	if err := json.Unmarshal(data, &idx.data); err != nil {
		// Corrupt index: back it up and recover with an empty map rather
		// than failing every future operation.
		idx.data = make(map[string][]string)
		if rerr := os.Rename(path, path+".corrupt"); rerr != nil {
			// If we can't move it aside, fall back to overwriting later;
			// still recover in-memory so the caller can proceed.
			_ = rerr
		}
	}
	return idx, nil
}

// Add records that a case ID resolved a given fingerprint. The whole
// load-modify-save cycle is guarded by a best-effort advisory file lock so
// concurrent writers do not clobber each other's entries.
func (i *Index) Add(fingerprint, caseID string) error {
	unlock := i.lock()
	defer unlock()

	// Re-read current on-disk state under the lock so we don't lose entries
	// written by another process since this Index was loaded.
	i.reload()

	i.data[fingerprint] = append(i.data[fingerprint], caseID)
	return i.save()
}

// Lookup returns case IDs previously associated with a fingerprint.
func (i *Index) Lookup(fingerprint string) []string {
	return i.data[fingerprint]
}

// RebuildFromCases reconstructs the fingerprint->[case ids] map by scanning
// every case file in dir (the cases directory, the source of truth) and
// persists the rebuilt index. It is exposed so a future `cachet reindex`
// command can recover from a lost or corrupt index.
func (i *Index) RebuildFromCases(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read cases dir: %w", err)
	}
	rebuilt := make(map[string][]string)
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var c core.Case
		if err := json.Unmarshal(data, &c); err != nil {
			continue
		}
		if c.Fingerprint == "" || c.ID == "" {
			continue
		}
		rebuilt[c.Fingerprint] = append(rebuilt[c.Fingerprint], c.ID)
	}

	unlock := i.lock()
	defer unlock()
	i.data = rebuilt
	return i.save()
}

// reload refreshes i.data from disk, ignoring missing or corrupt files.
// It is called under the advisory lock during Add.
func (i *Index) reload() {
	data, err := os.ReadFile(i.path)
	if err != nil {
		return
	}
	m := make(map[string][]string)
	if err := json.Unmarshal(data, &m); err != nil {
		return
	}
	i.data = m
}

// save persists the index to disk atomically as JSON.
func (i *Index) save() error {
	data, err := json.MarshalIndent(i.data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal index: %w", err)
	}
	if err := writeFileAtomic(i.path, data, 0o600); err != nil {
		return fmt.Errorf("write index: %w", err)
	}
	return nil
}

// lock acquires a best-effort advisory lock via an exclusive lockfile. It
// retries a bounded number of times; if the lock cannot be acquired it
// proceeds anyway (returning a no-op unlock) rather than failing the caller.
func (i *Index) lock() func() {
	lockPath := i.path + ".lock"
	const maxAttempts = 50
	for attempt := 0; attempt < maxAttempts; attempt++ {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { _ = os.Remove(lockPath) }
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Could not acquire the lock; proceed without it (best-effort).
	return func() {}
}
