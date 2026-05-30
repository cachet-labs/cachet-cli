package storage

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestValidateID(t *testing.T) {
	validF := "f_" + uuid.New().String()
	validC := "c_" + uuid.New().String()

	valid := []string{validF, validC}
	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Errorf("ValidateID(%q) = %v, want nil", id, err)
		}
	}

	invalid := []string{
		"",
		"../escaped",
		"../../x",
		"f_../../x",
		"/etc/passwd",
		"a/b",
		"f_" + strings.Repeat("a", 35),       // too short
		"f_" + strings.Repeat("a", 37),       // too long
		"x_" + uuid.New().String(),           // wrong prefix
		"f" + uuid.New().String(),            // missing underscore
		"f_" + "g" + uuid.New().String()[1:], // non-hex char (g)
		"f_..\\..\\x",                        // backslash traversal
		validF + "/../x",                     // valid prefix then traversal
	}
	for _, id := range invalid {
		if err := ValidateID(id); err == nil {
			t.Errorf("ValidateID(%q) = nil, want error", id)
		}
	}
}

func TestContainedJoin(t *testing.T) {
	dir := "/tmp/store"

	// Safe names stay inside.
	ok, err := containedJoin(dir, "f_abc.json")
	if err != nil {
		t.Fatalf("containedJoin safe name: unexpected error %v", err)
	}
	if !strings.HasPrefix(ok, dir) {
		t.Errorf("containedJoin = %q, want prefix %q", ok, dir)
	}

	// Traversal escapes must be rejected.
	escapes := []string{
		"../escaped",
		"../../etc/passwd",
		"foo/../../bar",
		"/etc/passwd",
	}
	for _, name := range escapes {
		if _, err := containedJoin(dir, name); err == nil {
			t.Errorf("containedJoin(%q, %q) = nil error, want error", dir, name)
		}
	}
}
