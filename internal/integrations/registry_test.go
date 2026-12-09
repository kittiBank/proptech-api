package integrations

import (
	"bytes"
	"log/slog"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func allMock() Modes {
	m := Modes{}
	for _, p := range Providers() {
		m[p] = ModeMock
	}
	return m
}

func TestProviders_matchAPISpec(t *testing.T) {
	assert.Equal(t, []Provider{
		Google, LINELogin, Payment, SMS, LINEMessaging, Geocoding, KYC, Vision, Calendar, Captcha,
	}, Providers())
}

func TestModes_Validate(t *testing.T) {
	require.NoError(t, allMock().Validate(false))

	t.Run("production refuses mocks", func(t *testing.T) {
		err := allMock().Validate(true)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "INTEGRATION_PAYMENT")
	})
	t.Run("live without an adapter", func(t *testing.T) {
		m := allMock()
		m[Payment] = ModeLive
		assert.ErrorContains(t, m.Validate(false), "INTEGRATION_PAYMENT=live")
	})
	t.Run("unknown mode", func(t *testing.T) {
		m := allMock()
		m[SMS] = "fake"
		assert.ErrorContains(t, m.Validate(false), "INTEGRATION_SMS")
	})
	t.Run("missing provider", func(t *testing.T) {
		m := allMock()
		delete(m, Captcha)
		assert.ErrorContains(t, m.Validate(false), "INTEGRATION_CAPTCHA")
	})
}

func TestModes_Log(t *testing.T) {
	var buf bytes.Buffer
	allMock().Log(slog.New(slog.NewTextHandler(&buf, nil)))
	out := buf.String()
	assert.Contains(t, out, "integrations")
	assert.Contains(t, out, "google=mock")
	assert.Contains(t, out, "captcha=mock")
	assert.Contains(t, out, "mock=10")
}

func TestEnvName(t *testing.T) {
	assert.Equal(t, "INTEGRATION_LINE_MESSAGING", LINEMessaging.EnvName())
}

type fakeProfile struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
}

func TestLoadFixture(t *testing.T) {
	fsys := fstest.MapFS{
		"fixtures/profile.json": {Data: []byte(`{"sub":"g-1","email":"test@gmail.com"}`)},
		"fixtures/extra.json":   {Data: []byte(`{"sub":"g-1","nope":1}`)},
		"fixtures/two.json":     {Data: []byte(`{"sub":"a"}{"sub":"b"}`)},
	}
	p, err := LoadFixture[fakeProfile](fsys, "profile")
	require.NoError(t, err)
	assert.Equal(t, fakeProfile{Sub: "g-1", Email: "test@gmail.com"}, p)

	_, err = LoadFixture[fakeProfile](fsys, "missing")
	assert.Error(t, err)
	_, err = LoadFixture[fakeProfile](fsys, "extra")
	assert.ErrorContains(t, err, "nope", "fixtures must match the struct exactly")
	_, err = LoadFixture[fakeProfile](fsys, "two")
	assert.Error(t, err)
	_, err = LoadFixture[fakeProfile](fsys, "../secrets")
	assert.Error(t, err)
}
