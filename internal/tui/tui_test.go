package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cachet-labs/cachet-cli/internal/core"
)

func sampleFailures() []*core.Failure {
	return []*core.Failure{
		{
			ID:          "f_aaa",
			CapturedAt:  time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
			Request:     core.Request{Method: "GET", URL: "https://api.example.com/users/123", Body: "{\"q\":1}"},
			Response:    core.Response{Status: 404, Body: "not found body"},
			Error:       core.ErrorInfo{Type: "not_found", Message: "user missing"},
			Fingerprint: "GET:/users/:id:404:not_found",
		},
		{
			ID:          "f_bbb",
			CapturedAt:  time.Date(2026, 5, 2, 11, 0, 0, 0, time.UTC),
			Request:     core.Request{Method: "POST", URL: "https://api.example.com/pay", Body: "{\"amount\":10}"},
			Response:    core.Response{Status: 500},
			Error:       core.ErrorInfo{Type: "timeout", Message: "upstream timed out"},
			Fingerprint: "POST:/pay:500:timeout",
		},
	}
}

func sampleCases() []*core.Case {
	return []*core.Case{
		{
			ID:          "c_111",
			Fingerprint: "POST:/pay:500:timeout",
			RootCause:   "payment gateway connection pool exhausted",
			Fix:         "increase pool size and add retry",
			Category:    "infra",
			Confidence:  0.9,
			CreatedAt:   time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC),
		},
	}
}

// withSize gives the model a non-zero terminal so the list/detail render.
func withSize(m Model) Model {
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return nm.(Model)
}

func key(t tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: t} }
func runes(s string) tea.KeyMsg    { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
func send(m Model, msg tea.Msg) (Model, tea.Cmd) {
	nm, cmd := m.Update(msg)
	return nm.(Model), cmd
}

// View on a non-empty set contains a known fingerprint.
func TestViewShowsFingerprint(t *testing.T) {
	m := withSize(New(sampleFailures(), sampleCases()))
	v := m.View()
	if !strings.Contains(v, "GET:/users/:id:404:not_found") {
		t.Fatalf("expected first fingerprint in view, got:\n%s", v)
	}
}

// "down" then enter opens the 2nd item's detail.
func TestDownEnterOpensSecondDetail(t *testing.T) {
	m := withSize(New(sampleFailures(), sampleCases()))
	m, _ = send(m, key(tea.KeyDown))
	m, _ = send(m, key(tea.KeyEnter))
	v := m.View()
	if !strings.Contains(v, "f_bbb") {
		t.Fatalf("expected 2nd failure id f_bbb in detail, got:\n%s", v)
	}
	if !strings.Contains(v, "POST:/pay:500:timeout") {
		t.Fatalf("expected 2nd failure fingerprint in detail, got:\n%s", v)
	}
}

// "j" also moves down (vim key).
func TestJMovesDown(t *testing.T) {
	m := withSize(New(sampleFailures(), sampleCases()))
	m, _ = send(m, runes("j"))
	m, _ = send(m, key(tea.KeyEnter))
	if !strings.Contains(m.View(), "f_bbb") {
		t.Fatalf("expected j to move to 2nd item, got:\n%s", m.View())
	}
}

// tab switches Failures -> Cases.
func TestTabSwitchesToCases(t *testing.T) {
	m := withSize(New(sampleFailures(), sampleCases()))
	m, _ = send(m, key(tea.KeyTab))
	v := m.View()
	if !strings.Contains(v, "c_111") && !strings.Contains(v, "infra") {
		t.Fatalf("expected cases content after tab, got:\n%s", v)
	}
	// Selecting a case shows its root cause in detail.
	m, _ = send(m, key(tea.KeyEnter))
	if !strings.Contains(m.View(), "payment gateway connection pool exhausted") {
		t.Fatalf("expected case detail root cause, got:\n%s", m.View())
	}
}

// "/" + typing narrows rows; a filtered-out fingerprint disappears.
func TestFilterNarrowsRows(t *testing.T) {
	m := withSize(New(sampleFailures(), sampleCases()))
	m, _ = send(m, runes("/"))
	for _, r := range "pay" {
		m, _ = send(m, runes(string(r)))
	}
	v := m.View()
	if strings.Contains(v, "GET:/users/:id:404:not_found") {
		t.Fatalf("expected /users fingerprint to be filtered out, got:\n%s", v)
	}
	if !strings.Contains(v, "POST:/pay:500:timeout") {
		t.Fatalf("expected /pay fingerprint to remain, got:\n%s", v)
	}
	// esc clears the filter and restores all rows.
	m, _ = send(m, key(tea.KeyEsc))
	if !strings.Contains(m.View(), "GET:/users/:id:404:not_found") {
		t.Fatalf("expected esc to clear filter and restore rows, got:\n%s", m.View())
	}
}

// "q" returns a non-nil quit cmd yielding tea.QuitMsg.
func TestQQuits(t *testing.T) {
	m := withSize(New(sampleFailures(), sampleCases()))
	_, cmd := send(m, runes("q"))
	if cmd == nil {
		t.Fatal("expected non-nil quit cmd from q")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg from q cmd, got %T", cmd())
	}
}

// ctrl+c returns a non-nil quit cmd yielding tea.QuitMsg.
func TestCtrlCQuits(t *testing.T) {
	m := withSize(New(sampleFailures(), sampleCases()))
	_, cmd := send(m, key(tea.KeyCtrlC))
	if cmd == nil {
		t.Fatal("expected non-nil quit cmd from ctrl+c")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg from ctrl+c cmd, got %T", cmd())
	}
}

// esc returns from detail to the list.
func TestEscReturnsFromDetail(t *testing.T) {
	m := withSize(New(sampleFailures(), sampleCases()))
	m, _ = send(m, key(tea.KeyEnter)) // open detail of first
	if !strings.Contains(m.View(), "user missing") {
		t.Fatalf("expected detail to show error message, got:\n%s", m.View())
	}
	m, _ = send(m, key(tea.KeyEsc)) // back to list
	v := m.View()
	// Both fingerprints visible again in list mode.
	if !strings.Contains(v, "GET:/users/:id:404:not_found") || !strings.Contains(v, "POST:/pay:500:timeout") {
		t.Fatalf("expected list with both rows after esc, got:\n%s", v)
	}
}

// New(nil,nil).View() shows the empty-state hint, no panic (also at zero size).
func TestEmptyState(t *testing.T) {
	m := New(nil, nil) // no WindowSizeMsg => zero size, must not panic
	v := m.View()
	if !strings.Contains(v, "No failures captured") {
		t.Fatalf("expected empty-state hint, got:\n%s", v)
	}
	// And after sizing.
	m2 := withSize(New(nil, nil))
	if !strings.Contains(m2.View(), "No failures captured") {
		t.Fatalf("expected empty-state hint after sizing, got:\n%s", m2.View())
	}
}

// Init returns without panicking and Update handles unknown msg types.
func TestInitAndUnknownMsg(t *testing.T) {
	m := New(sampleFailures(), sampleCases())
	_ = m.Init()
	if _, cmd := send(m, struct{}{}); cmd != nil {
		// unknown msg should be a no-op (nil cmd) — not strictly required but sane.
		t.Logf("unknown msg produced a cmd (acceptable): %v", cmd)
	}
}
