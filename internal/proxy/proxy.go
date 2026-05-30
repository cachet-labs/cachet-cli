package proxy

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/pipeline"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/cachet-labs/cachet-cli/pkg/config"
)

// defaultMaxBodyBytes caps how many bytes of a request/response body are
// retained for the stored capture. It bounds memory; the body forwarded to the
// client/upstream is never affected by this cap.
const defaultMaxBodyBytes = 1 << 20 // 1 MB

// captureQueueSize is the buffered depth of the capture work queue. When full,
// new captures are dropped rather than blocking the request path.
const captureQueueSize = 256

// captureWorkers is the fixed number of goroutines draining the capture queue.
const captureWorkers = 4

// OnCapture is called (in a new goroutine) after a failure is stored.
type OnCapture func(f *core.Failure)

// captureJob is the unit of work funneled to the bounded capture worker pool.
type captureJob struct {
	method      string
	url         string
	status      int
	reqHeaders  map[string]string
	reqBody     string
	respHeaders map[string]string
	respBody    string
	truncated   bool
	errInfo     core.ErrorInfo
}

// Proxy is a transparent reverse proxy that captures failing HTTP responses.
type Proxy struct {
	cfg          *config.Config
	store        *storage.LocalStore
	minStatus    int
	onCapture    OnCapture
	capturing    atomic.Bool // whether to capture failures now
	autoArm      bool        // if true, flip capturing on first healthy upstream response
	maxBodyBytes int         // bounded prefix retained for storage (not forwarding)

	queue     chan captureJob
	dropped   atomic.Int64 // count of captures dropped due to a full queue
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// New creates a Proxy that captures failures immediately.
func New(cfg *config.Config, store *storage.LocalStore, minStatus int, onCapture OnCapture) *Proxy {
	p := &Proxy{cfg: cfg, store: store, minStatus: minStatus, onCapture: onCapture, maxBodyBytes: defaultMaxBodyBytes}
	p.capturing.Store(true)
	p.startWorkers()
	return p
}

// NewWithAutoArm creates a Proxy that holds captures until the upstream returns
// its first healthy response (status < minStatus). Use this for `cachet dev`
// to avoid capturing boot-time errors from a still-starting dev server.
func NewWithAutoArm(cfg *config.Config, store *storage.LocalStore, minStatus int, onCapture OnCapture) *Proxy {
	p := &Proxy{cfg: cfg, store: store, minStatus: minStatus, onCapture: onCapture, autoArm: true, maxBodyBytes: defaultMaxBodyBytes}
	p.capturing.Store(false)
	p.startWorkers()
	return p
}

// startWorkers launches the fixed-size capture worker pool. Each worker recovers
// from panics so a single bad capture can never take down the process.
func (p *Proxy) startWorkers() {
	p.queue = make(chan captureJob, captureQueueSize)
	for i := 0; i < captureWorkers; i++ {
		p.wg.Add(1)
		go p.worker()
	}
}

func (p *Proxy) worker() {
	defer p.wg.Done()
	for job := range p.queue {
		p.runCapture(job)
	}
}

// Close stops accepting captures and blocks until all in-flight captures have
// been written. It is safe to call more than once. Callers that own a Proxy for
// the lifetime of the process need not call it; it exists for graceful shutdown
// and to make tests deterministic (drain workers before temp dirs are removed).
func (p *Proxy) Close() {
	p.closeOnce.Do(func() { close(p.queue) })
	p.wg.Wait()
}

// runCapture executes a single capture with panic recovery.
func (p *Proxy) runCapture(job captureJob) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "  cachet proxy: capture panic recovered: %v\n", r)
		}
	}()
	p.capture(job)
}

// enqueue pushes a capture job onto the bounded queue without blocking the
// request path. If the queue is full the job is dropped and counted.
func (p *Proxy) enqueue(job captureJob) {
	select {
	case p.queue <- job:
	default:
		p.dropped.Add(1)
	}
}

// Dropped returns the number of captures dropped because the queue was full.
func (p *Proxy) Dropped() int64 {
	return p.dropped.Load()
}

// Handler returns an http.Handler that transparently proxies to target.
func (p *Proxy) Handler(target *url.URL) http.Handler {
	rp := httputil.NewSingleHostReverseProxy(target)
	rp.Transport = &captureTransport{base: http.DefaultTransport, proxy: p}

	// Capture connection-level errors (ECONNREFUSED, timeouts, etc.) as 502s.
	rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		if p.capturing.Load() {
			p.enqueue(captureJob{
				method: r.Method,
				url:    requestURL(r.URL),
				status: http.StatusBadGateway,
				errInfo: core.ErrorInfo{
					Type:    "upstream_error",
					Message: err.Error(),
				},
			})
		}
		w.WriteHeader(http.StatusBadGateway)
		fmt.Fprintf(w, "cachet proxy: upstream unreachable: %v\n", err)
	}
	return rp
}

type captureTransport struct {
	base  http.RoundTripper
	proxy *Proxy
}

func (t *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	max := t.proxy.maxBodyBytes
	if max <= 0 {
		max = defaultMaxBodyBytes
	}

	// Capture only a bounded PREFIX of the request body while forwarding the
	// FULL, untouched stream upstream. The tee reader copies up to `max` bytes
	// into reqPrefix as the body is read by the transport; everything still
	// flows through to upstream unchanged.
	var reqPrefix *cappedBuffer
	if req.Body != nil {
		reqPrefix = newCappedBuffer(max)
		req.Body = &teeReadCloser{
			src: req.Body,
			tee: reqPrefix,
		}
	}

	// Snapshot request fields before the goroutine runs to avoid data races.
	method := req.Method
	reqURL := requestURL(req.URL)
	reqHeaders := flattenHeaders(req.Header)
	contentEncoding := ""

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	// Auto-arm: flip capturing on after the dev server returns its first healthy response.
	if t.proxy.autoArm && !t.proxy.capturing.Load() && resp.StatusCode < t.proxy.minStatus {
		t.proxy.capturing.CompareAndSwap(false, true)
	}

	if !(t.proxy.capturing.Load() && resp.StatusCode >= t.proxy.minStatus) {
		return resp, nil
	}

	status := resp.StatusCode
	respHeaders := flattenHeaders(resp.Header)
	contentEncoding = strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))

	// Replace resp.Body with a tee that forwards the FULL body to the client and
	// captures only a bounded prefix. The capture is enqueued once the client has
	// finished consuming the body (EOF or Close), so the client never receives
	// fewer bytes than upstream sent.
	respPrefix := newCappedBuffer(max)
	original := resp.Body
	resp.Body = &captureOnCloseBody{
		src:    original,
		tee:    respPrefix,
		closed: false,
		onDone: func() {
			respBody, truncated := decodeBody(respPrefix.Bytes(), respPrefix.Truncated(), contentEncoding)
			// reqPrefix may be nil (no request body) or filled by the time the
			// response body is consumed.
			var reqBody string
			if reqPrefix != nil {
				rb, _ := decodeBody(reqPrefix.Bytes(), reqPrefix.Truncated(), "")
				reqBody = rb
			}
			t.proxy.enqueue(captureJob{
				method:      method,
				url:         reqURL,
				status:      status,
				reqHeaders:  reqHeaders,
				reqBody:     reqBody,
				respHeaders: respHeaders,
				respBody:    respBody,
				truncated:   truncated,
				errInfo:     errorInfoFromStatus(status, []byte(respBody)),
			})
		},
	}

	return resp, nil
}

// requestURL renders a URL's path plus query string (path?query) so downstream
// redaction (core.RedactURL) can mask query-string secrets.
func requestURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	if u.RawQuery != "" {
		return u.Path + "?" + u.RawQuery
	}
	return u.Path
}

// decodeBody decompresses the captured prefix when it was gzip/deflate encoded
// so the stored copy is plaintext (and redaction can match secrets inside it).
// The body forwarded to the client is never touched by this — only the captured
// copy. On decode failure it falls back to the raw bytes. A prefix of a larger
// stream may decode partially then hit an unexpected EOF; that partial plaintext
// is still returned (better for redaction than raw compressed bytes).
func decodeBody(raw []byte, truncated bool, contentEncoding string) (string, bool) {
	if len(raw) == 0 {
		return "", truncated
	}
	switch contentEncoding {
	case "gzip", "x-gzip":
		if out, ok := tryDecode(raw, func(r io.Reader) (io.Reader, error) { return gzip.NewReader(r) }); ok {
			return out, truncated
		}
	case "deflate":
		if out, ok := tryDecode(raw, func(r io.Reader) (io.Reader, error) { return flate.NewReader(r), nil }); ok {
			return out, truncated
		}
	}
	return string(raw), truncated
}

// tryDecode runs a decompressor over raw and returns the decoded text. A
// truncated stream (prefix of a larger body) typically decodes some bytes then
// returns io.ErrUnexpectedEOF / io.EOF; in that case the partial plaintext is
// still returned as a success. Only a hard failure with zero output falls back.
func tryDecode(raw []byte, newReader func(io.Reader) (io.Reader, error)) (string, bool) {
	r, err := newReader(bytes.NewReader(raw))
	if err != nil {
		return "", false
	}
	if rc, ok := r.(io.Closer); ok {
		defer rc.Close()
	}
	out, err := io.ReadAll(r)
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			if len(out) > 0 {
				return string(out), true
			}
		}
		return "", false
	}
	return string(out), true
}

func (p *Proxy) capture(job captureJob) {
	f := &core.Failure{
		Request: core.Request{
			Method:  job.method,
			URL:     job.url,
			Headers: job.reqHeaders,
			Body:    job.reqBody,
		},
		Response: core.Response{
			Status:  job.status,
			Headers: job.respHeaders,
			Body:    job.respBody,
		},
		Error: job.errInfo,
	}
	setResponseTruncated(&f.Response, job.truncated)
	safe, err := pipeline.Ingest(f, p.cfg, p.store)
	if err != nil {
		fmt.Fprintf(os.Stderr, "  cachet proxy: capture failed: %v\n", err)
		return
	}
	if p.onCapture != nil {
		p.onCapture(safe)
	}
}

func flattenHeaders(h http.Header) map[string]string {
	if h == nil {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vs := range h {
		out[k] = strings.Join(vs, ", ")
	}
	return out
}

func errorInfoFromStatus(status int, body []byte) core.ErrorInfo {
	errType := "server_error"
	if status >= 400 && status < 500 {
		errType = "client_error"
	}
	msg := http.StatusText(status)
	// Use the response body as the message when it's short enough to be readable.
	if len(body) > 0 && len(body) <= 512 {
		msg = strings.TrimSpace(string(body))
	}
	return core.ErrorInfo{Type: errType, Message: msg}
}

// cappedBuffer accumulates up to cap bytes and remembers whether more bytes were
// offered than it retained (truncation).
type cappedBuffer struct {
	buf       bytes.Buffer
	cap       int
	truncated bool
}

func newCappedBuffer(cap int) *cappedBuffer {
	if cap < 0 {
		cap = 0
	}
	return &cappedBuffer{cap: cap}
}

// Write retains only the prefix up to cap; excess is discarded but flagged.
func (c *cappedBuffer) Write(p []byte) (int, error) {
	remaining := c.cap - c.buf.Len()
	if remaining <= 0 {
		if len(p) > 0 {
			c.truncated = true
		}
		return len(p), nil
	}
	if len(p) > remaining {
		c.buf.Write(p[:remaining])
		c.truncated = true
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func (c *cappedBuffer) Bytes() []byte   { return c.buf.Bytes() }
func (c *cappedBuffer) Truncated() bool { return c.truncated }

// teeReadCloser forwards the full src stream while teeing a bounded prefix into
// tee. Used for the request body so upstream gets every byte intact.
type teeReadCloser struct {
	src io.ReadCloser
	tee *cappedBuffer
}

func (t *teeReadCloser) Read(p []byte) (int, error) {
	n, err := t.src.Read(p)
	if n > 0 {
		_, _ = t.tee.Write(p[:n])
	}
	return n, err
}

func (t *teeReadCloser) Close() error { return t.src.Close() }

// captureOnCloseBody forwards the full upstream response body to the client,
// teeing a bounded prefix into tee, and invokes onDone exactly once when the
// body has been fully consumed (EOF) or closed. This guarantees the client
// receives every byte before a capture is enqueued.
type captureOnCloseBody struct {
	src    io.ReadCloser
	tee    *cappedBuffer
	onDone func()
	closed bool
	done   bool
}

func (b *captureOnCloseBody) Read(p []byte) (int, error) {
	n, err := b.src.Read(p)
	if n > 0 {
		_, _ = b.tee.Write(p[:n])
	}
	if err == io.EOF {
		b.finish()
	}
	return n, err
}

func (b *captureOnCloseBody) Close() error {
	// Drain any remaining bytes into the tee (bounded) so the prefix is complete
	// even if the client stops reading early, then finish.
	if !b.done {
		_, _ = io.Copy(b.tee, b.src)
		b.finish()
	}
	b.closed = true
	return b.src.Close()
}

func (b *captureOnCloseBody) finish() {
	if b.done {
		return
	}
	b.done = true
	if b.onDone != nil {
		b.onDone()
	}
}

// setResponseTruncated records whether the captured response body prefix was
// capped, so downstream consumers (and the LLM prompt) know the stored body is
// only a bounded prefix of what the client actually received.
func setResponseTruncated(r *core.Response, truncated bool) {
	r.Truncated = truncated
}
