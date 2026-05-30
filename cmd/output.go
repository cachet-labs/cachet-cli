package cmd

import (
	"encoding/json"
	"fmt"
	"os"
)

// outputJSON is the persistent --json flag. When set, commands that support it
// print machine-readable JSON to stdout instead of the styled human view, so the
// output can be piped to jq or consumed by editor extensions and agents.
var outputJSON bool

// printJSON marshals v as indented JSON to stdout.
func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode json: %w", err)
	}
	return nil
}
