# Cachet CLI — Claude Context

## What This Is

`cachet` is an open-source Go CLI that turns runtime API failures into structured AI-debugging context with memory. It sits between your app (where errors happen) and an LLM (Claude, OpenAI, etc.), builds high-quality prompts, and learns from past fixes by storing resolved cases globally.

Full implementation plan and data models: `Plan.md`.

---

## Essential Commands

```bash
# Build
go build -o cachet .

# Run without installing
go run . capture --url POST:/pay --status 500 --error timeout
go run . capture --url POST:https://api.example.com/pay --status 500 --error timeout

# Test
go test ./...
go test ./internal/core/... -v

# Vet + format (run before committing)
go vet ./...
gofmt -w .

# Install locally
go install .

# Add a dependency
go get github.com/some/dep
go mod tidy

# Cross-compile
GOOS=linux GOARCH=amd64 go build -o cachet-linux .
GOOS=darwin GOARCH=arm64 go build -o cachet-darwin-arm64 .
```

---

## Project Structure

```
cachet-cli/
├── main.go                         # entrypoint — calls cmd.Execute()
├── go.mod / go.sum
│
├── cmd/                            # cobra command definitions (thin layer only)
│   ├── root.go                     # root cmd; config Load+Validate+Warnings in PersistentPreRunE
│   ├── storage.go                  # shared newLocalStore/newGlobalStore/newIndex helpers
│   ├── output.go                   # persistent --json flag + printJSON helper
│   ├── capture.go                  # cachet capture (stdin JSON or flags)
│   ├── ask.go                      # cachet ask <id> / --latest / --json (tiered recall + verify nudge)
│   ├── latest.go                   # cachet latest / --json
│   ├── dev.go                      # cachet dev --command --port --proxy-port
│   ├── proxy.go                    # cachet proxy --port --target
│   ├── serve.go                    # cachet serve --port (HTTP ingest endpoint)
│   ├── mcp.go                      # cachet mcp (stdio MCP server)
│   ├── tui.go                      # cachet tui (interactive browser)
│   ├── stats.go                    # cachet stats / --json (analytics)
│   ├── watch.go                    # cachet watch --ngrok
│   ├── verify.go                   # cachet verify <id> / --latest (redacts diff, confidence gate, dedup)
│   ├── cases.go                    # cachet cases / --json (full IDs)
│   ├── show.go                     # cachet show <case-id> / --json
│   ├── replay.go                   # cachet replay <id>
│   ├── delete.go                   # cachet delete <case-id>
│   ├── prune.go                    # cachet prune --recent / --min-confidence
│   └── reindex.go                  # cachet reindex (rebuild index from cases)
│
├── internal/
│   ├── core/
│   │   ├── fingerprint.go          # METHOD:NORMALIZED_ROUTE:STATUS:ERROR_TYPE (+ NormalizeErrorType, entropy-gated id collapse)
│   │   ├── formatter.go            # failure + past cases → TOON prompt, untrusted-data fenced
│   │   ├── recall.go               # ScoreFingerprint / RankCases — component-wise tiered recall
│   │   ├── redact.go               # headers + RedactURL (query/userinfo) + expanded secret patterns
│   │   ├── resolver.go             # LLM response → Case (confidence defaults 0.0, no clamp)
│   │   └── toon.go                 # TOON encoder (toonFailure, toonCases) for LLM input
│   │
│   ├── pipeline/
│   │   └── ingest.go               # redact→fingerprint→store; ALWAYS regenerates ID server-side
│   │
│   ├── devserver/
│   │   ├── supervisor.go           # dev server + proxy supervisor (autoArm mode)
│   │   ├── supervisor_unix.go      # process-group create + SIGTERM/SIGKILL to -pgid (!windows)
│   │   └── supervisor_windows.go   # windows process termination
│   │
│   ├── proxy/
│   │   └── proxy.go                # stream-safe capture (tee bounded prefix), gzip-decode, bounded worker pool
│   │
│   ├── ingest/
│   │   └── server.go               # HTTP ingest endpoint → pipeline.Ingest (cachet serve)
│   │
│   ├── mcp/
│   │   └── server.go               # stdio JSON-RPC MCP server over storage+core read paths (cachet mcp)
│   │
│   ├── tui/
│   │   ├── model.go / view.go / tui.go  # bubbletea browser for failures + cases (cachet tui)
│   │
│   ├── analytics/
│   │   └── analytics.go            # pure Compute/Regressions over cases+failures (cachet stats)
│   │
│   ├── watcher/
│   │   └── ngrok.go                # ngrok inspection API poller
│   │
│   ├── storage/
│   │   ├── validate.go             # ValidateID + containedJoin (path-traversal defense)
│   │   ├── atomic.go               # writeFileAtomic (temp+fsync+rename, 0600)
│   │   ├── local.go                # .cachet/recent/<id>.json + LatestID() + DeleteFailure
│   │   ├── global.go               # NewGlobalStore(baseDir) → cases/<id>.json + DeleteCase
│   │   └── index.go                # NewIndex(baseDir): corruption-recovery, lock, RebuildFromCases
│   │
│   └── llm/
│       ├── adapter.go              # LLMAdapter interface
│       ├── anthropic.go            # Anthropic adapter (official Go SDK)
│       ├── openai.go               # OpenAI adapter (raw HTTP, no SDK)
│       └── stdout.go               # no-config fallback: print prompt to stdout
│
└── pkg/
    └── config/
        └── config.go               # cachet.config.json loader via viper
```

**Rule:** `cmd/` files must stay thin — they parse flags, call `internal/` packages, and print results. No business logic in `cmd/`.

---

## Storage Locations

| What | Path |
|---|---|
| Captured failures (ephemeral) | `./.cachet/recent/<id>.json` |
| Resolved cases (persistent) | `~/.cachet/cases/<id>.json` |
| Fingerprint index | `~/.cachet/index.json` |
| User config | `./cachet.config.json` (gitignored) |

---

## Data Model Quick Reference

**Failure ID format:** `f_` prefix + UUID (e.g. `f_550e8400-e29b-41d4-a716-446655440000`)
**Case ID format:** `c_` prefix + UUID

**Fingerprint formula:**
```
METHOD:NORMALIZED_ROUTE:STATUS:ERROR_TYPE
```
Route normalization: UUID segments, numeric segments, and hash-like segments (>24 chars) all become `:id`.
Example: `GET /users/123 404 not_found` → `GET:/users/:id:404:not_found`

---

## Key Invariants — Never Violate These

1. **Redaction is always first.** `redact.Failure()` must be called before prompt building, before LLM send, and before writing any user-supplied body to disk.
2. **Storage is append-only.** Failures and cases are never mutated after write. New data always gets a new ID.
3. **`LLMAdapter` interface is the only LLM boundary.** No LLM SDK imports outside `internal/llm/`. All adapters implement `Ask(prompt string) (string, error)`.
4. **`capture` and `latest` never make network calls.** Only `ask`, `verify`, `replay`, `proxy`, and `watch` touch the network.
5. **No-config mode must always work.** If `cachet.config.json` is absent or has no provider, `ask` prints the prompt to stdout instead of erroring.
6. **LLM prompts use TOON, not JSON.** Storage stays JSON; TOON encoding (`internal/core/toon.go`) is applied only at the LLM input boundary in `BuildPrompt` and `BuildResolverPrompt`. Do not pass raw JSON objects into prompts.
7. **Redaction also covers the git diff, request URL/query, and header values.** `verify` must `RedactString` the diff before `BuildResolverPrompt`; `RedactFailure` runs `RedactURL` and pattern-scans retained header values. The diff is the highest-secret-density input — never send it raw.
8. **Externally-supplied IDs are never trusted as paths.** `pipeline.Ingest` always regenerates `f.ID`; every storage read/write calls `ValidateID` + `containedJoin`. IDs from stdin JSON, CLI args, or HTTP bodies must pass validation.
9. **The proxy never alters bytes forwarded to the client/upstream.** Only a bounded prefix is teed for capture (and gzip-decoded for the stored copy); the live stream is untouched.

---

## Config Schema (`cachet.config.json`)

```json
{
  "provider": "anthropic",
  "apiKey": "sk-ant-...",
  "model": "claude-sonnet-4-6",
  "temperature": 0.2,
  "redact": {
    "headers": ["Authorization", "Cookie", "X-Api-Key"],
    "patterns": ["Bearer [^ ]+", "[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+"]
  },
  "dev": {
    "command":   "bun run dev",
    "port":      3000,
    "proxyPort": 8080,
    "minStatus": 400
  },
  "embeddings": {
    "provider": "openai",
    "apiKey":   "sk-...",
    "model":    "text-embedding-3-small"
  }
}
```

`embeddings` is optional and enables **tier-3 semantic recall**. `provider` is
`"openai"` (needs `apiKey`) or `"ollama"` (local; set `"url"`, default
`http://localhost:11434`, `model` default `nomic-embed-text`). When absent,
recall uses tier-1 (exact fingerprint) + tier-2 (component-wise) only — no
embedding network calls. Recall cascade lives in `cmd/ask.go:loadSimilarCases`;
`verify` embeds and stores the vector on the `Case`.

Env var overrides (take precedence over file):
- `CACHET_API_KEY` — overrides `apiKey`
- `CACHET_PROVIDER` — overrides `provider`
- `CACHET_MODEL` — overrides `model`

---

## Redaction Defaults (always applied, even without config)

**Headers stripped entirely:**
`Authorization`, `Cookie`, `Set-Cookie`, `X-Api-Key`, `X-Auth-Token`

**Values masked to `[REDACTED]`:**
- Bearer tokens (case-insensitive — matches `Bearer`, `bearer`, etc.)
- JWTs (`eyJ...`)
- Email addresses
- AWS access key IDs (`AKIA...`)

User patterns from `cachet.config.json` are appended, never replace, the defaults.

---

## LLM Adapter Selection Logic

```
if config.provider == "anthropic" && config.apiKey != ""  → anthropic adapter
if config.provider == "openai"    && config.apiKey != ""  → openai adapter
otherwise                                                  → stdout adapter
```

The stdout adapter prints the fully-built prompt and exits 0. It is not an error state.

---

## Error Handling Conventions

- Return `error` from all `internal/` functions; never `os.Exit` inside a library.
- `cmd/` files call `cobra.CheckErr()` or print and `os.Exit(1)` after getting an error from internal packages.
- Wrap errors with context: `fmt.Errorf("store failure: %w", err)`.
- Never swallow errors silently.

---

## Testing Conventions

- Unit tests live alongside their source files: `fingerprint_test.go` next to `fingerprint.go`.
- Use table-driven tests for `fingerprint` and `redact` — they have many input/output cases.
- No mocking of the filesystem — use `t.TempDir()` for storage tests.
- LLM adapters are tested with a stub that implements `LLMAdapter` and returns a fixed response string.
- Golden files for formatter output go in `internal/core/testdata/`.

---

## Go Style Conventions

- `gofmt` enforced — run `gofmt -w .` before committing.
- Exported types and functions get a single-line doc comment. Unexported ones only if the behavior is non-obvious.
- Prefer explicit error returns over panics everywhere except `main()` during setup.
- Keep `cmd/` files under ~100 lines each; extract helpers to `internal/` if they grow.
- IDs generated with `github.com/google/uuid` — always use `uuid.New().String()` and prepend the type prefix (`f_`, `c_`).

---

## Phase Status

| Phase | Scope | Status |
|---|---|---|
| 1 | capture, ask, cases, show + all internals | Complete |
| 2 | verify, replay, memory injection, OpenAI adapter | Complete |
| 3 | proxy, watch (ngrok), latest, pipeline refactor | Complete |
| 3b | `cachet dev` — dev server + proxy supervisor, autoArm, DevConfig | Complete |
| 4 | Foundation hardening — path-traversal fix, atomic+recoverable storage, redaction everywhere (diff/URL/headers), tiered recall, proxy stream-safety+gzip, dev process-group kill, config validation, tests for all packages | Complete |
| 5 | MCP server, HTTP ingest + framework SDK shims, TUI browser, cross-case analytics, lifecycle cmds (delete/prune/reindex), `--json` output | Complete |
| 6 | shell completion, goreleaser, brew tap | Not started |

---

## What NOT to Do

- Do not add cloud sync, a web dashboard, or team-sharing features — these are explicitly out of scope.
- Do not import LLM SDKs outside `internal/llm/`.
- Do not add retries or circuit breakers to LLM calls in MVP — keep the adapter thin.
- Do not store raw user secrets in failures on disk — redaction must run before any write.
- Do not use `cobra.OnInitialize` for anything that does I/O beyond reading the config file.
- Do not add `--verbose` debug logging yet — defer to Phase 4.
