package cmd

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/llm"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/cachet-labs/cachet-cli/internal/ui"
	"github.com/spf13/cobra"
)

// minVerifyConfidence is the floor below which a resolved case is considered too
// uncertain to trust. Such cases are still stored (the user explicitly verified)
// but are flagged, and the ask-side injection filter excludes them anyway.
const minVerifyConfidence = 0.5

var (
	verifyNoReplay bool
	verifyBaseURL  string
	verifyDiffRef  string
	verifyLatest   bool
)

var verifyCmd = &cobra.Command{
	Use:   "verify [failure-id]",
	Short: "Resolve a failure: replay + diff → AI extracts root cause → stores Case",
	Long: `Mark a failure as resolved by capturing the git diff and optionally replaying
the request. The LLM extracts a structured Case (root cause, fix, category,
confidence) which is stored globally and indexed for future ` + "`cachet ask`" + ` calls.

  cachet verify <id>                  # replay + git diff of the fix
  cachet verify --latest              # verify the most recently captured failure
  cachet verify <id> --no-replay      # diff only (safe for non-idempotent endpoints)
  cachet verify <id> --diff HEAD~2    # custom git base ref
  cachet verify <id> --base-url https://api.example.com`,
	Args: cobra.RangeArgs(0, 1),
	RunE: runVerify,
}

func init() {
	verifyCmd.Flags().BoolVar(&verifyNoReplay, "no-replay", false, "skip request replay, use diff only")
	verifyCmd.Flags().BoolVar(&verifyLatest, "latest", false, "verify the most recently captured failure")
	verifyCmd.Flags().StringVar(&verifyBaseURL, "base-url", "", "base URL for replaying relative paths")
	verifyCmd.Flags().StringVar(&verifyDiffRef, "diff", "HEAD~1", "git base ref for a committed fix diff")
	rootCmd.AddCommand(verifyCmd)
}

func runVerify(cmd *cobra.Command, args []string) error {
	localStore := newLocalStore()

	var id string
	if verifyLatest {
		latest, err := localStore.LatestID()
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

	failure, err := localStore.ReadFailure(id)
	if err != nil {
		return err
	}

	// ── Step 1: optional replay ───────────────────────────────────────────────
	if !verifyNoReplay {
		targetURL, err := resolveURL(failure.Request.URL, verifyBaseURL)
		if err != nil {
			ui.Warn(fmt.Sprintf("skipping replay: %v", err))
		} else {
			if ui.IsTTY() {
				ui.Info(fmt.Sprintf("replaying  %s %s", failure.Request.Method, targetURL))
			}
			status, _, replayErr := doRequest(
				failure.Request.Method, targetURL,
				failure.Request.Headers, failure.Request.Body,
			)
			if replayErr != nil {
				ui.Warn(fmt.Sprintf("replay failed: %v — continuing with diff only", replayErr))
			} else if status >= 500 {
				ui.Warn(fmt.Sprintf("replay returned %d — the fix may not be deployed yet", status))
			} else if ui.IsTTY() {
				ui.Success(fmt.Sprintf("replay returned %d — endpoint looks healthy", status))
			}
		}
	}

	// ── Step 2: git diff (redacted before it ever reaches the LLM) ─────────────
	diff, err := gitDiff(verifyDiffRef)
	if err != nil {
		ui.Warn(fmt.Sprintf("could not get git diff: %v — continuing without it", err))
		diff = ""
	}
	if diff == "" {
		ui.Warn("no git diff captured — the resolution will rely on the failure alone and may be less reliable")
	} else if ui.IsTTY() {
		lines := len(strings.Split(strings.TrimSpace(diff), "\n"))
		ui.Info(fmt.Sprintf("captured git diff (%d lines)", lines))
	}

	// CRITICAL: a fix diff is the single highest-secret-density input in cachet
	// (it routinely ADDS API keys, connection strings, .env edits). Redaction is
	// the #1 invariant — run it before the diff is ever sent to a third party.
	redactor, err := core.NewRedactor(cfg.Redact.Headers, cfg.Redact.Patterns)
	if err != nil {
		return fmt.Errorf("create redactor: %w", err)
	}
	diff = redactor.RedactString(diff)

	// ── Step 3: resolver prompt ───────────────────────────────────────────────
	adapter := selectAdapter(cfg)
	if _, ok := adapter.(*llm.StdoutAdapter); ok {
		return fmt.Errorf("verify requires an LLM — set provider and apiKey in cachet.config.json")
	}

	prompt := core.BuildResolverPrompt(failure, diff)
	if ui.IsTTY() {
		ui.Info(fmt.Sprintf("sending resolver prompt to %s…", cfg.Provider))
		fmt.Println()
	}

	response, err := adapter.Ask(prompt)
	if err != nil {
		return fmt.Errorf("resolver LLM call: %w", err)
	}

	// ── Step 4: parse + dedup + store ─────────────────────────────────────────
	resolvedCase, err := core.ParseResolverResponse(response, failure.Fingerprint)
	if err != nil {
		return fmt.Errorf("parse resolver response: %w\n\nRaw response:\n%s", err, response)
	}

	if resolvedCase.Confidence < minVerifyConfidence {
		ui.Warn(fmt.Sprintf(
			"resolver confidence %.0f%% is below %.0f%% — storing, but it will not be injected into future prompts",
			resolvedCase.Confidence*100, minVerifyConfidence*100))
	}

	gs, err := newGlobalStore()
	if err != nil {
		return fmt.Errorf("open global store: %w", err)
	}
	idx, err := newIndex()
	if err != nil {
		return fmt.Errorf("open index: %w", err)
	}

	// Dedup: re-running verify on a recurring failure must not append a near-
	// identical case under the same fingerprint, which would inflate prompt
	// tokens and bias recall toward the most-duplicated resolution.
	if existingID, dup := duplicateCaseID(gs, idx, resolvedCase); dup {
		fmt.Println()
		ui.Success("This resolution already exists in memory — not duplicating")
		ui.KV("Existing Case", existingID, "Fingerprint", resolvedCase.Fingerprint)
		fmt.Println()
		return nil
	}

	// Tier-2 recall: if an embedding provider is configured, embed the case text
	// now and store the vector on the case so future near-miss failures can find
	// it semantically. Best-effort — a failed embedding never blocks storing.
	if emb := selectEmbeddingAdapter(cfg); emb != nil {
		if vec, err := emb.Embed(resolvedCase.EmbedText()); err != nil {
			ui.Warn(fmt.Sprintf("embedding skipped: %v", err))
		} else {
			resolvedCase.Embedding = vec
		}
	}

	if err := gs.WriteCase(resolvedCase); err != nil {
		return fmt.Errorf("store case: %w", err)
	}
	if err := idx.Add(resolvedCase.Fingerprint, resolvedCase.ID); err != nil {
		return fmt.Errorf("update index: %w", err)
	}

	// ── Step 5: output ────────────────────────────────────────────────────────
	fmt.Println()
	ui.Success("Case resolved and stored")
	fmt.Println()
	ui.KV(
		"Case ID", resolvedCase.ID,
		"Fingerprint", resolvedCase.Fingerprint,
		"Category", ui.CategoryBadge(resolvedCase.Category),
		"Confidence", ui.ConfidencePct(resolvedCase.Confidence),
	)
	fmt.Println()
	ui.Hint("Root Cause: " + resolvedCase.RootCause)
	ui.Hint("Fix:        " + resolvedCase.Fix)
	fmt.Println()
	ui.Hint("This case will now surface in future `cachet ask` prompts for similar failures")
	fmt.Println()

	return nil
}

// duplicateCaseID reports whether a case with the same fingerprint and an
// equivalent (whitespace/case-normalized) root cause + fix already exists,
// returning its ID. It checks the index entries for the fingerprint.
func duplicateCaseID(gs *storage.GlobalStore, idx *storage.Index, c *core.Case) (string, bool) {
	norm := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	target := norm(c.RootCause) + "||" + norm(c.Fix)
	for _, cid := range idx.Lookup(c.Fingerprint) {
		existing, err := gs.ReadCase(cid)
		if err != nil {
			continue
		}
		if norm(existing.RootCause)+"||"+norm(existing.Fix) == target {
			return cid, true
		}
	}
	return "", false
}

// gitDiff returns the diff representing the fix. It prefers uncommitted
// working-tree changes (the common case mid-debugging); if the tree is clean it
// falls back to the last commit (baseRef..HEAD); and on a single-commit repo
// where baseRef does not exist it shows the whole HEAD commit. This avoids the
// old `git diff HEAD~1` bug, which compared the working tree against the commit
// before HEAD and broke entirely on single-commit repos.
func gitDiff(baseRef string) (string, error) {
	if out, err := exec.Command("git", "diff").Output(); err == nil && strings.TrimSpace(string(out)) != "" {
		return string(out), nil
	}
	out, err := exec.Command("git", "diff", baseRef, "HEAD").Output()
	if err != nil {
		// baseRef likely doesn't exist (single-commit repo) — show HEAD itself.
		if shown, serr := exec.Command("git", "show", "--format=", "HEAD").Output(); serr == nil {
			return string(shown), nil
		}
		return "", fmt.Errorf("git diff %s HEAD: %w", baseRef, err)
	}
	return string(out), nil
}
