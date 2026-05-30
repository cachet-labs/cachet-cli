package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/cachet-labs/cachet-cli/pkg/config"
)

var failureIDPattern = regexp.MustCompile(`^f_[0-9a-fA-F-]{36}$`)

// newTestStore returns a LocalStore rooted under t.TempDir so tests never touch
// the real ~/.cachet directory.
func newTestStore(t *testing.T) (*storage.LocalStore, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "recent")
	return storage.NewLocalStore(dir), dir
}

type ingestResponse struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
}

// TestIngestValidFailureRedactsAndStores posts a valid failure carrying a secret
// in the body and proves: 201 status, returned id is a fresh f_<uuid>, and the
// failure read back from storage has the secret redacted to [REDACTED] — which
// proves the request flowed through pipeline.Ingest (redact->fingerprint->store).
func TestIngestValidFailureRedactsAndStores(t *testing.T) {
	store, _ := newTestStore(t)
	h := Handler(&config.Config{}, store, nil)

	body := []byte(`{
		"request":  {"method":"POST","url":"/pay","headers":{"Authorization":"Bearer sk-secrettoken1234567890"},"body":"x"},
		"response": {"status":500,"body":"{\"email\":\"user@example.com\"}"},
		"error":    {"type":"timeout","message":"upstream timed out"}
	}`)

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/ingest", bytes.NewReader(body))
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var resp ingestResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, rr.Body.String())
	}
	if !failureIDPattern.MatchString(resp.ID) {
		t.Errorf("returned id = %q, want f_<uuid>", resp.ID)
	}
	if resp.Fingerprint != "POST:/pay:500:timeout" {
		t.Errorf("fingerprint = %q, want POST:/pay:500:timeout", resp.Fingerprint)
	}

	stored, err := store.ReadFailure(resp.ID)
	if err != nil {
		t.Fatalf("read back stored failure: %v", err)
	}
	if strings.Contains(stored.Response.Body, "user@example.com") {
		t.Errorf("email leaked to disk: %q", stored.Response.Body)
	}
	if stored.Request.Headers["Authorization"] != "[REDACTED]" {
		t.Errorf("Authorization header not redacted: %q", stored.Request.Headers["Authorization"])
	}
	if !strings.Contains(stored.Response.Body, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker in stored body, got %q", stored.Response.Body)
	}
}

// TestIngestIgnoresClientSuppliedID proves a malicious client id is never trusted:
// the server regenerates a fresh f_<uuid> and no traversal file is created.
func TestIngestIgnoresClientSuppliedID(t *testing.T) {
	store, dir := newTestStore(t)
	h := Handler(&config.Config{}, store, nil)

	body := []byte(`{"id":"../../evil","request":{"method":"GET","url":"/x"},"response":{"status":500},"error":{"type":"boom"}}`)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/ingest", bytes.NewReader(body))
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rr.Code, rr.Body.String())
	}
	var resp ingestResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.ID == "../../evil" {
		t.Fatal("server trusted client-supplied malicious id")
	}
	if !failureIDPattern.MatchString(resp.ID) {
		t.Errorf("returned id = %q, want f_<uuid>", resp.ID)
	}
	// Exactly one well-formed failure should exist in the store; no traversal
	// artifact should have been written elsewhere.
	if ids, _ := store.ListIDs(); len(ids) != 1 {
		t.Errorf("store has %d ids, want exactly 1", len(ids))
	}
	_ = dir
}

// TestCaptureAliasRoute proves POST /capture behaves identically to /ingest.
func TestCaptureAliasRoute(t *testing.T) {
	store, _ := newTestStore(t)
	h := Handler(&config.Config{}, store, nil)

	body := []byte(`{"request":{"method":"GET","url":"/health"},"response":{"status":503},"error":{"type":"unavailable"}}`)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/capture", bytes.NewReader(body))
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("/capture status = %d, want 201; body=%s", rr.Code, rr.Body.String())
	}
}

// TestIngestMalformedJSON proves bad JSON yields a 400 with a JSON error body and
// never panics.
func TestIngestMalformedJSON(t *testing.T) {
	store, _ := newTestStore(t)
	h := Handler(&config.Config{}, store, nil)

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/ingest", strings.NewReader("{not valid json"))
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var errObj map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &errObj); err != nil {
		t.Errorf("400 body is not JSON: %v; body=%s", err, rr.Body.String())
	}
}

// TestIngestRejectsNonPOST proves GET /ingest returns 405.
func TestIngestRejectsNonPOST(t *testing.T) {
	store, _ := newTestStore(t)
	h := Handler(&config.Config{}, store, nil)

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ingest", nil)
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rr.Code)
	}
}

// TestHealthz proves GET /healthz returns 200 {"status":"ok"}.
func TestHealthz(t *testing.T) {
	store, _ := newTestStore(t)
	h := Handler(&config.Config{}, store, nil)

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	var resp map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode healthz: %v", err)
	}
	if resp["status"] != "ok" {
		t.Errorf("healthz status = %q, want ok", resp["status"])
	}
}

// TestOnCaptureFiresWithStoredFailure proves onCapture is invoked with the
// sanitised, stored failure (the one whose id was returned).
func TestOnCaptureFiresWithStoredFailure(t *testing.T) {
	store, _ := newTestStore(t)

	var (
		mu       sync.Mutex
		captured *core.Failure
	)
	onCapture := func(f *core.Failure) {
		mu.Lock()
		defer mu.Unlock()
		captured = f
	}
	h := Handler(&config.Config{}, store, onCapture)

	body := []byte(`{"request":{"method":"POST","url":"/pay"},"response":{"status":500},"error":{"type":"timeout"}}`)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/ingest", bytes.NewReader(body))
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rr.Code)
	}
	var resp ingestResponse
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)

	mu.Lock()
	defer mu.Unlock()
	if captured == nil {
		t.Fatal("onCapture was not called")
	}
	if captured.ID != resp.ID {
		t.Errorf("onCapture failure id = %q, want %q", captured.ID, resp.ID)
	}
	if !failureIDPattern.MatchString(captured.ID) {
		t.Errorf("onCapture failure id = %q, want f_<uuid>", captured.ID)
	}
}

// TestListenAndServeGracefulShutdown proves ListenAndServe serves real requests
// and exits cleanly when its context is cancelled.
func TestListenAndServeGracefulShutdown(t *testing.T) {
	store, _ := newTestStore(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- ListenAndServe(ctx, addr, &config.Config{}, store, nil)
	}()

	// Wait for the server to come up.
	var up bool
	for i := 0; i < 100; i++ {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			up = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !up {
		cancel()
		t.Fatal("server did not come up")
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			t.Errorf("ListenAndServe returned %v, want nil or ErrServerClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe did not shut down after context cancel")
	}
}
