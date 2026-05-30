package cmd

import (
	"fmt"

	"github.com/cachet-labs/cachet-cli/internal/analytics"
	"github.com/cachet-labs/cachet-cli/internal/ui"
	"github.com/spf13/cobra"
)

var statsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Show recurrence, category trends, and regressions across your memory",
	Long: `Aggregate insight over stored failures and resolved cases: how often each
failure recurs, category breakdown, and regressions (fingerprints that were
resolved but are failing again).`,
	RunE: runStats,
}

func init() {
	statsCmd.Flags().BoolVar(&outputJSON, "json", false, "output machine-readable JSON")
	rootCmd.AddCommand(statsCmd)
}

func runStats(cmd *cobra.Command, args []string) error {
	failures, err := loadRecentFailures()
	if err != nil {
		return err
	}
	cases, err := loadAllCases()
	if err != nil {
		return err
	}

	report := analytics.Compute(cases, failures)

	if outputJSON {
		return printJSON(report)
	}

	if report.TotalCases == 0 && report.TotalFailures == 0 {
		fmt.Println()
		ui.Hint("No data yet. Capture failures and run `cachet verify` to build memory.")
		fmt.Println()
		return nil
	}

	fmt.Println()
	ui.SectionHeader("Overview")
	ui.KV(
		"Cases", fmt.Sprintf("%d", report.TotalCases),
		"Failures", fmt.Sprintf("%d", report.TotalFailures),
		"Distinct fingerprints", fmt.Sprintf("%d", report.DistinctFingerprints),
		"Avg confidence", ui.ConfidencePct(report.AvgConfidence),
	)

	if len(report.ByCategory) > 0 {
		fmt.Println()
		ui.SectionHeader("By category")
		rows := make([][]string, len(report.ByCategory))
		for i, c := range report.ByCategory {
			rows[i] = []string{ui.CategoryBadge(c.Category), fmt.Sprintf("%d", c.Count)}
		}
		ui.Table([]string{"CATEGORY", "COUNT"}, rows)
	}

	if len(report.TopRecurring) > 0 {
		fmt.Println()
		ui.SectionHeader("Top recurring")
		n := len(report.TopRecurring)
		if n > 10 {
			n = 10
		}
		rows := make([][]string, n)
		for i := 0; i < n; i++ {
			s := report.TopRecurring[i]
			rows[i] = []string{
				s.Fingerprint,
				fmt.Sprintf("%d", s.FailureCount+s.CaseCount),
				s.LastSeen.Format("2006-01-02 15:04"),
			}
		}
		ui.Table([]string{"FINGERPRINT", "OCCURRENCES", "LAST SEEN"}, rows)
	}

	if len(report.Regressions) > 0 {
		fmt.Println()
		ui.SectionHeader("⚠ Regressions (resolved, then failing again)")
		rows := make([][]string, len(report.Regressions))
		for i, s := range report.Regressions {
			rows[i] = []string{s.Fingerprint, s.LastSeen.Format("2006-01-02 15:04")}
		}
		ui.Table([]string{"FINGERPRINT", "BROKE AGAIN"}, rows)
	}

	fmt.Println()
	return nil
}
