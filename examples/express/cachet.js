// cachet — Express error middleware
//
// Wire this as the LAST middleware in your Express app. It POSTs any 5xx
// failure (and any thrown error) to a running `cachet serve` instance, then
// re-throws so your normal error handling still runs.
//
//   const cachet = require("./cachet");
//   app.use(cachet());            // after all routes
//
// Start the receiver first:  cachet serve   (listens on 127.0.0.1:8088)

const CACHET_URL = process.env.CACHET_URL || "http://localhost:8088/ingest";

function cachet() {
  return function cachetErrorMiddleware(err, req, res, next) {
    const status = err.status || err.statusCode || res.statusCode || 500;
    if (status >= 500) {
      const payload = {
        request: {
          method: req.method,
          url: req.originalUrl || req.url,
          headers: req.headers, // cachet redacts auth headers server-side
          body: typeof req.body === "string" ? req.body : JSON.stringify(req.body ?? ""),
        },
        response: { status },
        error: {
          type: err.name || "Error",
          message: err.message || String(err),
          stack: err.stack || "",
        },
      };
      // Fire-and-forget: never block the request on telemetry.
      fetch(CACHET_URL, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      }).catch(() => {});
    }
    next(err);
  };
}

module.exports = cachet;
