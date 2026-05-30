// Package mcp implements a Model Context Protocol (MCP) server over stdio,
// exposing cachet's failure and case memory to AI coding agents via JSON-RPC 2.0.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/storage"
)

// Stores is the data seam the MCP server reads from. It is satisfied by the
// live storage-backed implementation and by in-memory fakes in tests.
type Stores interface {
	ListRecent() ([]*core.Failure, error)
	GetFailure(id string) (*core.Failure, error)
	LatestFailure() (*core.Failure, error)
	ListCases() ([]*core.Case, error)
}

// liveStores is the production Stores backed by local and global storage.
type liveStores struct {
	local  *storage.LocalStore
	global *storage.GlobalStore
}

// NewLiveStores returns a Stores backed by on-disk storage. recentDir is the
// directory of ephemeral captured failures; baseDir is the global cachet base
// directory (e.g. from storage.DefaultBaseDir()).
func NewLiveStores(recentDir, baseDir string) (Stores, error) {
	global, err := storage.NewGlobalStore(baseDir)
	if err != nil {
		return nil, fmt.Errorf("init global store: %w", err)
	}
	return &liveStores{
		local:  storage.NewLocalStore(recentDir),
		global: global,
	}, nil
}

func (s *liveStores) ListRecent() ([]*core.Failure, error) {
	ids, err := s.local.ListIDs()
	if err != nil {
		return nil, fmt.Errorf("list recent ids: %w", err)
	}
	failures := make([]*core.Failure, 0, len(ids))
	for _, id := range ids {
		f, err := s.local.ReadFailure(id)
		if err != nil {
			// Skip unreadable entries rather than failing the whole listing.
			continue
		}
		failures = append(failures, f)
	}
	return failures, nil
}

func (s *liveStores) GetFailure(id string) (*core.Failure, error) {
	return s.local.ReadFailure(id)
}

func (s *liveStores) LatestFailure() (*core.Failure, error) {
	id, err := s.local.LatestID()
	if err != nil {
		return nil, fmt.Errorf("latest id: %w", err)
	}
	if id == "" {
		return nil, nil
	}
	return s.local.ReadFailure(id)
}

func (s *liveStores) ListCases() ([]*core.Case, error) {
	return s.global.ListCases()
}

// Server is a JSON-RPC 2.0 MCP server over stdio.
type Server struct {
	stores Stores
}

// NewServer constructs a Server reading from the given Stores.
func NewServer(stores Stores) *Server {
	return &Server{stores: stores}
}

const (
	protocolVersion = "2024-11-05"
	serverName      = "cachet"
	serverVersion   = "0.1.0"
)

// JSON-RPC error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// rpcRequest is an incoming JSON-RPC 2.0 request (or notification).
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// rpcError is the error object of a JSON-RPC 2.0 response.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// rpcResponse is an outgoing JSON-RPC 2.0 response.
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve reads newline-delimited JSON-RPC requests from in, dispatches each, and
// writes one JSON response object per line to out. It returns when in is
// exhausted or ctx is cancelled.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	// Allow large request lines (default Scanner buffer is 64KB).
	sc.Buffer(make([]byte, 0, 1<<20), 8<<20)

	enc := json.NewEncoder(out)

	for sc.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}

		resp, write := s.handleLine([]byte(line))
		if !write {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return fmt.Errorf("encode response: %w", err)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read input: %w", err)
	}
	return nil
}

// handleLine parses and dispatches a single request line. The bool reports
// whether a response should be written (false for notifications).
func (s *Server) handleLine(line []byte) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return errorResponse(nil, codeParseError, "parse error"), true
	}

	// Notifications have no id and expect no response.
	if len(req.ID) == 0 {
		return rpcResponse{}, false
	}

	result, rpcErr := s.dispatch(req)
	if rpcErr != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}, true
	}
	return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, true
}

// dispatch routes a request to the appropriate handler.
func (s *Server) dispatch(req rpcRequest) (interface{}, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]interface{}{
			"protocolVersion": protocolVersion,
			"capabilities": map[string]interface{}{
				"tools": map[string]interface{}{},
			},
			"serverInfo": map[string]interface{}{
				"name":    serverName,
				"version": serverVersion,
			},
		}, nil

	case "tools/list":
		return map[string]interface{}{"tools": toolDefs()}, nil

	case "tools/call":
		return s.toolsCall(req.Params)

	default:
		return nil, &rpcError{Code: codeMethodNotFound, Message: "method not found: " + req.Method}
	}
}

// toolsCall handles the tools/call method.
func (s *Server) toolsCall(params json.RawMessage) (interface{}, *rpcError) {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &call); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params: " + err.Error()}
		}
	}

	text, rpcErr := s.runTool(call.Name, call.Arguments)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return map[string]interface{}{
		"content": []map[string]interface{}{
			{"type": "text", "text": text},
		},
	}, nil
}

// runTool executes a named tool and returns its text result.
func (s *Server) runTool(name string, args json.RawMessage) (string, *rpcError) {
	switch name {
	case "list_recent_failures":
		return s.toolListRecent()
	case "get_failure":
		return s.toolGetFailure(args)
	case "get_latest_failure":
		return s.toolGetLatest()
	case "search_cases":
		return s.toolSearchCases(args)
	case "build_prompt":
		return s.toolBuildPrompt(args)
	default:
		return "", &rpcError{Code: codeMethodNotFound, Message: "unknown tool: " + name}
	}
}

// failureSummary is the trimmed view returned by list_recent_failures.
type failureSummary struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
	Method      string `json:"method"`
	URL         string `json:"url"`
	Status      int    `json:"status"`
	ErrorType   string `json:"errorType"`
	CapturedAt  string `json:"capturedAt"`
}

func summarize(f *core.Failure) failureSummary {
	return failureSummary{
		ID:          f.ID,
		Fingerprint: f.Fingerprint,
		Method:      f.Request.Method,
		URL:         f.Request.URL,
		Status:      f.Response.Status,
		ErrorType:   f.Error.Type,
		CapturedAt:  f.CapturedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

func (s *Server) toolListRecent() (string, *rpcError) {
	failures, err := s.stores.ListRecent()
	if err != nil {
		return "", internalErr(err)
	}
	summaries := make([]failureSummary, 0, len(failures))
	for _, f := range failures {
		summaries = append(summaries, summarize(f))
	}
	return prettyJSON(summaries)
}

func (s *Server) toolGetFailure(args json.RawMessage) (string, *rpcError) {
	var a struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return "", &rpcError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if a.ID == "" {
		return "", &rpcError{Code: codeInvalidParams, Message: "id is required"}
	}
	f, err := s.stores.GetFailure(a.ID)
	if err != nil {
		return "", internalErr(err)
	}
	if f == nil {
		return prettyJSON(map[string]string{"message": "no failure with id " + a.ID})
	}
	return prettyJSON(f)
}

func (s *Server) toolGetLatest() (string, *rpcError) {
	f, err := s.stores.LatestFailure()
	if err != nil {
		return "", internalErr(err)
	}
	if f == nil {
		return prettyJSON(map[string]string{"message": "no failures captured yet"})
	}
	return prettyJSON(f)
}

func (s *Server) toolSearchCases(args json.RawMessage) (string, *rpcError) {
	var a struct {
		Query       string `json:"query"`
		Fingerprint string `json:"fingerprint"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return "", &rpcError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
		}
	}

	cases, err := s.stores.ListCases()
	if err != nil {
		return "", internalErr(err)
	}

	var matched []*core.Case
	if a.Fingerprint != "" {
		matched = core.RankCases(a.Fingerprint, cases)
	} else if a.Query != "" {
		q := strings.ToLower(a.Query)
		for _, c := range cases {
			if matchesQuery(c, q) {
				matched = append(matched, c)
			}
		}
		// Stable order: highest confidence first, then newest.
		sort.SliceStable(matched, func(i, j int) bool {
			if matched[i].Confidence != matched[j].Confidence {
				return matched[i].Confidence > matched[j].Confidence
			}
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		})
	} else {
		matched = cases
	}

	if len(matched) > 10 {
		matched = matched[:10]
	}
	if matched == nil {
		matched = []*core.Case{}
	}
	return prettyJSON(matched)
}

func matchesQuery(c *core.Case, q string) bool {
	return strings.Contains(strings.ToLower(c.RootCause), q) ||
		strings.Contains(strings.ToLower(c.Fix), q) ||
		strings.Contains(strings.ToLower(c.Category), q) ||
		strings.Contains(strings.ToLower(c.Fingerprint), q)
}

func (s *Server) toolBuildPrompt(args json.RawMessage) (string, *rpcError) {
	var a struct {
		FailureID string `json:"failure_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return "", &rpcError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if a.FailureID == "" {
		return "", &rpcError{Code: codeInvalidParams, Message: "failure_id is required"}
	}
	f, err := s.stores.GetFailure(a.FailureID)
	if err != nil {
		return "", internalErr(err)
	}
	if f == nil {
		return "", &rpcError{Code: codeInvalidParams, Message: "no failure with id " + a.FailureID}
	}
	cases, err := s.stores.ListCases()
	if err != nil {
		return "", internalErr(err)
	}
	ranked := core.RankCases(f.Fingerprint, cases)
	return core.BuildPrompt(f, ranked), nil
}

// toolDefs returns the tool definitions advertised by tools/list.
func toolDefs() []map[string]interface{} {
	emptyObject := map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{},
	}
	stringProp := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "string", "description": desc}
	}
	return []map[string]interface{}{
		{
			"name":        "list_recent_failures",
			"description": "List recently captured API failures as compact summaries (id, fingerprint, method, url, status, errorType, capturedAt).",
			"inputSchema": emptyObject,
		},
		{
			"name":        "get_failure",
			"description": "Get a single captured failure by id, returned as full redacted JSON.",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"id": stringProp("The failure id (f_...)."),
				},
				"required": []string{"id"},
			},
		},
		{
			"name":        "get_latest_failure",
			"description": "Get the most recently captured failure as full redacted JSON.",
			"inputSchema": emptyObject,
		},
		{
			"name":        "search_cases",
			"description": "Search resolved cases. Provide 'fingerprint' to rank by fingerprint relevance, or 'query' to substring-match root cause, fix, category, and fingerprint. Returns up to 10 cases.",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query":       stringProp("Substring to match against root cause, fix, category, and fingerprint."),
					"fingerprint": stringProp("Fingerprint to rank cases by relevance."),
				},
			},
		},
		{
			"name":        "build_prompt",
			"description": "Build the LLM debugging prompt for a captured failure, including ranked past cases as memory.",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"failure_id": stringProp("The failure id (f_...) to build a prompt for."),
				},
				"required": []string{"failure_id"},
			},
		},
	}
}

// prettyJSON marshals v as indented JSON text.
func prettyJSON(v interface{}) (string, *rpcError) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", internalErr(err)
	}
	return string(data), nil
}

func internalErr(err error) *rpcError {
	return &rpcError{Code: codeInternalError, Message: err.Error()}
}

// errorResponse builds a JSON-RPC error response. id may be nil.
func errorResponse(id json.RawMessage, code int, msg string) rpcResponse {
	if id == nil {
		id = json.RawMessage("null")
	}
	return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}
