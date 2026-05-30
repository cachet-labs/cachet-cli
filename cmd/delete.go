package cmd

import (
	"fmt"

	"github.com/cachet-labs/cachet-cli/internal/ui"
	"github.com/spf13/cobra"
)

var deleteCmd = &cobra.Command{
	Use:   "delete <case-id>",
	Short: "Delete a resolved case from memory",
	Long: `Remove a case from ~/.cachet/cases and rebuild the fingerprint index so it
no longer appears in future diagnoses. Use this to purge a bad or low-quality
resolution.`,
	Args: cobra.ExactArgs(1),
	RunE: runDelete,
}

func init() {
	rootCmd.AddCommand(deleteCmd)
}

func runDelete(cmd *cobra.Command, args []string) error {
	id := args[0]

	gs, err := newGlobalStore()
	if err != nil {
		return err
	}
	if err := gs.DeleteCase(id); err != nil {
		return err
	}

	// Rebuild the index from the surviving cases so the deleted id is dropped.
	if idx, err := newIndex(); err == nil {
		_ = idx.RebuildFromCases(gs.Dir())
	}

	fmt.Println()
	ui.Success("Deleted case " + id)
	fmt.Println()
	return nil
}
