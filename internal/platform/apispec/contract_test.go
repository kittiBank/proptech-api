package apispec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContract_ValidateResponse(t *testing.T) {
	s, err := Load(t.Context())
	require.NoError(t, err)
	c := s.NewContract()
	meta := `"meta":{"requestId":"req_1","mock":false}`

	assert.NoError(t, c.ValidateResponse("GET", "/v1/auth/me", 200, []byte(`{"success":true,"data":null,"error":null,`+meta+`}`)))
	assert.NoError(t, c.ValidateResponse("GET", "/v1/auth/me", 200, []byte(`{"success":true,"data":{"id":"u","firstName":"a","lastName":"b","email":"e","emailVerified":true,"onboarded":false},"error":null,`+meta+`}`)))
	assert.Error(t, c.ValidateResponse("GET", "/v1/auth/me", 200, []byte(`{"success":true,"data":{"id":"u"},"error":null,`+meta+`}`)), "missing required fields")
	assert.Error(t, c.ValidateResponse("GET", "/v1/auth/me", 418, []byte(`{}`)), "undocumented status")
	assert.Error(t, c.ValidateResponse("GET", "/v1/nope", 200, []byte(`{}`)), "unknown path")
	assert.NoError(t, c.ValidateResponse("GET", "/healthz", 200, []byte(`{"status":"ok"}`)))
}
