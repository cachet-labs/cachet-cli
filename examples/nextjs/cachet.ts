// cachet — Next.js (App Router) helper
//
// Wrap a Route Handler so any thrown error or 5xx response is POSTed to a
// running `cachet serve` instance, then re-thrown.
//
//   // app/api/pay/route.ts
//   import { withCachet } from "@/cachet";
//   export const POST = withCachet(async (req) => {
//     // ...your handler...
//   });
//
// Start the receiver first:  cachet serve   (listens on 127.0.0.1:8088)

const CACHET_URL = process.env.CACHET_URL ?? "http://localhost:8088/ingest";

type Handler = (req: Request) => Promise<Response> | Response;

async function report(req: Request, status: number, err: unknown) {
  const e = err as { name?: string; message?: string; stack?: string };
  const payload = {
    request: {
      method: req.method,
      url: new URL(req.url).pathname,
      headers: Object.fromEntries(req.headers), // cachet redacts auth headers
      body: "",
    },
    response: { status },
    error: {
      type: e?.name ?? "Error",
      message: e?.message ?? String(err),
      stack: e?.stack ?? "",
    },
  };
  try {
    await fetch(CACHET_URL, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
  } catch {
    /* never let telemetry break the request */
  }
}

export function withCachet(handler: Handler): Handler {
  return async (req: Request) => {
    try {
      const res = await handler(req);
      if (res.status >= 500) await report(req, res.status, new Error(`HTTP ${res.status}`));
      return res;
    } catch (err) {
      await report(req, 500, err);
      throw err;
    }
  };
}
