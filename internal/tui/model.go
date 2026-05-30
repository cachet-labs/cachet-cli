package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cachet-labs/cachet-cli/internal/core"
)

// tab identifies which list is active.
type tab int

const (
	tabFailures tab = iota
	tabCases
)

// mode is the current interaction mode of the model.
type mode int

const (
	modeList mode = iota
	modeDetail
	modeFilter
)

// Model is the bubbletea model backing the cachet browser TUI.
type Model struct {
	failures []*core.Failure
	cases    []*core.Case

	activeTab tab
	mode      mode

	// cursor is the index into the *filtered* slice for the active tab.
	failureCursor int
	caseCursor    int

	filter string

	width  int
	height int
}

// New constructs a Model from already-loaded failures and cases.
// Either slice may be nil/empty; the TUI renders a friendly empty state.
func New(failures []*core.Failure, cases []*core.Case) Model {
	return Model{
		failures:  failures,
		cases:     cases,
		activeTab: tabFailures,
		mode:      modeList,
	}
}

// Init implements tea.Model. The TUI has no startup command.
func (m Model) Init() tea.Cmd { return nil }

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Global quit (ctrl+c always quits, even while filtering).
	if msg.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}

	if m.mode == modeFilter {
		return m.handleFilterKey(msg)
	}

	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "j":
			m.moveDown()
			return m, nil
		case "k":
			m.moveUp()
			return m, nil
		case "/":
			if m.mode == modeList {
				m.mode = modeFilter
			}
			return m, nil
		}
	case tea.KeyUp:
		m.moveUp()
		return m, nil
	case tea.KeyDown:
		m.moveDown()
		return m, nil
	case tea.KeyTab, tea.KeyRight:
		m.switchTab()
		return m, nil
	case tea.KeyShiftTab, tea.KeyLeft:
		m.switchTab()
		return m, nil
	case tea.KeyEnter:
		if m.mode == modeList && m.hasSelection() {
			m.mode = modeDetail
		}
		return m, nil
	case tea.KeyEsc:
		switch m.mode {
		case modeDetail:
			m.mode = modeList
		case modeList:
			if m.filter != "" {
				m.clearFilter()
			}
		}
		return m, nil
	}
	return m, nil
}

func (m Model) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.clearFilter()
		m.mode = modeList
		return m, nil
	case tea.KeyEnter:
		// Commit the filter and return to list navigation.
		m.mode = modeList
		return m, nil
	case tea.KeyBackspace:
		if len(m.filter) > 0 {
			r := []rune(m.filter)
			m.filter = string(r[:len(r)-1])
			m.clampCursors()
		}
		return m, nil
	case tea.KeyRunes:
		m.filter += string(msg.Runes)
		m.clampCursors()
		return m, nil
	case tea.KeySpace:
		m.filter += " "
		m.clampCursors()
		return m, nil
	}
	return m, nil
}

// --- selection / movement helpers (operate on filtered slices) ---

// switchTab toggles between the two tabs and resets to list mode.
func (m *Model) switchTab() {
	if m.activeTab == tabFailures {
		m.activeTab = tabCases
	} else {
		m.activeTab = tabFailures
	}
	m.mode = modeList
	m.clampCursors()
}

func (m *Model) moveUp() {
	if m.activeTab == tabFailures {
		if m.failureCursor > 0 {
			m.failureCursor--
		}
	} else {
		if m.caseCursor > 0 {
			m.caseCursor--
		}
	}
}

func (m *Model) moveDown() {
	if m.activeTab == tabFailures {
		if m.failureCursor < m.filteredFailureCount()-1 {
			m.failureCursor++
		}
	} else {
		if m.caseCursor < m.filteredCaseCount()-1 {
			m.caseCursor++
		}
	}
}

func (m *Model) clampCursors() {
	if fc := m.filteredFailureCount(); m.failureCursor >= fc {
		m.failureCursor = max(0, fc-1)
	}
	if cc := m.filteredCaseCount(); m.caseCursor >= cc {
		m.caseCursor = max(0, cc-1)
	}
}

func (m *Model) clearFilter() {
	m.filter = ""
	m.clampCursors()
}

func (m Model) hasSelection() bool {
	if m.activeTab == tabFailures {
		return m.filteredFailureCount() > 0
	}
	return m.filteredCaseCount() > 0
}

// --- filtering ---

func failureMatches(f *core.Failure, q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	hay := strings.ToLower(strings.Join([]string{
		f.Fingerprint, f.Request.URL, f.Request.Method,
		f.Error.Type, f.Error.Message, f.ID,
	}, " "))
	return strings.Contains(hay, q)
}

func caseMatches(c *core.Case, q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	hay := strings.ToLower(strings.Join([]string{
		c.Fingerprint, c.Category, c.RootCause, c.Fix, c.ID,
	}, " "))
	return strings.Contains(hay, q)
}

func (m Model) filteredFailures() []*core.Failure {
	if m.filter == "" {
		return m.failures
	}
	out := make([]*core.Failure, 0, len(m.failures))
	for _, f := range m.failures {
		if failureMatches(f, m.filter) {
			out = append(out, f)
		}
	}
	return out
}

func (m Model) filteredCases() []*core.Case {
	if m.filter == "" {
		return m.cases
	}
	out := make([]*core.Case, 0, len(m.cases))
	for _, c := range m.cases {
		if caseMatches(c, m.filter) {
			out = append(out, c)
		}
	}
	return out
}

func (m Model) filteredFailureCount() int { return len(m.filteredFailures()) }
func (m Model) filteredCaseCount() int    { return len(m.filteredCases()) }

func (m Model) selectedFailure() *core.Failure {
	ff := m.filteredFailures()
	if m.failureCursor < 0 || m.failureCursor >= len(ff) {
		return nil
	}
	return ff[m.failureCursor]
}

func (m Model) selectedCase() *core.Case {
	cc := m.filteredCases()
	if m.caseCursor < 0 || m.caseCursor >= len(cc) {
		return nil
	}
	return cc[m.caseCursor]
}
