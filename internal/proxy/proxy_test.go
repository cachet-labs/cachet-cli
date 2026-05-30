package proxy

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/cachet-labs/cachet-cli/pkg/config"
)

// newTestStore returns a LocalStore rooted in a per-test temp recent dir, plus
// that dir so tests can read back what was persisted.
func newTestStore(t *testing.T) (*storage.LocalStore, string) {
	t.Helper()
	recentDir := filepath.Join(t.TempDir(), "recent")
	return storage.NewLocalStore(recentDir), recentDir
}

// waitForCapture polls the recent dir until at least n failures are persisted or
// the deadline passes. Captures run on background workers, so callers must wait.
func waitForCapture(t *testing.T, recentDir string, n int) []*core.Failure {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := readFailures(t, recentDir)
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func readFailures(t *testing.T, recentDir string) []*core.Failure {
	t.Helper()
	entries, err := os.ReadDir(recentDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read recent dir: %v", err)
	}
	store := storage.NewLocalStore(recentDir)
	var out []*core.Failure
	for _, e := range entries {
		// Skip directories and in-flight atomic temp files (".<name>.tmp-*");
		// only fully-renamed ".json" captures are real.
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		f, err := store.ReadFailure(id)
		if err != nil {
			t.Fatalf("read failure %s: %v", id, err)
		}
		out = append(out, f)
	}
	return out
}

// doRequest drives a request through the proxy fronting the given upstream and
// returns the response with its body fully read (so capture-on-close fires).
func doRequest(t *testing.T, p *Proxy, upstream *httptest.Server, req *http.Request) (*http.Response, []byte) {
	t.Helper()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("parse upstream url: %v", err)
	}
	front := httptest.NewServer(p.Handler(target))
	t.Cleanup(front.Close)

	// Repoint the request at the proxy front-end while keeping the original path.
	frontURL, _ := url.Parse(front.URL)
	req.URL.Scheme = frontURL.Scheme
	req.URL.Host = frontURL.Host
	req.Host = frontURL.Host

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("client request: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read client body: %v", err)
	}
	resp.Body.Close()
	return resp, body
}

// TestClientReceivesFullBodyWhenCaptureCapExceeded is the critical regression:
// the client behind the proxy must get the FULL upstream body byte-for-byte even
// when it is far larger than the capture cap, while the stored capture is bounded.
func TestClientReceivesFullBodyWhenCaptureCapExceeded(t *testing.T) {
	const cap = 16
	fullBody := bytes.Repeat([]byte("A"), 10_000) // >> cap

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write(fullBody)
	}))
	t.Cleanup(upstream.Close)

	store, recentDir := newTestStore(t)
	p := New(&config.Config{}, store, 400, nil)
	p.maxBodyBytes = cap

	req, _ := http.NewRequest(http.MethodGet, "http://placeholder/boom", nil)
	resp, clientBody := doRequest(t, p, upstream, req)

	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
	if !bytes.Equal(clientBody, fullBody) {
		t.Fatalf("client received %d bytes, want full %d bytes (truncation bug)", len(clientBody), len(fullBody))
	}

	failures := waitForCapture(t, recentDir, 1)
	if len(failures) != 1 {
		t.Fatalf("captured %d failures, want 1", len(failures))
	}
	stored := failures[0].Response.Body
	if len(stored) > cap {
		t.Fatalf("stored body = %d bytes, want bounded to cap %d", len(stored), cap)
	}
	if len(stored) == 0 {
		t.Fatalf("stored body empty, want a bounded prefix")
	}
}

// TestGzipResponseStoredDecompressedForRedaction verifies bug 2: a gzip'd error
// body is stored DECOMPRESSED so redaction can mask secrets inside it, while the
// client still receives the original compressed bytes untouched.
func TestGzipResponseStoredDecompressedForRedaction(t *testing.T) {
	const secret = "leak@secret-domain.com"            // matched by default email pattern
	plaintext := "internal error contacting " + secret // marker + secret

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write([]byte(plaintext))
	zw.Close()
	compressed := gz.Bytes()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write(compressed)
	}))
	t.Cleanup(upstream.Close)

	store, recentDir := newTestStore(t)
	// Large cap so the whole compressed prefix is retained and fully decodable.
	p := New(&config.Config{}, store, 400, nil)
	p.maxBodyBytes = 1 << 20

	req, _ := http.NewRequest(http.MethodGet, "http://placeholder/oops", nil)
	_, clientBody := doRequest(t, p, upstream, req)

	// Go's client transport transparently decompresses the gzip response (it
	// added Accept-Encoding: gzip itself), so the client receives the decoded
	// plaintext intact — proving the proxy forwarded a valid, untampered gzip
	// stream end-to-end without corrupting it.
	if string(clientBody) != plaintext {
		t.Fatalf("client body = %q, want %q (proxy corrupted the stream)", clientBody, plaintext)
	}

	failures := waitForCapture(t, recentDir, 1)
	if len(failures) != 1 {
		t.Fatalf("captured %d failures, want 1", len(failures))
	}
	storedBody := failures[0].Response.Body

	// Stored body must be the DECOMPRESSED text, not gzip bytes.
	if strings.HasPrefix(storedBody, "\x1f\x8b") {
		t.Fatalf("stored body looks like raw gzip bytes, want decompressed text")
	}
	if !strings.Contains(storedBody, "internal error contacting") {
		t.Fatalf("stored body = %q, want decompressed plaintext marker", storedBody)
	}
	// Redaction must have acted on the decompressed plaintext.
	if strings.Contains(storedBody, secret) {
		t.Fatalf("secret %q present in stored body — redaction could not see it (decode bypass)", secret)
	}
	if !strings.Contains(storedBody, "[REDACTED]") {
		t.Fatalf("stored body = %q, want [REDACTED] in place of secret", storedBody)
	}
}

// TestConcurrentFailuresDoNotPanicOrBlockAndSomeCaptured verifies bug 3: an
// error storm of concurrent failing requests neither panics nor blocks the
// request path, and normal-volume captures still land on disk.
func TestConcurrentFailuresDoNotPanicOrBlockAndSomeCaptured(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("boom"))
	}))
	t.Cleanup(upstream.Close)

	store, recentDir := newTestStore(t)
	p := New(&config.Config{}, store, 400, nil)
	p.maxBodyBytes = 1 << 20
	// Drain capture workers before the temp dir is removed, so late writes don't
	// race TempDir cleanup. (t.Cleanup is LIFO and TempDir registered first.)
	t.Cleanup(p.Close)

	target, _ := url.Parse(upstream.URL)
	front := httptest.NewServer(p.Handler(target))
	t.Cleanup(front.Close)

	const n = 200
	var wg sync.WaitGroup
	done := make(chan struct{})

	go func() {
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				resp, err := http.Get(front.URL + "/storm")
				if err != nil {
					return
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}()
		}
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// Requests completed without deadlock.
	case <-time.After(10 * time.Second):
		t.Fatalf("request storm blocked: capture queue is back-pressuring the request path")
	}

	// At least some captures must land for a normal volume of work.
	got := waitForCapture(t, recentDir, 1)
	if len(got) == 0 {
		t.Fatalf("no captures landed during the storm, want at least some")
	}
}

// TestCapturedURLIncludesQueryString verifies bug 4/seam: the captured
// Request.URL carries path + "?" + RawQuery so the core redactor can mask
// query-string secrets.
func TestCapturedURLIncludesQueryString(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("bad"))
	}))
	t.Cleanup(upstream.Close)

	store, recentDir := newTestStore(t)
	p := New(&config.Config{}, store, 400, nil)

	req, _ := http.NewRequest(http.MethodGet, "http://placeholder/search?q=hello&page=2", nil)
	doRequest(t, p, upstream, req)

	failures := waitForCapture(t, recentDir, 1)
	if len(failures) != 1 {
		t.Fatalf("captured %d failures, want 1", len(failures))
	}
	gotURL := failures[0].Request.URL
	if !strings.Contains(gotURL, "?") {
		t.Fatalf("captured URL = %q, want it to include the query string", gotURL)
	}
	if !strings.Contains(gotURL, "/search") {
		t.Fatalf("captured URL = %q, want the request path", gotURL)
	}
}

// TestRequestBodyForwardedFullWhenCaptureCapExceeded mirrors the response-path
// regression for the request path: upstream must receive the full request body
// even when it exceeds the capture cap, while the stored copy is bounded.
func TestRequestBodyForwardedFullWhenCaptureCapExceeded(t *testing.T) {
	const cap = 8
	reqBody := bytes.Repeat([]byte("B"), 5000)

	var gotLen int
	var gotEqual bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, _ := io.ReadAll(r.Body)
		gotLen = len(received)
		gotEqual = bytes.Equal(received, reqBody)
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("err"))
	}))
	t.Cleanup(upstream.Close)

	store, recentDir := newTestStore(t)
	p := New(&config.Config{}, store, 400, nil)
	p.maxBodyBytes = cap

	req, _ := http.NewRequest(http.MethodPost, "http://placeholder/upload", bytes.NewReader(reqBody))
	doRequest(t, p, upstream, req)

	if gotLen != len(reqBody) || !gotEqual {
		t.Fatalf("upstream received %d bytes (equal=%v), want full %d bytes intact", gotLen, gotEqual, len(reqBody))
	}

	failures := waitForCapture(t, recentDir, 1)
	if len(failures) != 1 {
		t.Fatalf("captured %d failures, want 1", len(failures))
	}
	if len(failures[0].Request.Body) > cap {
		t.Fatalf("stored request body = %d bytes, want bounded to cap %d", len(failures[0].Request.Body), cap)
	}
}

// TestHealthyResponsesAreNotCaptured verifies that sub-minStatus responses never
// produce a capture (and the body still reaches the client).
func TestHealthyResponsesAreNotCaptured(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	t.Cleanup(upstream.Close)

	store, recentDir := newTestStore(t)
	p := New(&config.Config{}, store, 400, nil)

	req, _ := http.NewRequest(http.MethodGet, "http://placeholder/healthy", nil)
	resp, body := doRequest(t, p, upstream, req)
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("got %d %q, want 200 ok", resp.StatusCode, body)
	}

	// Give workers a beat; there should still be nothing.
	got := waitForCapture(t, recentDir, 1)
	if len(got) != 0 {
		t.Fatalf("captured %d healthy responses, want 0", len(got))
	}
}

// TestAutoArmCapturesOnlyAfterFirstHealthyResponse verifies the autoArm path:
// failures before the first healthy (<minStatus) upstream response are NOT
// captured; once a healthy response arms the proxy, subsequent failures are
// captured. A single upstream switches behavior via an atomic flag.
func TestAutoArmCapturesOnlyAfterFirstHealthyResponse(t *testing.T) {
	var healthy atomic.Bool // false => boot-time failure, true => OK
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if healthy.Load() {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("ok"))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable) // boot-time error, must be ignored
		w.Write([]byte("still booting"))
	}))
	t.Cleanup(upstream.Close)

	store, recentDir := newTestStore(t)
	p := NewWithAutoArm(&config.Config{}, store, 400, nil)

	target, _ := url.Parse(upstream.URL)
	front := httptest.NewServer(p.Handler(target))
	t.Cleanup(front.Close)

	get := func(path string) {
		resp, err := http.Get(front.URL + path)
		if err != nil {
			t.Fatalf("get %s: %v", path, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}

	// Boot-time failure before arming — must be ignored.
	get("/boot")
	if got := waitForCapture(t, recentDir, 1); len(got) != 0 {
		t.Fatalf("captured %d pre-arm failures, want 0", len(got))
	}
	if p.capturing.Load() {
		t.Fatalf("proxy armed before any healthy response, want disarmed")
	}

	// A healthy (<400) response must arm the proxy.
	healthy.Store(true)
	get("/health")
	if !p.capturing.Load() {
		t.Fatalf("proxy did not arm after a healthy (<400) response")
	}

	// A subsequent failure must now be captured.
	healthy.Store(false)
	get("/fail")
	got := waitForCapture(t, recentDir, 1)
	if len(got) == 0 {
		t.Fatalf("no failures captured after arming, want at least 1")
	}
}
