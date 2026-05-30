package cmd

import (
	"fmt"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/tui"
	"github.com/spf13/cobra"
)

var tuiCmd = &cobra.Command{
	Use:   "tui",
	Short: "Browse captured failures and resolved cases interactively",
	Long: `Open an interactive terminal UI to browse recent failures and the case
library. Tab switches panes, / filters, enter opens detail, q quits.`,
	RunE: runTUI,
}

func init() {
	rootCmd.AddCommand(tuiCmd)
}

func runTUI(cmd *cobra.Command, args []string) error {
	failures, err := loadRecentFailures()
	if err != nil {
		return err
	}
	cases, err := loadAllCases()
	if err != nil {
		return err
	}
	return tui.Run(failures, cases)
}

// loadRecentFailures reads every captured failure from the local store.
func loadRecentFailures() ([]*core.Failure, error) {
	store := newLocalStore()
	ids, err := store.ListIDs()
	if err != nil {
		return nil, fmt.Errorf("list failures: %w", err)
	}
	var out []*core.Failure
	for _, id := range ids {
		f, err := store.ReadFailure(id)
		if err != nil {
			continue
		}
		out = append(out, f)
	}
	return out, nil
}

// loadAllCases reads every resolved case from the global store.
func loadAllCases() ([]*core.Case, error) {
	gs, err := newGlobalStore()
	if err != nil {
		return nil, err
	}
	return gs.ListCases()
}
