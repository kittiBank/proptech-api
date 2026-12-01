// Package apperr defines the errors services return. httpx.Error maps them to the response envelope.
package apperr

import (
	"errors"
	"net/http"
)

// Error is an error with an HTTP status, a stable code for the FE and a user-facing Thai message.
type Error struct {
	Status  int
	Code    string
	Message string
	// Fields holds per-field messages for validation_failed, keyed by JSON field name.
	Fields map[string]string
	// detail is for logs only (e.g. which resource was not found); never sent to the client.
	detail string
	err    error
}

// Error returns a log-friendly description; it is never sent to the client.
func (e *Error) Error() string {
	s := e.Code
	if e.detail != "" {
		s += " (" + e.detail + ")"
	}
	if e.err != nil {
		s += ": " + e.err.Error()
	}
	return s
}

// Unwrap returns the cause, so errors.Is/As see through an *Error.
func (e *Error) Unwrap() error { return e.err }

// New returns an Error with the given status, code and message.
func New(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// As returns the first *Error in err's chain.
func As(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// BadRequest is a malformed request (bad JSON, missing body). Empty message uses a default.
func BadRequest(message string) *Error {
	return New(http.StatusBadRequest, "bad_request", orDefault(message, "คำขอไม่ถูกต้อง"))
}

// Unauthenticated means the caller must log in.
func Unauthenticated() *Error {
	return New(http.StatusUnauthorized, "unauthenticated", "กรุณาเข้าสู่ระบบ")
}

// Forbidden denies an action. Use a specific code such as "kyc_required" or "quota_exceeded" when the FE reacts to it.
func Forbidden(code, message string) *Error {
	return New(http.StatusForbidden, orDefault(code, "forbidden"), orDefault(message, "ไม่มีสิทธิ์เข้าถึง"))
}

// NotFound reports a missing resource; the resource name goes to logs only.
func NotFound(resource string) *Error {
	e := New(http.StatusNotFound, "not_found", "ไม่พบข้อมูล")
	e.detail = resource
	return e
}

// MethodNotAllowed is returned when the route exists but not for this method.
func MethodNotAllowed() *Error {
	return New(http.StatusMethodNotAllowed, "method_not_allowed", "ไม่รองรับคำขอนี้")
}

// Conflict reports a state clash, e.g. Conflict("slot_taken", "เวลานี้มีคนจองแล้ว").
func Conflict(code, message string) *Error {
	return New(http.StatusConflict, orDefault(code, "conflict"), orDefault(message, "ข้อมูลขัดแย้งกับสถานะปัจจุบัน"))
}

// Gone reports a resource that existed but is no longer available.
func Gone(message string) *Error {
	return New(http.StatusGone, "gone", orDefault(message, "ข้อมูลนี้ไม่มีแล้ว"))
}

// PayloadTooLarge reports a request body over the size limit.
func PayloadTooLarge() *Error {
	return New(http.StatusRequestEntityTooLarge, "payload_too_large", "ข้อมูลที่ส่งมีขนาดใหญ่เกินไป")
}

// Validation reports invalid fields; keys are JSON field names, values Thai messages.
func Validation(fields map[string]string) *Error {
	e := New(http.StatusUnprocessableEntity, "validation_failed", "กรอกข้อมูลไม่ครบ")
	e.Fields = fields
	return e
}

// RateLimited reports too many requests.
func RateLimited() *Error {
	return New(http.StatusTooManyRequests, "rate_limited", "ส่งคำขอบ่อยเกินไป กรุณาลองใหม่ภายหลัง")
}

// Upstream reports a failed third-party call; provider and cause go to logs only.
func Upstream(provider string, cause error) *Error {
	e := New(http.StatusBadGateway, "upstream_failed", "บริการภายนอกขัดข้อง กรุณาลองใหม่")
	e.detail = provider
	e.err = cause
	return e
}

// Internal wraps an unexpected error as a 500; the cause goes to logs only.
func Internal(cause error) *Error {
	e := New(http.StatusInternalServerError, "internal", "เกิดข้อผิดพลาด กรุณาลองใหม่")
	e.err = cause
	return e
}

// InsufficientCredit reports a payment or promotion the seller's credit can't cover.
func InsufficientCredit() *Error {
	return New(http.StatusPaymentRequired, "insufficient_credit", "เครดิตไม่พอ กรุณาเติมเครดิต")
}

// NotImplemented answers operations that are in api/openapi.yaml but not built yet.
func NotImplemented() *Error {
	return New(http.StatusNotImplemented, "not_implemented", "ฟีเจอร์นี้ยังไม่พร้อมใช้งาน")
}
