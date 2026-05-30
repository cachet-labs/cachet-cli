# ◆ cachet

**Turn runtime API failures into structured AI-debugging context with memory.**

`cachet` sits between your app (where errors happen) and an LLM, builds high-quality diagnostic prompts, and learns from past fixes by storing resolved cases globally — so the same failure is never diagnosed from scratch twice.

```
cachet capture --url POST:/pay --status 500 --error timeout
cachet ask <failure-id>
cachet ask --latest

cachet proxy --port 8080 --target http://localhost:3000
cachet watch --ngrok

cachet verify <failure-id>
cachet cases
```

### AI agent skill

Using Claude Code, Cursor, Windsurf, or any [skills.sh](https://skills.sh)-compatible agent? Install the cachet skill for in-editor setup guidance, command reference, and troubleshooting:

```bash
npx skills add cachet-labs/cachet-cli
```

Then type `/cachet` in your agent.

---

## Install

```bash
npm install -g cachet-cli
```

Or download a binary directly from [GitHub Releases](https://github.com/cachet-labs/cachet-cli/releases).

---

## Quick start

### 1. Configure (one-time)

```bash
cachet config init
```

Or set environment variables:

```bash
export CACHET_PROVIDER=anthropic
export CACHET_API_KEY=sk-ant-...
```

Supports **Anthropic** (`claude-sonnet-4-6`) and **OpenAI** (`gpt-4o`).

### 2. Capture a failure

From flags (relative path or full URL both work):
```bash
cachet capture --url POST:/pay --status 500 --error timeout --body '{"amount":100}'
cachet capture --url POST:https://api.stripe.com/v1/charges --status 500 --error timeout
```

From stdin JSON (pipe from your app or log):
```bash
cat failure.json | cachet capture
```

`capture` never makes network calls. It redacts secrets, fingerprints the route, and stores the failure locally in `.cachet/recent/`.

### 3. Ask for a diagnosis

```bash
cachet ask <failure-id>
cachet ask --latest               # shorthand for the most recent failure
```

- With an LLM configured: sends a structured prompt and displays the diagnosis.
- Prompts are encoded in **[TOON](https://github.com/toon-format/toon)** (Token-Oriented Object Notation) — a compact, lossless alternative to JSON that reduces token usage on every call.
- Without config: prints the prompt to stdout — pipe it anywhere:

```bash
cachet ask <id> | pbcopy          # macOS clipboard
cachet ask <id> --clipboard       # cross-platform
cachet ask <id> > prompt.txt
```

### 4. Verify a fix and store the case

After you fix the bug:

```bash
cachet verify <failure-id>
```

`verify` replays the request and captures the git diff of your fix (uncommitted changes, else the last commit). The diff is **redacted before it leaves your machine**, then sent with the failure to the LLM resolver. The structured result (root cause, fix, category, confidence) is stored globally in `~/.cachet/cases/` and indexed by fingerprint. Low-confidence and duplicate resolutions are filtered out.

Future calls to `cachet ask` for the same endpoint + error pattern automatically inject matching cases via **tiered recall**:

1. **Exact** fingerprint match.
2. **Component-wise** — same route/error-type/method/status-class, so a `500` vs `503` or `timeout` vs `read_timeout` still resurfaces the fix.
3. **Semantic** (optional) — embedding similarity, catching cases that share *meaning* but neither fingerprint nor components.

Tier 3 is opt-in. Add an `embeddings` block to `cachet.config.json` (`provider: "openai"` or `"ollama"` for fully-local, no-cost embeddings); without it, tiers 1–2 run with zero extra network calls.

### 5. Browse your knowledge base

```bash
cachet cases                          # list all
cachet cases --filter category=timeout
cachet cases --filter confidence=0.8

cachet show <case-id>                 # inspect one
```

---

## Auto-capture with proxy or tunnel watcher

Skip `cachet capture` entirely — let cachet intercept failures automatically.

### Local reverse proxy

```bash
cachet proxy --port 8080 --target http://localhost:3000
```

Every request proxied through `:8080` that returns ≥ 400 (configurable with `--min-status`) is automatically redacted, fingerprinted, and stored. Connection errors to the upstream are captured as 502s.

```bash
cachet proxy --port 8080 --target http://localhost:3000 --min-status 500
```

### ngrok tunnel watcher

```bash
cachet watch --ngrok
```

Polls the ngrok local inspection API (`http://localhost:4040/api/requests/http`) every 2 seconds and captures any failing requests. Requires ngrok to be running (`ngrok http <port>`).

```bash
cachet watch --ngrok --port 4041       # non-default inspection port
cachet watch --ngrok --min-status 500  # only 5xx
```

Both modes print the failure ID and a ready-to-run `cachet ask` hint immediately after capture.

### Dev server + proxy in one command

The simplest zero-friction setup: configure once, then replace your normal dev command with `cachet dev`.

**Step 1 — add a `dev` section to `cachet.config.json`:**

```json
{
  "dev": {
    "command":   "bun run dev",
    "port":      3000,
    "proxyPort": 8080
  }
}
```

**Step 2 — run `cachet dev` instead of your usual command:**

```bash
cachet dev
```

cachet starts your dev server and the proxy together. Failures are captured automatically, but only after the server handles its first healthy response — so boot-time connection errors never pollute `.cachet/recent/`.

Or pass everything as flags for a one-off run without touching config:

```bash
cachet dev --command "npm run dev" --port 3000 --proxy-port 8080
```

---

## All commands

| Command | Description |
|---|---|
| `cachet capture` | Capture a failure from flags or stdin JSON |
| `cachet ask <id>` | Diagnose with AI (or print prompt if unconfigured) |
| `cachet ask --latest` | Diagnose the most recently captured failure |
| `cachet latest` | Print the most recent failure ID (for shell pipelines) |
| `cachet dev` | Start dev server + proxy together (configure once, replaces your dev command) |
| `cachet proxy` | Auto-capture via local reverse proxy |
| `cachet watch` | Auto-capture from ngrok tunnel |
| `cachet serve` | HTTP ingest endpoint for app/framework middleware (see `examples/`) |
| `cachet mcp` | MCP server (stdio) — let Claude Code / Cursor query cachet's memory |
| `cachet tui` | Interactive browser for failures + cases |
| `cachet stats` | Recurrence counts, category trends, and regressions |
| `cachet verify <id>` \| `--latest` | Replay + diff → resolve → store case (the diff is redacted first) |
| `cachet replay <id>` | Re-execute the stored request |
| `cachet cases` | List all resolved cases |
| `cachet show <id>` | Inspect a single case |
| `cachet delete <id>` | Delete a resolved case |
| `cachet prune` | Clean up failures / low-confidence cases (`--recent`, `--min-confidence`) |
| `cachet reindex` | Rebuild the fingerprint index from stored cases |
| `cachet config init` | Interactive setup wizard |

`ask`, `cases`, `show`, `latest`, and `stats` accept `--json` for piping to `jq` or AI agents.

### Use as an MCP server

Let an AI coding agent query cachet's learned memory while it debugs — no copy-paste:

```json
{ "mcpServers": { "cachet": { "command": "cachet", "args": ["mcp"] } } }
```

Tools exposed: `list_recent_failures`, `get_failure`, `get_latest_failure`, `search_cases`, `build_prompt`.

### Capture from your app

Run `cachet serve` and POST failures from a thin middleware — copy-paste shims for
Express, Next.js, FastAPI, and Go net/http live in [`examples/`](examples/).

---

## Redaction

Secrets are stripped **before** any prompt is built, LLM call is made, or data is written to disk.

Redaction runs on request/response bodies, the **request URL and query string** (userinfo and `?token=`/`?api_key=` style params), retained **header values**, and the **git diff** in `verify`.

Defaults (always applied):
- Headers: `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie`, `X-Api-Key`, `X-Auth-Token`, `X-Session-Token`, and more
- Values: Bearer tokens, JWTs, emails, AWS keys, plus GitHub / OpenAI / Stripe / Slack / Google keys, PEM private-key blocks, and DB connection strings with credentials

Add custom patterns in `cachet.config.json`:
```json
{
  "redact": {
    "headers": ["X-Internal-Token"],
    "patterns": ["secret_[a-z0-9]+"]
  }
}
```

---

## Token efficiency — TOON encoding

Prompts sent to the LLM are encoded in **[TOON](https://github.com/toon-format/toon)** (Token-Oriented Object Notation) rather than JSON. TOON is a compact, lossless representation of the JSON data model designed specifically for LLM input.

Data stays as JSON on disk. TOON is only used at the LLM boundary.

**Example — 3 past cases in TOON vs JSON:**

```
# TOON (4 lines)
similar_cases[3]{fingerprint,rootCause,fix,category,confidence}:
  POST:/pay:500:timeout,DB pool exhausted,Set MAX_CONNECTIONS=20,timeout,0.91
  POST:/pay:500:timeout,Redis timeout,Added circuit breaker,timeout,0.78
  POST:/pay:500:timeout,Stripe SDK timeout too low,Set stripe.Timeout=45s,upstream,0.65
```

vs. the equivalent JSON which repeats every key name three times.

---

## Storage

| What | Where |
|---|---|
| Captured failures | `./.cachet/recent/<id>.json` |
| Resolved cases | `~/.cachet/cases/<id>.json` |
| Fingerprint index | `~/.cachet/index.json` |
| Config | `./cachet.config.json` (gitignored) |

---

## Shell completion

```bash
cachet completion bash   >> ~/.bashrc
cachet completion zsh    >> ~/.zshrc
cachet completion fish   > ~/.config/fish/completions/cachet.fish
```

---

## License

MIT
