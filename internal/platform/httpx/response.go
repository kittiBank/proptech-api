// Package httpx writes every API response in the standard envelope (API_SPEC.md §1)
// and reads requests (JSON bodies, validation, pagination).
package httpx

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
)

// Envelope is the body of every API response.
type Envelope struct {
	Success bool       `json:"success"`
	Data    any        `json:"data"`
	Error   *ErrorBody `json:"error"`
	Meta    Meta       `json:"meta"`
}

// ErrorBody is the envelope's error.
type ErrorBody struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// Meta is the envelope's meta.
type Meta struct {
	RequestID  string     `json:"requestId"`
	Mock       bool       `json:"mock"`
	Pagination Pagination `json:"pagination,omitempty"`
	// Extra holds one endpoint's own keys next to the standard ones (API_SPEC §1), e.g. counts.
	Extra map[string]any `json:"-"`
}

// MarshalJSON adds Extra to the standard fields.
func (m Meta) MarshalJSON() ([]byte, error) {
	out := map[string]any{}
	maps.Copy(out, m.Extra)
	out["requestId"], out["mock"] = m.RequestID, m.Mock
	if m.Pagination != nil {
		out["pagination"] = m.Pagination
	}
	return json.Marshal(out)
}

type requestIDKey struct{}

// WithRequestID returns a ctx carrying the request id (set by middleware.RequestID).
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the request id in ctx, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// OK writes 200 with data. Use nil data for DELETE (API_SPEC §1: 200 with data null, never 204).
func OK(w http.ResponseWriter, r *http.Request, data any) {
	write(w, r, http.StatusOK, Envelope{Success: true, Data: data})
}

// Created writes 201 with the created object.
func Created(w http.ResponseWriter, r *http.Request, data any) {
	write(w, r, http.StatusCreated, Envelope{Success: true, Data: data})
}

// Accepted writes 202 for async work, e.g. {"jobId": "…"}.
func Accepted(w http.ResponseWriter, r *http.Request, data any) {
	write(w, r, http.StatusAccepted, Envelope{Success: true, Data: data})
}

// List writes 200 with items and meta.pagination. A nil slice is sent as [].
func List[T any](w http.ResponseWriter, r *http.Request, items []T, p Pagination) {
	ListWithMeta(w, r, items, p, nil)
}

// ListWithMeta is List with the endpoint's own meta keys, e.g. {"counts": …}.
func ListWithMeta[T any](w http.ResponseWriter, r *http.Request, items []T, p Pagination, extra map[string]any) {
	if items == nil {
		items = []T{}
	}
	env := Envelope{Success: true, Data: items}
	env.Meta.Pagination, env.Meta.Extra = p, extra
	write(w, r, http.StatusOK, env)
}

// Error writes err as an error envelope. An *apperr.Error in the chain decides status and code;
// anything else becomes 500 internal. 5xx (except 501) are logged with the cause; details never reach the client.
func Error(w http.ResponseWriter, r *http.Request, err error) {
	ErrorWithData(w, r, err, nil)
}

// ErrorWithData is Error that still sends data, for a page that shows what is gone (410 closed listing).
func ErrorWithData(w http.ResponseWriter, r *http.Request, err error, data any) {
	ae, ok := apperr.As(err)
	if !ok {
		ae = apperr.Internal(err)
	}
	if ae.Status >= http.StatusInternalServerError && ae.Status != http.StatusNotImplemented {
		logger.From(r.Context()).ErrorContext(r.Context(), "request failed", "code", ae.Code, "error", err)
	}
	write(w, r, ae.Status, Envelope{
		Data:  data,
		Error: &ErrorBody{Code: ae.Code, Message: ae.Message, Fields: ae.Fields},
	})
}

// NotFound is the router's handler for unknown routes.
func NotFound(w http.ResponseWriter, r *http.Request) {
	Error(w, r, apperr.NotFound("route "+r.URL.Path))
}

// MethodNotAllowed is the router's handler for a known route with the wrong method.
func MethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	Error(w, r, apperr.MethodNotAllowed())
}

// write fills meta from the request context and sends the envelope.
func write(w http.ResponseWriter, r *http.Request, status int, env Envelope) {
	ctx := r.Context()
	env.Meta.RequestID = RequestID(ctx)
	env.Meta.Mock = integrations.UsedMock(ctx)

	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	if env.Meta.Mock {
		h.Set("X-Mock", "true")
	}
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(env); err != nil {
		logger.From(ctx).WarnContext(ctx, "write response", "error", err)
	}
}
