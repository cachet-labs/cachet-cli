package watcher

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/cachet-labs/cachet-cli/pkg/config"
)

// ngrokFixture is a representative ngrok local inspection API payload. It mirrors
// the schema the watcher decodes (see ngrokResponse/ngrokItem in ngrok.go): a
// top-level "requests" array, each item carrying an "id" plus nested "request"
// (method, uri, headers) and "response" (status_code, status, headers) objects.
//
// The Authorization header on the 500 request carries a real-looking bearer
// token so the redaction assertion exercises a genuine secret value.
const ngrokFixture = `{
  "requests": [
    {
      "id": "req-200",
      "request":  { "method": "GET",  "uri": "http://localhost/health" },
      "response": { "status_code": 200, "status": "200 OK" }
    },
    {
      "id": "req-500",
      "request":  {
        "method": "POST",
        "uri": "http://localhost/pay?amount=10",
        "headers": {
          "Authorization": ["Bearer abc123secrettoken9876"],
          "Content-Type":  ["application/json"]
        }
      },
      "response": { "status_code": 500, "status": "500 Internal Server Error" }
    },
    {
      "id": "req-404",
      "request":  { "method": "GET",  "uri": "http://localhost/users/42" },
      "response": { "status_code": 404, "status": "404 Not Found" }
    },
    {
      "id": "req-302",
      "request":  { "method": "PUT",  "uri": "http://localhost/cache" },
      "response": { "status_code": 302, "status": "302 Found" }
    }
  ]
}`

// newWatcherForServer wires a NgrokWatcher at an httptest server's URL with a
// store rooted at a temp dir. It returns the watcher, the store dir, and a
// pointer to a slice recording every captured (redacted) failure via onCapture.
func newWatcherForServer(t *testing.T, body string, minStatus int) (*NgrokWatcher, string, *[]*core.Failure) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ngrokAPIPath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	store := storage.NewLocalStore(dir)

	var mu sync.Mutex
	var captured []*core.Failure
	onCapture := func(f *core.Failure) {
		mu.Lock()
		defer mu.Unlock()
		captured = append(captured, f)
	}

	w := NewNgrokWatcher(srv.URL, &config.Config{}, store, minStatus, onCapture)
	return w, dir, &captured
}

// loadFailures reads every persisted failure JSON file from a store directory.
func loadFailures(t *testing.T, dir string) []core.Failure {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read store dir: %v", err)
	}
	var out []core.Failure
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read failure file %s: %v", e.Name(), err)
		}
		var f core.Failure
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatalf("unmarshal failure file %s: %v", e.Name(), err)
		}
		out = append(out, f)
	}
	return out
}

// indexByMethodURL keys failures by "METHOD URL" for easy lookup.
func indexByMethodURL(failures []core.Failure) map[string]core.Failure {
	m := make(map[string]core.Failure, len(failures))
	for _, f := range failures {
		m[f.Request.Method+" "+f.Request.URL] = f
	}
	return m
}

// TestPollParsesNgrokPayload asserts a representative ngrok payload is decoded
// into the expected failures: correct method, path (scheme+host stripped, query
// preserved on the stored URL), status, and derived error type. minStatus is 0
// so every row is captured and pure parsing is exercised.
func TestPollParsesNgrokPayload(t *testing.T) {
	w, dir, _ := newWatcherForServer(t, ngrokFixture, 0)

	if err := w.poll(); err != nil {
		t.Fatalf("poll: %v", err)
	}

	got := indexByMethodURL(loadFailures(t, dir))
	if len(got) != 4 {
		t.Fatalf("captured %d failures, want 4: %+v", len(got), got)
	}

	cases := []struct {
		method, url string
		status      int
		errType     string
	}{
		{"GET", "/health", 200, "server_error"},         // not 4xx -> server_error
		{"POST", "/pay?amount=10", 500, "server_error"}, // query preserved on stored URL
		{"GET", "/users/42", 404, "client_error"},       // 4xx -> client_error
		{"PUT", "/cache", 302, "server_error"},          // not 4xx -> server_error
	}
	for _, c := range cases {
		f, ok := got[c.method+" "+c.url]
		if !ok {
			t.Fatalf("missing capture for %s %s; got %+v", c.method, c.url, got)
		}
		if f.Response.Status != c.status {
			t.Errorf("%s %s: status = %d, want %d", c.method, c.url, f.Response.Status, c.status)
		}
		if f.Error.Type != c.errType {
			t.Errorf("%s %s: error type = %q, want %q", c.method, c.url, f.Error.Type, c.errType)
		}
	}
}

// TestPollMinStatusFiltering asserts requests below minStatus are dropped while
// those at or above are captured.
func TestPollMinStatusFiltering(t *testing.T) {
	w, dir, _ := newWatcherForServer(t, ngrokFixture, 400)

	if err := w.poll(); err != nil {
		t.Fatalf("poll: %v", err)
	}

	got := indexByMethodURL(loadFailures(t, dir))
	if len(got) != 2 {
		t.Fatalf("captured %d failures, want 2 (>=400 only): %+v", len(got), got)
	}
	if _, ok := got["POST /pay?amount=10"]; !ok {
		t.Errorf("expected 500 POST /pay to be captured")
	}
	if _, ok := got["GET /users/42"]; !ok {
		t.Errorf("expected 404 GET /users/42 to be captured")
	}
	for _, dropped := range []string{"GET /health", "PUT /cache"} {
		if _, ok := got[dropped]; ok {
			t.Errorf("status below min should not be captured: %s", dropped)
		}
	}
}

// TestPollMinStatusBoundaryInclusive asserts the comparison is inclusive: a
// status exactly equal to minStatus is captured, one below is dropped.
func TestPollMinStatusBoundaryInclusive(t *testing.T) {
	body := `{"requests":[
		{"id":"a","request":{"method":"GET","uri":"/a"},"response":{"status_code":399}},
		{"id":"b","request":{"method":"GET","uri":"/b"},"response":{"status_code":400}}
	]}`
	w, dir, _ := newWatcherForServer(t, body, 400)

	if err := w.poll(); err != nil {
		t.Fatalf("poll: %v", err)
	}
	got := indexByMethodURL(loadFailures(t, dir))
	if _, ok := got["GET /a"]; ok {
		t.Errorf("status 399 (< 400) should be dropped")
	}
	if _, ok := got["GET /b"]; !ok {
		t.Errorf("status 400 (== minStatus) should be captured")
	}
}

// TestPollDedup asserts the same ngrok request id seen across multiple polls
// produces only one capture. The watcher dedupes on item.ID and carries the
// "already processed" flag across poll iterations via its seen map.
func TestPollDedup(t *testing.T) {
	w, dir, captured := newWatcherForServer(t, ngrokFixture, 400)

	for i := 0; i < 3; i++ {
		if err := w.poll(); err != nil {
			t.Fatalf("poll iteration %d: %v", i, err)
		}
	}

	persisted := loadFailures(t, dir)
	if len(persisted) != 2 {
		t.Fatalf("after 3 identical polls, persisted %d failures, want 2 (dedup): %+v", len(persisted), persisted)
	}
	if len(*captured) != 2 {
		t.Fatalf("onCapture fired %d times, want 2 (dedup): %+v", len(*captured), *captured)
	}
}

// TestPollDedupDistinctIDs asserts requests with distinct ngrok ids are treated
// as distinct captures even when method, uri, and status match — the dedup key
// is the ngrok request id, nothing else.
func TestPollDedupDistinctIDs(t *testing.T) {
	body := `{"requests":[
		{"id":"first", "request":{"method":"GET","uri":"/x"},"response":{"status_code":500}},
		{"id":"second","request":{"method":"GET","uri":"/x"},"response":{"status_code":500}}
	]}`
	w, dir, _ := newWatcherForServer(t, body, 400)

	if err := w.poll(); err != nil {
		t.Fatalf("poll: %v", err)
	}
	got := loadFailures(t, dir)
	if len(got) != 2 {
		t.Fatalf("distinct ngrok ids should yield 2 captures, got %d: %+v", len(got), got)
	}
}

// TestPollStorageAndRedaction asserts captured failures are persisted to disk
// through the watcher's normal path (poll -> pipeline.Ingest -> store) and that
// the on-disk artifact is redacted: the Authorization header is stripped and the
// bearer token never reaches disk.
func TestPollStorageAndRedaction(t *testing.T) {
	w, dir, captured := newWatcherForServer(t, ngrokFixture, 500)

	if err := w.poll(); err != nil {
		t.Fatalf("poll: %v", err)
	}

	// Only the 500 (which carries the secret header) is at/above minStatus 500.
	persisted := loadFailures(t, dir)
	if len(persisted) != 1 {
		t.Fatalf("expected exactly 1 persisted failure, got %d: %+v", len(persisted), persisted)
	}

	const secret = "abc123secrettoken9876"

	// 1. Raw on-disk bytes must not contain the secret.
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read store dir: %v", err)
	}
	var rawSeen bool
	for _, fe := range files {
		if filepath.Ext(fe.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, fe.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", fe.Name(), err)
		}
		rawSeen = true
		if strings.Contains(string(raw), secret) {
			t.Errorf("bearer token leaked to disk in %s:\n%s", fe.Name(), raw)
		}
	}
	if !rawSeen {
		t.Fatal("no .json failure file written to disk")
	}

	// 2. The parsed Authorization header must be fully redacted.
	f := persisted[0]
	if got := f.Request.Headers["Authorization"]; got != "[REDACTED]" {
		t.Errorf("Authorization header = %q, want [REDACTED]", got)
	}
	// Non-secret header is preserved.
	if got := f.Request.Headers["Content-Type"]; got != "application/json" {
		t.Errorf("Content-Type header = %q, want application/json (should be untouched)", got)
	}
	// Core fields survive the pipeline and a fingerprint is set.
	if f.Request.Method != "POST" || f.Response.Status != 500 {
		t.Errorf("core fields corrupted: %+v", f)
	}
	if f.Fingerprint == "" {
		t.Error("pipeline should set a fingerprint, got empty")
	}

	// 3. The redacted copy passed to onCapture matches what was persisted.
	if len(*captured) != 1 {
		t.Fatalf("onCapture fired %d times, want 1", len(*captured))
	}
	if got := (*captured)[0].Request.Headers["Authorization"]; got != "[REDACTED]" {
		t.Errorf("onCapture Authorization = %q, want [REDACTED]", got)
	}
}

// TestPollDecodeError surfaces a decode error when the API returns non-JSON.
func TestPollDecodeError(t *testing.T) {
	w, _, _ := newWatcherForServer(t, "this is not json", 400)

	err := w.poll()
	if err == nil {
		t.Fatal("expected decode error for non-JSON body, got nil")
	}
	if !strings.Contains(err.Error(), "decode ngrok response") {
		t.Errorf("error = %v, want it to mention decode failure", err)
	}
}

// TestToFailureStripsSchemeAndHost asserts toFailure reduces a full URI to its
// path component for fingerprinting while deriving the error type from status.
func TestToFailureStripsSchemeAndHost(t *testing.T) {
	cases := []struct {
		uri, wantURL string
		status       int
		wantErrType  string
	}{
		{"https://api.example.com/orders/7", "/orders/7", 502, "server_error"},
		{"http://localhost:3000/users/9", "/users/9", 404, "client_error"},
		{"/already/a/path", "/already/a/path", 500, "server_error"},
		{"https://host-only.example.com", "/", 503, "server_error"},
		{"http://localhost/pay?amount=10", "/pay?amount=10", 500, "server_error"},
	}
	for _, c := range cases {
		item := ngrokItem{
			ID:      "id",
			Request: ngrokReqData{Method: "GET", URI: c.uri},
			Response: ngrokRespData{
				StatusCode: c.status,
				Status:     "x",
			},
		}
		f := toFailure(item)
		if f.Request.URL != c.wantURL {
			t.Errorf("uri %q -> URL %q, want %q", c.uri, f.Request.URL, c.wantURL)
		}
		if f.Error.Type != c.wantErrType {
			t.Errorf("status %d -> error type %q, want %q", c.status, f.Error.Type, c.wantErrType)
		}
	}
}
