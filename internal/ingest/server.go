// Package ingest exposes an HTTP endpoint that lets a running application POST a
// runtime API failure into cachet over HTTP instead of shelling out to the CLI.
//
// Every captured failure is routed through pipeline.Ingest, which enforces the
// mandatory redact -> fingerprint -> store sequence and always regenerates the
// failure ID server-side. The handler never trusts a client-supplied id and
// never writes to disk directly.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/cachet-labs/cachet-cli/internal/core"
	"github.com/cachet-labs/cachet-cli/internal/pipeline"
	"github.com/cachet-labs/cachet-cli/internal/storage"
	"github.com/cachet-labs/cachet-cli/pkg/config"
)

// maxBodyBytes caps the size of an ingest request body to defend against
// memory-exhaustion from oversized payloads. 1 MiB is generous for a failure
// record (method/path/status + an error message and stack trace).
const maxBodyBytes = 1 << 20 // 1 MiB

// Handler returns an http.Handler exposing the cachet ingest API:
//
//	POST /ingest, POST /capture  -> capture a failure (201 {id,fingerprint})
//	GET  /healthz                -> liveness probe (200 {"status":"ok"})
//
// onCapture, when non-nil, is invoked with the sanitised, stored failure after a
// successful capture (e.g. to print a notice or arm a follow-up). cfg supplies
// redaction settings; store is where sanitised failures are persisted.
func Handler(cfg *config.Config, store *storage.LocalStore, onCapture func(*core.Failure)) http.Handler {
	mux := http.NewServeMux()
	capture := captureHandler(cfg, store, onCapture)
	mux.HandleFunc("/ingest", capture)
	mux.HandleFunc("/capture", capture)
	mux.HandleFunc("/healthz", healthHandler)
	return mux
}

// captureHandler builds the POST handler shared by /ingest and /capture.
func captureHandler(cfg *config.Config, store *storage.LocalStore, onCapture func(*core.Failure)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed; use POST")
			return
		}

		// Cap the body and reject anything larger than maxBodyBytes.
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)

		var f core.Failure
		dec := json.NewDecoder(r.Body)
		if err := dec.Decode(&f); err != nil {
			// Includes malformed JSON and bodies exceeding the size cap. Never
			// panic on malformed input.
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}

		// pipeline.Ingest is the single enforcement point: it redacts, computes
		// the fingerprint, regenerates the id server-side (the client-supplied
		// id is discarded), and writes the sanitised copy to disk.
		safe, err := pipeline.Ingest(&f, cfg, store)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "ingest failed: "+err.Error())
			return
		}

		if onCapture != nil {
			onCapture(safe)
		}

		writeJSON(w, http.StatusCreated, map[string]string{
			"id":          safe.ID,
			"fingerprint": safe.Fingerprint,
		})
	}
}

// healthHandler answers liveness probes.
func healthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed; use GET")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// writeJSON encodes v as a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError emits a JSON error body: {"error":"..."}.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// ListenAndServe runs an HTTP server bound to addr exposing Handler. It blocks
// until ctx is cancelled, at which point it performs a graceful shutdown and
// returns. A nil return (or http.ErrServerClosed) indicates a clean stop.
func ListenAndServe(ctx context.Context, addr string, cfg *config.Config, store *storage.LocalStore, onCapture func(*core.Failure)) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           Handler(cfg, store, onCapture),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
