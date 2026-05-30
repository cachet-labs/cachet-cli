# cachet — FastAPI exception handler + 5xx middleware
#
# Install once on your app; any unhandled exception or 5xx response is POSTed to
# a running `cachet serve` instance, then the original error/response continues.
#
#   from fastapi import FastAPI
#   from cachet import install_cachet
#   app = FastAPI()
#   install_cachet(app)
#
# Start the receiver first:  cachet serve   (listens on 127.0.0.1:8088)
#
# Stdlib-only: uses urllib so there is no extra dependency.

import json
import os
import traceback
import urllib.request
from starlette.requests import Request
from starlette.responses import Response, JSONResponse

CACHET_URL = os.environ.get("CACHET_URL", "http://localhost:8088/ingest")


def _send(req: Request, status: int, exc: BaseException | None) -> None:
    payload = {
        "request": {
            "method": req.method,
            "url": req.url.path,
            "headers": dict(req.headers),  # cachet redacts auth headers server-side
            "body": "",
        },
        "response": {"status": status},
        "error": {
            "type": type(exc).__name__ if exc else "HTTPError",
            "message": str(exc) if exc else f"HTTP {status}",
            "stack": "".join(traceback.format_exception(exc)) if exc else "",
        },
    }
    data = json.dumps(payload).encode()
    request = urllib.request.Request(
        CACHET_URL, data=data, headers={"Content-Type": "application/json"}
    )
    try:  # fire-and-forget: never block the request on telemetry
        urllib.request.urlopen(request, timeout=2).close()
    except Exception:
        pass


def install_cachet(app) -> None:
    @app.middleware("http")
    async def _cachet_middleware(request: Request, call_next):
        try:
            response: Response = await call_next(request)
        except Exception as exc:
            _send(request, 500, exc)
            raise
        if response.status_code >= 500:
            _send(request, response.status_code, None)
        return response
