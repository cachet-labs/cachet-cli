package llm

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// stubAdapter is the CLAUDE.md-mandated test double: it implements Adapter and
// returns a fixed response (and optional error) without any network access.
type stubAdapter struct {
	resp string
	err  error
}

func (s stubAdapter) Ask(string) (string, error) { return s.resp, s.err }

// TestStubAdapterSatisfiesInterface verifies the stub satisfies the Adapter
// interface at compile time and that Ask returns the fixed response / error.
func TestStubAdapterSatisfiesInterface(t *testing.T) {
	// Compile-time interface satisfaction: assigning to an Adapter variable
	// fails to build if stubAdapter does not implement the interface.
	var a Adapter = stubAdapter{resp: "fixed-response"}

	got, err := a.Ask("anything")
	if err != nil {
		t.Fatalf("Ask returned unexpected error: %v", err)
	}
	if got != "fixed-response" {
		t.Fatalf("Ask response = %q, want %q", got, "fixed-response")
	}

	// An error stub must surface its error and an empty response.
	wantErr := errors.New("boom")
	var failing Adapter = stubAdapter{resp: "", err: wantErr}
	got, err = failing.Ask("anything")
	if !errors.Is(err, wantErr) {
		t.Fatalf("Ask error = %v, want %v", err, wantErr)
	}
	if got != "" {
		t.Fatalf("Ask response on error = %q, want empty", got)
	}
}

// TestStdoutAdapterPrintsPromptAndReturnsEmpty guards the no-config invariant:
// the StdoutAdapter prints the prompt verbatim to stdout, returns an empty
// string and a nil error, and makes no network call.
func TestStdoutAdapterPrintsPromptAndReturnsEmpty(t *testing.T) {
	const marker = "PROMPT-MARKER"

	// Redirect os.Stdout to a pipe so we can capture what Ask prints.
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = orig })

	got, askErr := (&StdoutAdapter{}).Ask(marker)

	// Close the writer before reading so io.ReadAll sees EOF.
	if cerr := w.Close(); cerr != nil {
		t.Fatalf("close pipe writer: %v", cerr)
	}
	os.Stdout = orig

	out, rerr := io.ReadAll(r)
	if rerr != nil {
		t.Fatalf("read captured stdout: %v", rerr)
	}

	if askErr != nil {
		t.Fatalf("Ask returned error: %v", askErr)
	}
	if got != "" {
		t.Fatalf("Ask return value = %q, want empty string", got)
	}
	if !strings.Contains(string(out), marker) {
		t.Fatalf("captured stdout = %q, want it to contain %q", string(out), marker)
	}
}

// TestNewAnthropicAdapterDefaultsModel verifies the constructor defaults the
// model when empty, preserves an explicit model, and stores the temperature.
func TestNewAnthropicAdapterDefaultsModel(t *testing.T) {
	def := NewAnthropicAdapter("k", "", 0.2)
	if def == nil {
		t.Fatal("NewAnthropicAdapter returned nil")
	}
	if def.model != "claude-sonnet-4-6" {
		t.Fatalf("default model = %q, want %q", def.model, "claude-sonnet-4-6")
	}
	if def.temperature != 0.2 {
		t.Fatalf("temperature = %v, want 0.2", def.temperature)
	}

	explicit := NewAnthropicAdapter("k", "claude-opus-4-8", 0.9)
	if explicit.model != "claude-opus-4-8" {
		t.Fatalf("explicit model = %q, want %q", explicit.model, "claude-opus-4-8")
	}
	if explicit.temperature != 0.9 {
		t.Fatalf("explicit temperature = %v, want 0.9", explicit.temperature)
	}

	// Constructor must satisfy the Adapter interface.
	var _ Adapter = def
}

// TestNewOpenAIAdapterDefaultsModelAndTemperature verifies the OpenAI
// constructor defaults the model, preserves an explicit model, stores the
// temperature, and wires up an HTTP client.
func TestNewOpenAIAdapterDefaultsModelAndTemperature(t *testing.T) {
	def := NewOpenAIAdapter("k", "", 0.5)
	if def == nil {
		t.Fatal("NewOpenAIAdapter returned nil")
	}
	if def.model != "gpt-4o" {
		t.Fatalf("default model = %q, want %q", def.model, "gpt-4o")
	}
	if def.temperature != 0.5 {
		t.Fatalf("temperature = %v, want 0.5", def.temperature)
	}
	if def.apiKey != "k" {
		t.Fatalf("apiKey = %q, want %q", def.apiKey, "k")
	}
	if def.client == nil {
		t.Fatal("client is nil, want a configured *http.Client")
	}
	if def.client.Timeout <= 0 {
		t.Fatalf("client timeout = %v, want a positive timeout", def.client.Timeout)
	}

	explicit := NewOpenAIAdapter("k", "gpt-4o-mini", 0.0)
	if explicit.model != "gpt-4o-mini" {
		t.Fatalf("explicit model = %q, want %q", explicit.model, "gpt-4o-mini")
	}
	if explicit.temperature != 0.0 {
		t.Fatalf("explicit temperature = %v, want 0.0", explicit.temperature)
	}

	// Constructor must satisfy the Adapter interface.
	var _ Adapter = def
}
