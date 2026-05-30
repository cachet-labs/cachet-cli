package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/ingest"
	"github.com/cachet-labs/cachet-cli/internal/ui"
	"github.com/spf13/cobra"
)

var servePort int

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Run an HTTP ingest endpoint for app/framework integrations",
	Long: `Start an HTTP server that accepts failure reports from your running app and
runs them through the mandatory redact→fingerprint→store pipeline. Point a thin
middleware (see examples/) at it so failures are captured at the source with
full stack traces.

  cachet serve --port 8088
  curl -XPOST localhost:8088/ingest -d '{"request":{...},"response":{...},"error":{...}}'`,
	RunE: runServe,
}

func init() {
	serveCmd.Flags().IntVar(&servePort, "port", 8088, "port to listen on (bound to 127.0.0.1)")
	rootCmd.AddCommand(serveCmd)
}

func runServe(cmd *cobra.Command, args []string) error {
	store := newLocalStore()
	addr := fmt.Sprintf("127.0.0.1:%d", servePort)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ui.Info(fmt.Sprintf("ingest endpoint listening on http://%s  (POST /ingest)", addr))
	ui.Hint("wire a middleware from examples/ to capture failures automatically")

	return ingest.ListenAndServe(ctx, addr, cfg, store, func(f *core.Failure) {
		ui.Success(fmt.Sprintf("captured %s  %s", f.ID, f.Fingerprint))
	})
}
