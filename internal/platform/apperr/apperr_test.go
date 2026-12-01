package apperr

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConstructors(t *testing.T) {
	tests := []struct {
		name   string
		err    *Error
		status int
		code   string
	}{
		{"bad request", BadRequest(""), http.StatusBadRequest, "bad_request"},
		{"unauthenticated", Unauthenticated(), http.StatusUnauthorized, "unauthenticated"},
		{"forbidden", Forbidden("", ""), http.StatusForbidden, "forbidden"},
		{"kyc required", Forbidden("kyc_required", "ต้องยืนยันตัวตนก่อน"), http.StatusForbidden, "kyc_required"},
		{"not found", NotFound("listing"), http.StatusNotFound, "not_found"},
		{"method not allowed", MethodNotAllowed(), http.StatusMethodNotAllowed, "method_not_allowed"},
		{"conflict", Conflict("slot_taken", "เวลานี้มีคนจองแล้ว"), http.StatusConflict, "slot_taken"},
		{"gone", Gone(""), http.StatusGone, "gone"},
		{"payload too large", PayloadTooLarge(), http.StatusRequestEntityTooLarge, "payload_too_large"},
		{"validation", Validation(map[string]string{"price": "ราคาต้องมากกว่า 0"}), http.StatusUnprocessableEntity, "validation_failed"},
		{"rate limited", RateLimited(), http.StatusTooManyRequests, "rate_limited"},
		{"upstream", Upstream("payment", errors.New("timeout")), http.StatusBadGateway, "upstream_failed"},
		{"internal", Internal(errors.New("boom")), http.StatusInternalServerError, "internal"},
		{"not implemented", NotImplemented(), http.StatusNotImplemented, "not_implemented"},
		{"insufficient credit", InsufficientCredit(), http.StatusPaymentRequired, "insufficient_credit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.status, tt.err.Status)
			assert.Equal(t, tt.code, tt.err.Code)
			assert.NotEmpty(t, tt.err.Message, "every error has a user-facing message")
		})
	}
}

func TestDefaultsAndOverrides(t *testing.T) {
	assert.Equal(t, "เวลานี้มีคนจองแล้ว", Conflict("slot_taken", "เวลานี้มีคนจองแล้ว").Message)
	assert.Equal(t, "conflict", Conflict("", "").Code)
	assert.Equal(t, "ราคาไม่ถูกต้อง", BadRequest("ราคาไม่ถูกต้อง").Message)
	assert.Equal(t, map[string]string{"price": "x"}, Validation(map[string]string{"price": "x"}).Fields)
}

func TestWrapAndAs(t *testing.T) {
	cause := errors.New("dial tcp: refused")
	wrapped := fmt.Errorf("load listing: %w", Upstream("geocoding", cause))

	got, ok := As(wrapped)
	require.True(t, ok)
	assert.Equal(t, "upstream_failed", got.Code)
	assert.ErrorIs(t, wrapped, cause, "the cause stays reachable for logs")
	assert.Contains(t, got.Error(), "geocoding")

	_, ok = As(errors.New("plain"))
	assert.False(t, ok)
}

func TestNotFound_resourceInLogTextOnly(t *testing.T) {
	err := NotFound("listing")
	assert.Contains(t, err.Error(), "listing")
	assert.NotContains(t, err.Message, "listing", "client message stays generic Thai text")
}
