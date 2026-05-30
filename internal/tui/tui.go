// Package tui provides an interactive terminal UI for browsing captured
// failures and the resolved-case library. It is a pure bubbletea Model:
// the cmd layer loads data from disk and passes it in; the TUI never reads
// the filesystem or makes network calls.
package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/cachet-labs/cachet-cli/internal/core"
)

// Run builds a Model from the provided data and runs the bubbletea program.
// It blocks until the user quits and returns any program error.
func Run(failures []*core.Failure, cases []*core.Case) error {
	m := New(failures, cases)
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}
