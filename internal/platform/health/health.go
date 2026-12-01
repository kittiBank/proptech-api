// Package health serves the liveness (/healthz) and readiness (/readyz) probes.
//
// Both reply with plain JSON, not the API envelope (API_SPEC.md §1, exceptions).
package health

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// Checker checks one dependency (Postgres, Redis, MinIO…) the API needs to serve traffic.
type Checker interface {
	Name() string
	Check(ctx context.Context) error
}

type checkFunc struct {
	name string
	fn   func(context.Context) error
}

func (c checkFunc) Name() string                    { return c.name }
func (c checkFunc) Check(ctx context.Context) error { return c.fn(ctx) }

// CheckFunc adapts a function to a named Checker.
func CheckFunc(name string, fn func(context.Context) error) Checker {
	return checkFunc{name: name, fn: fn}
}

// Handler serves the health endpoints.
type Handler struct {
	log     *slog.Logger
	timeout time.Duration
	checks  []Checker
}

// NewHandler returns a Handler that runs checks on /readyz, each bounded by timeout.
func NewHandler(log *slog.Logger, timeout time.Duration, checks ...Checker) *Handler {
	return &Handler{log: log, timeout: timeout, checks: checks}
}

type response struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks,omitempty"`
}

// Live handles GET /healthz: the process is up. It never checks dependencies,
// so a database outage doesn't make the orchestrator restart healthy API containers.
func (h *Handler) Live(w http.ResponseWriter, _ *http.Request) {
	write(w, http.StatusOK, response{Status: "ok"})
}

// Ready handles GET /readyz: every dependency answered within the timeout.
// Failures are logged with details; the client only sees "ok" or "fail" per check.
func (h *Handler) Ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()

	results := make(map[string]string, len(h.checks))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, c := range h.checks {
		wg.Go(func() {
			status := "ok"
			if err := c.Check(ctx); err != nil {
				status = "fail"
				h.log.WarnContext(ctx, "readiness check failed", "check", c.Name(), "error", err)
			}
			mu.Lock()
			results[c.Name()] = status
			mu.Unlock()
		})
	}
	wg.Wait()

	code, status := http.StatusOK, "ready"
	for _, s := range results {
		if s != "ok" {
			code, status = http.StatusServiceUnavailable, "not_ready"
			break
		}
	}
	write(w, code, response{Status: status, Checks: results})
}

// write sends v as JSON; probes must never be cached.
func write(w http.ResponseWriter, code int, v response) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
