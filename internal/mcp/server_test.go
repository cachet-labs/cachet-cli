package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/storage"
)

// fakeStores is an in-memory Stores implementation for protocol tests.
type fakeStores struct {
	failures []*core.Failure
	cases    []*core.Case
}

func (f *fakeStores) ListRecent() ([]*core.Failure, error) { return f.failures, nil }

func (f *fakeStores) GetFailure(id string) (*core.Failure, error) {
	for _, fl := range f.failures {
		if fl.ID == id {
			return fl, nil
		}
	}
	return nil, nil
}

func (f *fakeStores) LatestFailure() (*core.Failure, error) {
	if len(f.failures) == 0 {
		return nil, nil
	}
	// Newest = greatest CapturedAt.
	latest := f.failures[0]
	for _, fl := range f.failures[1:] {
		if fl.CapturedAt.After(latest.CapturedAt) {
			latest = fl
		}
	}
	return latest, nil
}

func (f *fakeStores) ListCases() ([]*core.Case, error) { return f.cases, nil }

// sampleStores builds a fakeStores with a couple of failures and cases.
func sampleStores() *fakeStores {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return &fakeStores{
		failures: []*core.Failure{
			{
				ID:          "f_old",
				CapturedAt:  t0,
				Request:     core.Request{URL: "https://api.example.com/pay", Method: "POST"},
				Response:    core.Response{Status: 500},
				Error:       core.ErrorInfo{Type: "timeout"},
				Fingerprint: "POST:/pay:500:timeout",
			},
			{
				ID:          "f_new",
				CapturedAt:  t0.Add(time.Hour),
				Request:     core.Request{URL: "https://api.example.com/users/1", Method: "GET"},
				Response:    core.Response{Status: 404},
				Error:       core.ErrorInfo{Type: "not_found"},
				Fingerprint: "GET:/users/:id:404:not_found",
			},
		},
		cases: []*core.Case{
			{
				ID:          "c_match",
				Fingerprint: "GET:/users/:id:404:not_found",
				RootCause:   "user id missing",
				Fix:         "validate id",
				Category:    "validation",
				Confidence:  0.9,
				CreatedAt:   t0,
			},
			{
				ID:          "c_other",
				Fingerprint: "POST:/charge:402:declined",
				RootCause:   "card declined",
				Fix:         "retry with backup card",
				Category:    "payment",
				Confidence:  0.5,
				CreatedAt:   t0,
			},
		},
	}
}

// testRPCResponse mirrors a JSON-RPC 2.0 response object for decoding in tests.
type testRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// drive runs Serve over the given newline-delimited request lines and returns
// the decoded responses (one per output line).
func drive(t *testing.T, stores Stores, lines ...string) []testRPCResponse {
	t.Helper()
	srv := NewServer(stores)
	in := strings.NewReader(strings.Join(lines, "\n") + "\n")
	var out bytes.Buffer
	if err := srv.Serve(context.Background(), in, &out); err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}
	var resps []testRPCResponse
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 0, 1<<20), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r testRPCResponse
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("decode response line %q: %v", line, err)
		}
		resps = append(resps, r)
	}
	return resps
}

// toolText extracts the text payload from a tools/call result.
func toolText(t *testing.T, result json.RawMessage) string {
	t.Helper()
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(result, &r); err != nil {
		t.Fatalf("decode tool result: %v", err)
	}
	if len(r.Content) == 0 {
		t.Fatalf("tool result has no content: %s", result)
	}
	return r.Content[0].Text
}

// TestInitialize verifies the handshake reports serverInfo.name == "cachet".
func TestInitialize(t *testing.T) {
	resps := drive(t, sampleStores(),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if len(resps) != 1 {
		t.Fatalf("expected 1 response, got %d", len(resps))
	}
	var res struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(resps[0].Result, &res); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	if res.ServerInfo.Name != "cachet" {
		t.Fatalf("serverInfo.name = %q, want cachet", res.ServerInfo.Name)
	}
}

// TestToolsList verifies all 5 tools are advertised.
func TestToolsList(t *testing.T) {
	resps := drive(t, sampleStores(),
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	var res struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(resps[0].Result, &res); err != nil {
		t.Fatalf("decode tools/list result: %v", err)
	}
	want := []string{
		"list_recent_failures",
		"get_failure",
		"get_latest_failure",
		"search_cases",
		"build_prompt",
	}
	got := map[string]bool{}
	for _, tl := range res.Tools {
		got[tl.Name] = true
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("tools/list missing tool %q", w)
		}
	}
}

// TestGetLatestFailure verifies the newest failure id is returned.
func TestGetLatestFailure(t *testing.T) {
	resps := drive(t, sampleStores(),
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_latest_failure","arguments":{}}}`)
	text := toolText(t, resps[0].Result)
	if !strings.Contains(text, "f_new") {
		t.Fatalf("get_latest_failure should return newest f_new, got: %s", text)
	}
}

// TestSearchCasesByFingerprint verifies exact fingerprint match ranks first.
func TestSearchCasesByFingerprint(t *testing.T) {
	resps := drive(t, sampleStores(),
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search_cases","arguments":{"fingerprint":"GET:/users/:id:404:not_found"}}}`)
	text := toolText(t, resps[0].Result)
	var cases []*core.Case
	if err := json.Unmarshal([]byte(text), &cases); err != nil {
		t.Fatalf("decode cases: %v\n%s", err, text)
	}
	if len(cases) == 0 {
		t.Fatal("expected at least one case")
	}
	if cases[0].ID != "c_match" {
		t.Fatalf("exact fingerprint match should rank first, got %q", cases[0].ID)
	}
}

// TestBuildPrompt verifies the prompt text contains the failure fingerprint.
func TestBuildPrompt(t *testing.T) {
	resps := drive(t, sampleStores(),
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"build_prompt","arguments":{"failure_id":"f_new"}}}`)
	text := toolText(t, resps[0].Result)
	if !strings.Contains(text, "GET:/users/:id:404:not_found") {
		t.Fatalf("build_prompt output should contain the failure fingerprint, got: %s", text)
	}
}

// TestUnknownMethod verifies a -32601 error is returned.
func TestUnknownMethod(t *testing.T) {
	resps := drive(t, sampleStores(),
		`{"jsonrpc":"2.0","id":6,"method":"does/not/exist","params":{}}`)
	if resps[0].Error == nil {
		t.Fatal("expected an error response")
	}
	if resps[0].Error.Code != -32601 {
		t.Fatalf("unknown method error code = %d, want -32601", resps[0].Error.Code)
	}
}

// TestStringIDEchoed verifies a string id is echoed back unchanged.
func TestStringIDEchoed(t *testing.T) {
	resps := drive(t, sampleStores(),
		`{"jsonrpc":"2.0","id":"abc-123","method":"initialize","params":{}}`)
	var id string
	if err := json.Unmarshal(resps[0].ID, &id); err != nil {
		t.Fatalf("decode id: %v", err)
	}
	if id != "abc-123" {
		t.Fatalf("id = %q, want abc-123", id)
	}
}

// TestNotificationNoResponse verifies notifications produce no output.
func TestNotificationNoResponse(t *testing.T) {
	resps := drive(t, sampleStores(),
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":7,"method":"initialize","params":{}}`)
	if len(resps) != 1 {
		t.Fatalf("expected 1 response (notification suppressed), got %d", len(resps))
	}
}

// TestParseError verifies malformed JSON yields a -32700 error.
func TestParseError(t *testing.T) {
	resps := drive(t, sampleStores(), `{not valid json`)
	if len(resps) != 1 || resps[0].Error == nil {
		t.Fatalf("expected one error response, got %+v", resps)
	}
	if resps[0].Error.Code != -32700 {
		t.Fatalf("parse error code = %d, want -32700", resps[0].Error.Code)
	}
}

// TestNewLiveStores exercises the concrete store impl against a temp dir.
func TestNewLiveStores(t *testing.T) {
	base := t.TempDir()
	recentDir := base + "/recent"

	// Seed a failure via LocalStore and a case via the global cases dir.
	local := storage.NewLocalStore(recentDir)
	f := &core.Failure{
		ID:          "f_550e8400-e29b-41d4-a716-446655440000",
		CapturedAt:  time.Now(),
		Request:     core.Request{URL: "https://api.example.com/x", Method: "GET"},
		Response:    core.Response{Status: 500},
		Error:       core.ErrorInfo{Type: "boom"},
		Fingerprint: "GET:/x:500:boom",
	}
	if err := local.WriteFailure(f); err != nil {
		t.Fatalf("seed failure: %v", err)
	}

	stores, err := NewLiveStores(recentDir, base)
	if err != nil {
		t.Fatalf("NewLiveStores: %v", err)
	}

	got, err := stores.LatestFailure()
	if err != nil {
		t.Fatalf("LatestFailure: %v", err)
	}
	if got == nil || got.ID != "f_550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("LatestFailure = %+v, want id f_550e8400-e29b-41d4-a716-446655440000", got)
	}

	recent, err := stores.ListRecent()
	if err != nil {
		t.Fatalf("ListRecent: %v", err)
	}
	if len(recent) != 1 || recent[0].ID != "f_550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("ListRecent = %+v, want one f_550e8400-e29b-41d4-a716-446655440000", recent)
	}

	one, err := stores.GetFailure("f_550e8400-e29b-41d4-a716-446655440000")
	if err != nil || one == nil || one.ID != "f_550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("GetFailure = %+v, err %v", one, err)
	}

	// No cases seeded -> empty slice, no error.
	cases, err := stores.ListCases()
	if err != nil {
		t.Fatalf("ListCases: %v", err)
	}
	if len(cases) != 0 {
		t.Fatalf("ListCases = %+v, want empty", cases)
	}
}
