package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/cachet-labs/cachet-cli/internal/mcp"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/spf13/cobra"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Run an MCP server exposing cachet's memory to AI agents",
	Long: `Start a Model Context Protocol (MCP) server on stdio so AI coding agents
(Claude Code, Cursor, Windsurf) can query cachet's failure and case memory
directly while debugging — no copy-paste.

Tools exposed: list_recent_failures, get_failure, get_latest_failure,
search_cases, build_prompt.

Add to an MCP client config, e.g. Claude Code:
  { "mcpServers": { "cachet": { "command": "cachet", "args": ["mcp"] } } }`,
	RunE: runMCP,
}

func init() {
	rootCmd.AddCommand(mcpCmd)
}

func runMCP(cmd *cobra.Command, args []string) error {
	base, err := storage.DefaultBaseDir()
	if err != nil {
		return err
	}
	stores, err := mcp.NewLiveStores(localRecentDir, base)
	if err != nil {
		return fmt.Errorf("open stores: %w", err)
	}
	// Serve over stdio until the client closes stdin.
	return mcp.NewServer(stores).Serve(context.Background(), os.Stdin, os.Stdout)
}
