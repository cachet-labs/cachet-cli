package cmd

import (
	"fmt"

	"github.com/cachet-labs/cachet-cli/internal/ui"
	"github.com/spf13/cobra"
)

var (
	pruneRecent  bool
	pruneMinConf float64
	pruneYes     bool
)

var pruneCmd = &cobra.Command{
	Use:   "prune",
	Short: "Clean up captured failures and low-confidence cases",
	Long: `Reclaim space and keep memory healthy:
  --recent              delete all captured failures in .cachet/recent
  --min-confidence <f>  delete resolved cases below a confidence threshold

By default prune asks for confirmation; pass --yes to skip the prompt.

  cachet prune --recent
  cachet prune --min-confidence 0.5`,
	RunE: runPrune,
}

func init() {
	pruneCmd.Flags().BoolVar(&pruneRecent, "recent", false, "delete all captured failures (.cachet/recent)")
	pruneCmd.Flags().Float64Var(&pruneMinConf, "min-confidence", -1, "delete cases with confidence below this value")
	pruneCmd.Flags().BoolVar(&pruneYes, "yes", false, "skip the confirmation prompt")
	rootCmd.AddCommand(pruneCmd)
}

func runPrune(cmd *cobra.Command, args []string) error {
	if !pruneRecent && pruneMinConf < 0 {
		return fmt.Errorf("nothing to do — pass --recent and/or --min-confidence <f>")
	}

	if !pruneYes {
		ui.Warn("This permanently deletes data. Re-run with --yes to proceed.")
		return nil
	}

	var deletedFailures, deletedCases int

	if pruneRecent {
		store := newLocalStore()
		ids, err := store.ListIDs()
		if err != nil {
			return fmt.Errorf("list failures: %w", err)
		}
		for _, id := range ids {
			if err := store.DeleteFailure(id); err == nil {
				deletedFailures++
			}
		}
	}

	if pruneMinConf >= 0 {
		gs, err := newGlobalStore()
		if err != nil {
			return err
		}
		cases, err := gs.ListCases()
		if err != nil {
			return fmt.Errorf("list cases: %w", err)
		}
		for _, c := range cases {
			if c.Confidence < pruneMinConf {
				if err := gs.DeleteCase(c.ID); err == nil {
					deletedCases++
				}
			}
		}
		// Rebuild the index so pruned cases are dropped from lookups.
		if idx, err := newIndex(); err == nil {
			_ = idx.RebuildFromCases(gs.Dir())
		}
	}

	fmt.Println()
	ui.Success(fmt.Sprintf("Pruned %d failure(s) and %d case(s)", deletedFailures, deletedCases))
	fmt.Println()
	return nil
}
