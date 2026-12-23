package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/apperr"
)

type address struct {
	City string `json:"city" validate:"required"`
}

type createReq struct {
	Title    string    `json:"title" validate:"required,max=10"`
	Price    int64     `json:"price" validate:"gt=0"`
	Email    string    `json:"email" validate:"omitempty,email"`
	Mode     string    `json:"mode" validate:"omitempty,oneof=buy rent"`
	Address  address   `json:"address"`
	Photos   []address `json:"photos" validate:"dive"`
	Internal string    `json:"-"`
}

func post(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/v1/x", strings.NewReader(body))
}

func requireAppErr(t *testing.T, err error, status int, code string) *apperr.Error {
	t.Helper()
	ae, ok := apperr.As(err)
	require.True(t, ok, "want *apperr.Error, got %v", err)
	assert.Equal(t, status, ae.Status)
	assert.Equal(t, code, ae.Code)
	return ae
}

func TestDecode_ok(t *testing.T) {
	var req createReq
	err := Decode(post(`{"title":"Condo","price":5,"address":{"city":"BKK"},"unknown":"ignored"}`), &req)
	require.NoError(t, err)
	assert.Equal(t, "Condo", req.Title)
	assert.Equal(t, "BKK", req.Address.City)
}

func TestDecode_validationFieldsUseJSONNames(t *testing.T) {
	var req createReq
	err := Decode(post(`{"title":"way too long title","price":0,"email":"nope","mode":"sell","address":{},"photos":[{"city":"x"},{}]}`), &req)

	ae := requireAppErr(t, err, http.StatusUnprocessableEntity, "validation_failed")
	assert.Equal(t, []string{"address.city", "email", "mode", "photos[1].city", "price", "title"}, sortedKeys(ae.Fields))
	for k, msg := range ae.Fields {
		assert.NotEmpty(t, msg, k)
	}
	assert.Equal(t, "ต้องไม่เกิน 10 ตัวอักษร", ae.Fields["title"])
	assert.Equal(t, "กรุณากรอกข้อมูล", ae.Fields["address.city"])
}

func TestDecode_badBodies(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"empty", ``, http.StatusBadRequest, "bad_request"},
		{"syntax", `{"title":`, http.StatusBadRequest, "bad_request"},
		{"not an object", `[1,2]`, http.StatusBadRequest, "bad_request"},
		{"trailing data", `{"title":"a","price":1,"address":{"city":"x"}} {}`, http.StatusBadRequest, "bad_request"},
		{"wrong type", `{"title":"a","price":"cheap","address":{"city":"x"}}`, http.StatusUnprocessableEntity, "validation_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req createReq
			_ = requireAppErr(t, Decode(post(tt.body), &req), tt.status, tt.code)
		})
	}
}

func TestDecode_wrongTypeNamesField(t *testing.T) {
	var req createReq
	ae := requireAppErr(t, Decode(post(`{"price":"cheap"}`), &req), http.StatusUnprocessableEntity, "validation_failed")
	assert.Contains(t, ae.Fields, "price")
}

func TestDecode_bodyTooLarge(t *testing.T) {
	r := post(`{"title":"` + strings.Repeat("a", 100) + `"}`)
	r.Body = http.MaxBytesReader(httptest.NewRecorder(), r.Body, 10)

	var req createReq
	_ = requireAppErr(t, Decode(r, &req), http.StatusRequestEntityTooLarge, "payload_too_large")
}

func TestValidate_query(t *testing.T) {
	type q struct {
		Mode string `json:"mode" validate:"required"`
	}
	ae := requireAppErr(t, Validate(q{}), http.StatusUnprocessableEntity, "validation_failed")
	assert.Contains(t, ae.Fields, "mode")
}

func TestDecodeOptional(t *testing.T) {
	type body struct {
		Code string `json:"code" validate:"max=3"`
	}
	for in, want := range map[string]string{"": "", `{}`: "", `{"code":"abc"}`: "abc"} {
		var b body
		require.NoError(t, DecodeOptional(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(in)), &b), in)
		assert.Equal(t, want, b.Code)
	}
	for _, in := range []string{`{`, `{"code":"abcd"}`, `{"code":1}`} {
		var b body
		assert.Error(t, DecodeOptional(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(in)), &b), in)
	}
}
