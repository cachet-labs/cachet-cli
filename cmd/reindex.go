package cmd

import (
	"fmt"

	"github.com/cachet-labs/cachet-cli/internal/ui"
	"github.com/spf13/cobra"
)

var reindexCmd = &cobra.Command{
	Use:   "reindex",
	Short: "Rebuild the fingerprint index from stored cases",
	Long: `Reconstruct ~/.cachet/index.json by scanning the case files, which are the
source of truth. Use this if the index was lost or corrupted (cachet recovers
from corruption automatically, but this repopulates the entries).`,
	RunE: runReindex,
}

func init() {
	rootCmd.AddCommand(reindexCmd)
}

func runReindex(cmd *cobra.Command, args []string) error {
	gs, err := newGlobalStore()
	if err != nil {
		return err
	}
	idx, err := newIndex()
	if err != nil {
		return err
	}
	if err := idx.RebuildFromCases(gs.Dir()); err != nil {
		return fmt.Errorf("rebuild index: %w", err)
	}

	fmt.Println()
	ui.Success("Index rebuilt from cases")
	fmt.Println()
	return nil
}
