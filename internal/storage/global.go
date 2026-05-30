package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cachet-labs/cachet-cli/internal/core"
)

// GlobalStore reads and writes Case records to <base>/cases/<id>.json
// (typically ~/.cachet/cases/).
type GlobalStore struct {
	dir string
}

// DefaultBaseDir returns the global cachet base directory (~/.cachet), the root
// under which cases/ and index.json live. It is the single source of truth for
// the global storage location so commands stay consistent.
func DefaultBaseDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home dir: %w", err)
	}
	return filepath.Join(home, ".cachet"), nil
}

// NewGlobalStore creates a GlobalStore rooted at <baseDir>/cases and ensures the
// directory exists with 0700 perms. baseDir is the cachet base dir (e.g.
// ~/.cachet from DefaultBaseDir).
func NewGlobalStore(baseDir string) (*GlobalStore, error) {
	dir := filepath.Join(baseDir, "cases")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create cases dir: %w", err)
	}
	return &GlobalStore{dir: dir}, nil
}

// Dir returns the directory cases are stored in (used by reindex/rebuild).
func (s *GlobalStore) Dir() string { return s.dir }

// WriteCase persists a resolved case atomically with 0600 perms. The case ID is
// validated and path-contained to prevent traversal.
func (s *GlobalStore) WriteCase(c *core.Case) error {
	if err := ValidateID(c.ID); err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("create global dir: %w", err)
	}
	path, err := containedJoin(s.dir, c.ID+".json")
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal case: %w", err)
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("write case: %w", err)
	}
	return nil
}

// ReadCase loads a case by ID. The id is validated and path-contained.
func (s *GlobalStore) ReadCase(id string) (*core.Case, error) {
	if err := ValidateID(id); err != nil {
		return nil, err
	}
	path, err := containedJoin(s.dir, id+".json")
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("case %q not found", id)
		}
		return nil, fmt.Errorf("read case: %w", err)
	}
	var c core.Case
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse case: %w", err)
	}
	return &c, nil
}

// DeleteCase removes a case by ID. The id is validated and path-contained.
func (s *GlobalStore) DeleteCase(id string) error {
	if err := ValidateID(id); err != nil {
		return err
	}
	path, err := containedJoin(s.dir, id+".json")
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("case %q not found", id)
		}
		return fmt.Errorf("delete case: %w", err)
	}
	return nil
}

// ListCases returns all cases sorted by creation time (oldest first), falling
// back to filename order when timestamps are equal.
func (s *GlobalStore) ListCases() ([]*core.Case, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list cases: %w", err)
	}
	var cases []*core.Case
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		c, err := s.ReadCase(id)
		if err != nil {
			continue
		}
		cases = append(cases, c)
	}
	sort.SliceStable(cases, func(i, j int) bool {
		return cases[i].CreatedAt.Before(cases[j].CreatedAt)
	})
	return cases, nil
}
