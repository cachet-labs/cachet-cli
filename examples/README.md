# cachet HTTP ingest — framework shims

These copy-pasteable shims let a running app POST a runtime failure into cachet
over HTTP, instead of shelling out to `cachet capture`. cachet redacts secrets,
fingerprints the failure, and stores it — same pipeline as the CLI.

## 1. Start the receiver

```bash
cachet serve            # listens on 127.0.0.1:8088 by default
cachet serve --port 9000
```

The server exposes:

| Method | Path        | Purpose                                  |
|--------|-------------|------------------------------------------|
| POST   | `/ingest`   | Capture a failure → `201 {id,fingerprint}` |
| POST   | `/capture`  | Alias for `/ingest`                      |
| GET    | `/healthz`  | Liveness probe → `200 {"status":"ok"}`   |

Bad JSON returns `400 {"error":"..."}`; a non-POST to `/ingest` returns `405`.
The request body is capped at 1 MiB.

## 2. Wire a shim into your app

| Framework | File                          | How                                             |
|-----------|-------------------------------|-------------------------------------------------|
| Express   | `express/cachet.js`           | `app.use(cachet())` as the LAST middleware      |
| Next.js   | `nextjs/cachet.ts`            | `export const POST = withCachet(handler)`       |
| FastAPI   | `fastapi/cachet.py`           | `install_cachet(app)`                           |
| Go        | `go/cachet.go.txt`            | `http.ListenAndServe(addr, cachet.Capture(mux))` (rename to `cachet.go`) |

Override the target with the `CACHET_URL` env var
(default `http://localhost:8088/ingest`). All shims are fire-and-forget: they
never block or fail the request if cachet is down.

> The Go shim ships as `.go.txt` so it is not compiled into the cachet module —
> copy it into your own project as `cachet.go` and set the package name.

## 3. JSON payload schema

All fields are optional; cachet tolerates missing ones. Any client-supplied
`id` is **ignored** — the server always generates a fresh `f_<uuid>`.

```json
{
  "request": {
    "method": "POST",
    "url": "/pay",
    "headers": { "Authorization": "Bearer ..." },
    "body": "{\"amount\":100}"
  },
  "response": {
    "status": 500,
    "headers": {},
    "body": "{\"error\":\"...\"}"
  },
  "error": {
    "type": "TimeoutError",
    "message": "upstream timed out",
    "stack": "...full stack trace..."
  }
}
```

The fingerprint is derived server-side as
`METHOD:NORMALIZED_ROUTE:STATUS:ERROR_TYPE`
(e.g. `POST:/pay:500:TimeoutError`). Sensitive headers (`Authorization`,
`Cookie`, `X-Api-Key`, …), bearer tokens, JWTs, emails, and provider API keys
are redacted to `[REDACTED]` before anything is written to disk — send raw
headers safely.

## 4. Inspect captured failures

```bash
cachet latest          # show the most recent capture
cachet ask --latest    # build an AI-debugging prompt for it
```
