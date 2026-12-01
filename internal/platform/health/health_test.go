package health

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type body struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

func call(t *testing.T, h http.HandlerFunc) (*httptest.ResponseRecorder, body) {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var b body
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &b))
	return rec, b
}

func newHandler(timeout time.Duration, checks ...Checker) *Handler {
	return NewHandler(slog.New(slog.DiscardHandler), timeout, checks...)
}

func TestHandler_Live(t *testing.T) {
	failing := CheckFunc("postgres", func(context.Context) error { return errors.New("down") })
	rec, b := call(t, newHandler(time.Second, failing).Live)

	assert.Equal(t, http.StatusOK, rec.Code, "liveness never depends on dependencies")
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.Equal(t, "ok", b.Status)
}

func TestHandler_Ready_noChecks(t *testing.T) {
	rec, b := call(t, newHandler(time.Second).Ready)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "ready", b.Status)
	assert.Empty(t, b.Checks)
}

func TestHandler_Ready_allOK(t *testing.T) {
	ok := func(name string) Checker {
		return CheckFunc(name, func(context.Context) error { return nil })
	}
	rec, b := call(t, newHandler(time.Second, ok("postgres"), ok("redis")).Ready)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "ready", b.Status)
	assert.Equal(t, map[string]string{"postgres": "ok", "redis": "ok"}, b.Checks)
}

func TestHandler_Ready_oneFails(t *testing.T) {
	h := newHandler(time.Second,
		CheckFunc("postgres", func(context.Context) error { return nil }),
		CheckFunc("redis", func(context.Context) error { return errors.New("dial tcp 10.0.0.5:6379: refused") }),
	)
	rec, b := call(t, h.Ready)

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "not_ready", b.Status)
	assert.Equal(t, map[string]string{"postgres": "ok", "redis": "fail"}, b.Checks)
	assert.NotContains(t, rec.Body.String(), "10.0.0.5", "error details must not reach the client")
}

func TestHandler_Ready_timeout(t *testing.T) {
	slow := CheckFunc("minio", func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	start := time.Now()
	rec, b := call(t, newHandler(50*time.Millisecond, slow).Ready)

	assert.Less(t, time.Since(start), time.Second)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "fail", b.Checks["minio"])
}
