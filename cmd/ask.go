package cmd

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/llm"
	"github.com/cachet-labs/cachet-cli/internal/ui"
	"github.com/cachet-labs/cachet-cli/pkg/config"
	"github.com/spf13/cobra"
)

// minCaseConfidence is the minimum confidence required for a past case to be
// injected into the ask prompt.
const minCaseConfidence = 0.5

var (
	askClipboard bool
	askLatest    bool
)

var askCmd = &cobra.Command{
	Use:   "ask [failure-id]",
	Short: "Diagnose a failure with AI",
	Long: `Build a structured prompt for the failure and send it to the configured LLM.

If no LLM is configured the prompt is printed to stdout (pipe-ready):
  cachet ask <id> | pbcopy
  cachet ask <id> --clipboard
  cachet ask --latest`,
	Args: cobra.RangeArgs(0, 1),
	RunE: runAsk,
}

func init() {
	askCmd.Flags().BoolVar(&askClipboard, "clipboard", false, "copy response to clipboard")
	askCmd.Flags().BoolVar(&askLatest, "latest", false, "diagnose the most recently captured failure")
	askCmd.Flags().BoolVar(&outputJSON, "json", false, "output machine-readable JSON {fingerprint, diagnosis}")
	rootCmd.AddCommand(askCmd)
}

func runAsk(cmd *cobra.Command, args []string) error {
	var id string
	if askLatest {
		latest, err := newLocalStore().LatestID()
		if err != nil {
			return err
		}
		if latest == "" {
			return fmt.Errorf("no failures captured yet")
		}
		id = latest
	} else {
		if len(args) == 0 {
			return fmt.Errorf("provide a failure ID or use --latest")
		}
		id = args[0]
	}

	localStore := newLocalStore()
	failure, err := localStore.ReadFailure(id)
	if err != nil {
		return err
	}

	// Inject up to 3 similar cases above the confidence threshold.
	cases, err := loadSimilarCases(failure)
	if err != nil {
		ui.Info(fmt.Sprintf("could not load similar cases: %v", err))
	}
	if ui.IsTTY() && len(cases) > 0 {
		ui.Info(fmt.Sprintf("found %d similar case(s) — injecting into prompt", len(cases)))
	}

	prompt := core.BuildPrompt(failure, cases)
	adapter := selectAdapter(cfg)

	// Machine-readable mode: never print the styled box or the prompt side-effect.
	// With no LLM configured we return the built prompt + matched cases; with an
	// LLM we return the diagnosis text.
	if outputJSON {
		if _, isStdout := adapter.(*llm.StdoutAdapter); isStdout {
			return printJSON(map[string]any{
				"failure_id":    failure.ID,
				"fingerprint":   failure.Fingerprint,
				"similar_cases": cases,
				"prompt":        prompt,
			})
		}
		response, err := adapter.Ask(prompt)
		if err != nil {
			return fmt.Errorf("ask: %w", err)
		}
		return printJSON(map[string]any{
			"failure_id":    failure.ID,
			"fingerprint":   failure.Fingerprint,
			"similar_cases": cases,
			"diagnosis":     response,
		})
	}

	switch adapter.(type) {
	case *llm.StdoutAdapter:
		if ui.IsTTY() {
			ui.Warn("No LLM configured — printing prompt (pipe-ready)")
			fmt.Println()
		}
	default:
		if ui.IsTTY() {
			ui.Info("Sending to " + cfg.Provider + " (" + cfg.Model + ")…")
			fmt.Println()
		}
	}

	response, err := adapter.Ask(prompt)
	if err != nil {
		return fmt.Errorf("ask: %w", err)
	}

	// StdoutAdapter printed the prompt directly; nothing left to do.
	if _, isStdout := adapter.(*llm.StdoutAdapter); isStdout {
		return nil
	}

	ui.DiagnosisBox(failure.Fingerprint, response)

	if askClipboard {
		if err := copyToClipboard(response); err != nil {
			ui.Warn(fmt.Sprintf("clipboard copy failed: %v", err))
		} else if ui.IsTTY() {
			ui.Success("Response copied to clipboard")
		}
	}

	// Nudge toward the moat-building step. `verify` is the only command that
	// writes a Case to memory, and it was previously undiscoverable — so the
	// case store stayed empty and every ask was a cold start. Surfacing it here
	// is what makes the learning flywheel actually spin.
	if ui.IsTTY() {
		fmt.Println()
		ui.Hint("When you've fixed it, run:  cachet verify --latest   (records the fix in memory)")
		fmt.Println()
	}

	return nil
}

// maxInjectedCases caps how many past cases are injected into a prompt.
const maxInjectedCases = 3

// minEmbeddingSimilarity is the cosine-similarity floor for a semantically-
// recalled case to be trusted enough to inject.
const minEmbeddingSimilarity = 0.6

// loadSimilarCases returns up to maxInjectedCases past cases relevant to the
// failure, ranked by similarity across three tiers:
//   - Tier 1: exact fingerprint hits from the index.
//   - Tier 2: component-wise scoring (route/error-type/method/status-class) via
//     core.RankCases, so near-identical failures (500 vs 503, timeout vs
//     read_timeout) still resurface the right fix.
//   - Tier 3: semantic similarity via embeddings (when configured), catching
//     cases that share neither fingerprint nor components but the same meaning.
//
// Tiers run only as needed: tier 3 (which may make a network call) fires only
// when the cheap tiers leave us short of maxInjectedCases AND embeddings are on.
func loadSimilarCases(failure *core.Failure) ([]*core.Case, error) {
	fingerprint := failure.Fingerprint
	gs, err := newGlobalStore()
	if err != nil {
		return nil, fmt.Errorf("load global store: %w", err)
	}

	seen := map[string]bool{}
	var cases []*core.Case
	add := func(c *core.Case) {
		if !seen[c.ID] {
			seen[c.ID] = true
			cases = append(cases, c)
		}
	}

	// Tier 1: exact fingerprint hits from the index.
	if idx, err := newIndex(); err == nil {
		for _, cid := range idx.Lookup(fingerprint) {
			c, err := gs.ReadCase(cid)
			if err != nil || c.Confidence < minCaseConfidence {
				continue
			}
			add(c)
		}
	}
	if len(cases) >= maxInjectedCases {
		return cases[:maxInjectedCases], nil
	}

	// Load the rest of the store once, for tiers 2 and 3.
	all, err := gs.ListCases()
	if err != nil {
		return cases, nil // return whatever the exact tier found
	}
	candidates := make([]*core.Case, 0, len(all))
	for _, c := range all {
		if seen[c.ID] || c.Confidence < minCaseConfidence {
			continue
		}
		candidates = append(candidates, c)
	}

	// Tier 2: component-wise ranked fallback.
	for _, c := range core.RankCases(fingerprint, candidates) {
		if len(cases) >= maxInjectedCases {
			return cases, nil
		}
		add(c)
	}
	if len(cases) >= maxInjectedCases {
		return cases, nil
	}

	// Tier 3: semantic (embedding) recall — only if still short and configured.
	if emb := selectEmbeddingAdapter(cfg); emb != nil {
		if vec, err := emb.Embed(core.FailureEmbedText(failure)); err == nil {
			for _, sc := range core.RankCasesByEmbedding(vec, candidates, minEmbeddingSimilarity) {
				if len(cases) >= maxInjectedCases {
					break
				}
				add(sc.Case)
			}
		} else if ui.IsTTY() {
			ui.Info(fmt.Sprintf("semantic recall skipped: %v", err))
		}
	}

	return cases, nil
}

// selectAdapter returns the appropriate LLM adapter based on config.
func selectAdapter(cfg *config.Config) llm.Adapter {
	if cfg == nil || cfg.APIKey == "" {
		return &llm.StdoutAdapter{}
	}
	switch cfg.Provider {
	case "anthropic":
		return llm.NewAnthropicAdapter(cfg.APIKey, cfg.Model, cfg.Temperature)
	case "openai":
		return llm.NewOpenAIAdapter(cfg.APIKey, cfg.Model, cfg.Temperature)
	}
	return &llm.StdoutAdapter{}
}

// copyToClipboard writes text to the system clipboard.
func copyToClipboard(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "linux":
		if _, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.Command("xclip", "-selection", "clipboard")
		} else if _, err := exec.LookPath("xsel"); err == nil {
			cmd = exec.Command("xsel", "--clipboard", "--input")
		} else {
			return fmt.Errorf("no clipboard utility found (install xclip or xsel)")
		}
	case "windows":
		cmd = exec.Command("clip")
	default:
		return fmt.Errorf("clipboard not supported on %s", runtime.GOOS)
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
