package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/cachet-labs/cachet-cli/internal/core"
)

const emptyFailuresHint = "No failures captured — run `cachet capture` or `cachet proxy`"
const emptyCasesHint = "No resolved cases yet — run `cachet ask` then `cachet verify` to build the library"

var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("231")).
			Background(lipgloss.Color("63")).
			Padding(0, 1)

	tabActiveStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("231")).
			Background(lipgloss.Color("63")).
			Padding(0, 2)

	tabInactiveStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("245")).
				Padding(0, 2)

	selectedRowStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("231")).
				Background(lipgloss.Color("57"))

	rowStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("252"))

	dimStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("244"))

	labelStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("75"))

	helpStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("240"))

	emptyStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("244")).
			Italic(true).
			Padding(1, 2)
)

// View implements tea.Model.
func (m Model) View() string {
	var b strings.Builder

	b.WriteString(m.header())
	b.WriteString("\n\n")

	switch m.mode {
	case modeDetail:
		b.WriteString(m.detailView())
	default: // modeList and modeFilter both show the list
		b.WriteString(m.listView())
	}

	b.WriteString("\n")
	b.WriteString(m.footer())
	return b.String()
}

func (m Model) header() string {
	title := titleStyle.Render(" cachet ")

	failTab := fmt.Sprintf("Failures (%d)", len(m.failures))
	caseTab := fmt.Sprintf("Cases (%d)", len(m.cases))

	if m.activeTab == tabFailures {
		failTab = tabActiveStyle.Render(failTab)
		caseTab = tabInactiveStyle.Render(caseTab)
	} else {
		failTab = tabInactiveStyle.Render(failTab)
		caseTab = tabActiveStyle.Render(caseTab)
	}

	return lipgloss.JoinHorizontal(lipgloss.Top, title, "  ", failTab, caseTab)
}

func (m Model) listView() string {
	if m.activeTab == tabFailures {
		return m.failureList()
	}
	return m.caseList()
}

func (m Model) failureList() string {
	ff := m.filteredFailures()
	if len(m.failures) == 0 {
		return emptyStyle.Render(emptyFailuresHint)
	}
	if len(ff) == 0 {
		return emptyStyle.Render(fmt.Sprintf("No failures match %q", m.filter))
	}

	var b strings.Builder
	for i, f := range ff {
		marker := "  "
		if i == m.failureCursor {
			marker = "▸ "
		}
		line := fmt.Sprintf("%s%-4s %-3d  %s",
			marker, f.Request.Method, f.Response.Status, f.Fingerprint)
		meta := dimStyle.Render(fmt.Sprintf("   %s  %s", f.ID, f.Request.URL))
		if i == m.failureCursor {
			b.WriteString(selectedRowStyle.Render(line))
		} else {
			b.WriteString(rowStyle.Render(line))
		}
		b.WriteString("\n")
		b.WriteString(meta)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m Model) caseList() string {
	cc := m.filteredCases()
	if len(m.cases) == 0 {
		return emptyStyle.Render(emptyCasesHint)
	}
	if len(cc) == 0 {
		return emptyStyle.Render(fmt.Sprintf("No cases match %q", m.filter))
	}

	var b strings.Builder
	for i, c := range cc {
		marker := "  "
		if i == m.caseCursor {
			marker = "▸ "
		}
		line := fmt.Sprintf("%s%-10s %4.0f%%  %s",
			marker, truncate(c.Category, 10), c.Confidence*100, c.Fingerprint)
		meta := dimStyle.Render(fmt.Sprintf("   %s  %s", c.ID, truncate(c.RootCause, 70)))
		if i == m.caseCursor {
			b.WriteString(selectedRowStyle.Render(line))
		} else {
			b.WriteString(rowStyle.Render(line))
		}
		b.WriteString("\n")
		b.WriteString(meta)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m Model) detailView() string {
	if m.activeTab == tabFailures {
		f := m.selectedFailure()
		if f == nil {
			return emptyStyle.Render(emptyFailuresHint)
		}
		return m.failureDetail(f)
	}
	c := m.selectedCase()
	if c == nil {
		return emptyStyle.Render(emptyCasesHint)
	}
	return m.caseDetail(c)
}

func (m Model) failureDetail(f *core.Failure) string {
	var b strings.Builder
	b.WriteString(labelStyle.Render("Failure ") + dimStyle.Render(f.ID) + "\n\n")
	b.WriteString(field("Method", f.Request.Method))
	b.WriteString(field("URL", f.Request.URL))
	b.WriteString(field("Status", fmt.Sprintf("%d", f.Response.Status)))
	b.WriteString(field("Error Type", f.Error.Type))
	b.WriteString(field("Error Msg", f.Error.Message))
	b.WriteString(field("Fingerprint", f.Fingerprint))
	b.WriteString(field("Captured", f.CapturedAt.Format("2006-01-02 15:04:05 MST")))

	body := pickBody(f)
	if body != "" {
		b.WriteString("\n" + labelStyle.Render("Body") + "\n")
		b.WriteString(rowStyle.Render(truncateBody(body, m.bodyBudget())))
		b.WriteString("\n")
	}
	return b.String()
}

func (m Model) caseDetail(c *core.Case) string {
	var b strings.Builder
	b.WriteString(labelStyle.Render("Case ") + dimStyle.Render(c.ID) + "\n\n")
	b.WriteString(field("Fingerprint", c.Fingerprint))
	b.WriteString(field("Category", c.Category))
	b.WriteString(field("Confidence", fmt.Sprintf("%.0f%%", c.Confidence*100)))
	b.WriteString(field("Created", c.CreatedAt.Format("2006-01-02 15:04:05 MST")))
	b.WriteString("\n" + labelStyle.Render("Root Cause") + "\n")
	b.WriteString(rowStyle.Render(wrap(c.RootCause, m.contentWidth())) + "\n")
	b.WriteString("\n" + labelStyle.Render("Fix") + "\n")
	b.WriteString(rowStyle.Render(wrap(c.Fix, m.contentWidth())) + "\n")
	return b.String()
}

func (m Model) footer() string {
	var keys string
	switch m.mode {
	case modeDetail:
		keys = "esc back · tab switch tab · q quit"
	case modeFilter:
		keys = fmt.Sprintf("filter: %s_   (enter apply · esc clear)", m.filter)
	default:
		keys = "↑/↓ j/k move · tab switch · enter detail · / filter · q quit"
		if m.filter != "" {
			keys = fmt.Sprintf("filter %q active (esc clear) · %s", m.filter, keys)
		}
	}
	return helpStyle.Render(keys)
}

// --- helpers ---

func field(label, value string) string {
	if value == "" {
		value = dimStyle.Render("(none)")
	}
	return labelStyle.Render(fmt.Sprintf("%-12s ", label+":")) + value + "\n"
}

func pickBody(f *core.Failure) string {
	if f.Response.Body != "" {
		return f.Response.Body
	}
	return f.Request.Body
}

// contentWidth returns a sane wrap width even when no WindowSizeMsg arrived.
func (m Model) contentWidth() int {
	w := m.width - 4
	if w < 20 {
		return 80
	}
	return w
}

// bodyBudget bounds how much body text the detail view shows.
func (m Model) bodyBudget() int {
	h := m.height
	if h <= 0 {
		h = 24
	}
	// rough: leave room for the header/fields/footer
	budget := (h - 14) * m.contentWidth()
	if budget < 200 {
		budget = 200
	}
	return budget
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

func truncateBody(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "\n… (truncated)"
}

// wrap performs simple word wrapping at width w.
func wrap(s string, w int) string {
	if w <= 0 {
		return s
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return s
	}
	var b strings.Builder
	lineLen := 0
	for i, word := range words {
		wl := len([]rune(word))
		if i > 0 {
			if lineLen+1+wl > w {
				b.WriteString("\n")
				lineLen = 0
			} else {
				b.WriteString(" ")
				lineLen++
			}
		}
		b.WriteString(word)
		lineLen += wl
	}
	return b.String()
}
