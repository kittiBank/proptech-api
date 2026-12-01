package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
)

type item struct {
	ID string `json:"id"`
}

// newRequest returns a request carrying a request id and a mock tracker, like the middleware chain sets up.
func newRequest() *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/v1/x", nil)
	ctx := WithRequestID(r.Context(), "req_test")
	ctx = integrations.WithMockTracking(ctx)
	return r.WithContext(ctx)
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body
}

func TestOK(t *testing.T) {
	rec := httptest.NewRecorder()
	OK(rec, newRequest(), item{ID: "01J"})

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"success":true,"data":{"id":"01J"},"error":null,
		"meta":{"requestId":"req_test","mock":false}}`, rec.Body.String())
	assert.Empty(t, rec.Header().Get("X-Mock"))
}

func TestOK_nilDataForDelete(t *testing.T) {
	rec := httptest.NewRecorder()
	OK(rec, newRequest(), nil)

	body := decode(t, rec)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, body, "data")
	assert.Nil(t, body["data"])
}

func TestCreatedAccepted(t *testing.T) {
	rec := httptest.NewRecorder()
	Created(rec, newRequest(), item{ID: "a"})
	assert.Equal(t, http.StatusCreated, rec.Code)

	rec = httptest.NewRecorder()
	Accepted(rec, newRequest(), map[string]string{"jobId": "j1"})
	assert.Equal(t, http.StatusAccepted, rec.Code)
	assert.Equal(t, "j1", decode(t, rec)["data"].(map[string]any)["jobId"])
}

func TestMockFlag(t *testing.T) {
	r := newRequest()
	integrations.MarkMock(r.Context())

	rec := httptest.NewRecorder()
	OK(rec, r, item{ID: "a"})

	assert.Equal(t, true, decode(t, rec)["meta"].(map[string]any)["mock"])
	assert.Equal(t, "true", rec.Header().Get("X-Mock"))
}

func TestList_page(t *testing.T) {
	rec := httptest.NewRecorder()
	List(rec, newRequest(), []item{{ID: "a"}}, NewPagePagination(PageQuery{Page: 2, PageSize: 40}, 286))

	assert.JSONEq(t, `{"success":true,"data":[{"id":"a"}],"error":null,
		"meta":{"requestId":"req_test","mock":false,
		"pagination":{"page":2,"pageSize":40,"total":286,"totalPages":8}}}`, rec.Body.String())
}

func TestList_cursorAndEmpty(t *testing.T) {
	rec := httptest.NewRecorder()
	var none []item
	List(rec, newRequest(), none, CursorPagination{NextCursor: nil, Limit: 30})

	assert.JSONEq(t, `{"success":true,"data":[],"error":null,
		"meta":{"requestId":"req_test","mock":false,
		"pagination":{"nextCursor":null,"limit":30}}}`, rec.Body.String(), "nil slice encodes as []")
}

func TestError_appError(t *testing.T) {
	rec := httptest.NewRecorder()
	err := fmt.Errorf("create viewing: %w", apperr.Validation(map[string]string{"price": "ราคาต้องมากกว่า 0"}))
	Error(rec, newRequest(), err)

	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.JSONEq(t, `{"success":false,"data":null,
		"error":{"code":"validation_failed","message":"กรอกข้อมูลไม่ครบ","fields":{"price":"ราคาต้องมากกว่า 0"}},
		"meta":{"requestId":"req_test","mock":false}}`, rec.Body.String())
}

func TestError_unknownIsInternalAndLogged(t *testing.T) {
	var logs bytes.Buffer
	r := newRequest()
	r = r.WithContext(logger.WithLogger(r.Context(), slog.New(slog.NewJSONHandler(&logs, nil))))

	rec := httptest.NewRecorder()
	Error(rec, r, errors.New("pq: password authentication failed for user proptech"))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	body := decode(t, rec)
	assert.Equal(t, "internal", body["error"].(map[string]any)["code"])
	assert.NotContains(t, rec.Body.String(), "password", "internal details never reach the client")
	assert.Contains(t, logs.String(), "password authentication failed", "but they are logged")
}

func TestError_clientErrorNotLoggedAsError(t *testing.T) {
	var logs bytes.Buffer
	r := newRequest()
	r = r.WithContext(logger.WithLogger(r.Context(), slog.New(slog.NewJSONHandler(&logs, nil))))

	Error(httptest.NewRecorder(), r, apperr.NotFound("listing"))
	assert.Empty(t, logs.String(), "4xx is logged once by the access log, not here")
}

func TestError_notImplementedNotLoggedAsError(t *testing.T) {
	var logs bytes.Buffer
	r := newRequest()
	r = r.WithContext(logger.WithLogger(r.Context(), slog.New(slog.NewJSONHandler(&logs, nil))))

	rec := httptest.NewRecorder()
	Error(rec, r, apperr.NotImplemented())
	assert.Equal(t, http.StatusNotImplemented, rec.Code)
	assert.Empty(t, logs.String(), "501 is an expected answer while the API is being built")
}

func TestNotFoundAndMethodNotAllowedHandlers(t *testing.T) {
	rec := httptest.NewRecorder()
	NotFound(rec, newRequest())
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", decode(t, rec)["error"].(map[string]any)["code"])

	rec = httptest.NewRecorder()
	MethodNotAllowed(rec, newRequest())
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Equal(t, "method_not_allowed", decode(t, rec)["error"].(map[string]any)["code"])
}
