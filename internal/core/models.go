package core

import "time"

// Failure is a captured API error stored in .cachet/recent/<id>.json.
type Failure struct {
	ID          string    `json:"id"`
	CapturedAt  time.Time `json:"captured_at"`
	Request     Request   `json:"request"`
	Response    Response  `json:"response"`
	Error       ErrorInfo `json:"error"`
	Fingerprint string    `json:"fingerprint"`
}

// Request holds the outgoing HTTP request fields.
type Request struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
	Truncated bool              `json:"truncated,omitempty"`
}

// Response holds the HTTP response fields.
type Response struct {
	Status    int               `json:"status"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
	Truncated bool              `json:"truncated,omitempty"`
}

// ErrorInfo holds structured error metadata.
type ErrorInfo struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Stack   string `json:"stack"`
}

// Case is a resolved failure stored in ~/.cachet/cases/<id>.json.
type Case struct {
	ID          string    `json:"id"`
	Fingerprint string    `json:"fingerprint"`
	RootCause   string    `json:"root_cause"`
	Fix         string    `json:"fix"`
	Category    string    `json:"category"`
	Confidence  float64   `json:"confidence"`
	CreatedAt   time.Time `json:"created_at"`
	// Embedding is an optional semantic vector of the case text, populated at
	// verify time when an embedding provider is configured. It powers tier-2
	// (semantic) recall for failures whose fingerprints don't match exactly.
	// Omitted entirely when embeddings are not in use.
	Embedding []float64 `json:"embedding,omitempty"`
}

// EmbedText returns the canonical text used to embed a Case for semantic recall:
// its fingerprint plus root cause and fix. Keeping this in one place means the
// query side (ask) and the index side (verify) embed comparable text.
func (c *Case) EmbedText() string {
	return c.Fingerprint + "\n" + c.RootCause + "\n" + c.Fix
}

// FailureEmbedText returns the text used to embed a Failure on the query side so
// it can be compared against stored Case embeddings.
func FailureEmbedText(f *Failure) string {
	return f.Fingerprint + "\n" + f.Error.Type + ": " + f.Error.Message
}
