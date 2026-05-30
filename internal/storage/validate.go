package storage

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// idPattern matches an f_/c_ prefix followed by a UUID-shaped suffix
// (36 hex digits and dashes). It intentionally excludes any path
// separators, dots, or other characters that could enable traversal.
var idPattern = regexp.MustCompile(`^[fc]_[0-9a-fA-F-]{36}$`)

// ValidateID reports an error unless id is a safe failure/case identifier:
// an f_ or c_ prefix followed by a UUID. Any id containing a path
// separator, "..", or otherwise not matching the strict pattern is rejected.
// It is the first line of defense against path traversal via attacker-
// controlled ids that flow into filesystem paths.
func ValidateID(id string) error {
	if id == "" {
		return fmt.Errorf("invalid id: empty")
	}
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return fmt.Errorf("invalid id %q: contains path separator or traversal", id)
	}
	if !idPattern.MatchString(id) {
		return fmt.Errorf("invalid id %q: must match %s", id, idPattern.String())
	}
	return nil
}

// containedJoin joins name onto dir and verifies the cleaned result stays
// within dir. It is defense-in-depth against traversal even if a caller
// forgets ValidateID. It returns an error if the resolved path would escape.
func containedJoin(dir, name string) (string, error) {
	// An absolute name can never be a valid relative entry under dir.
	if filepath.IsAbs(name) {
		return "", fmt.Errorf("name %q must not be absolute", name)
	}
	joined := filepath.Clean(filepath.Join(dir, name))
	cleanDir := filepath.Clean(dir)

	rel, err := filepath.Rel(cleanDir, joined)
	if err != nil {
		return "", fmt.Errorf("path containment check failed: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q escapes base directory %q", joined, cleanDir)
	}
	return joined, nil
}
