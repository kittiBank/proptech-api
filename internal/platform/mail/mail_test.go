package mail

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var at = time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)

func validConfig() Config {
	return Config{Host: "localhost", Port: 1025, From: "PropertyHub <no-reply@propertyhub.local>", TLS: TLSNone, Timeout: time.Second}
}

func TestBuild_multipartWithThaiSubject(t *testing.T) {
	raw, err := build(Address{Name: "PropertyHub", Address: "no-reply@propertyhub.local"}, Message{
		To:      "buyer@example.com",
		Subject: "ยืนยันอีเมลของคุณ",
		Text:    "กดลิงก์เพื่อยืนยัน",
		HTML:    "<p>กดลิงก์เพื่อยืนยัน</p>",
	}, at, "<id-1@propertyhub.local>")
	require.NoError(t, err)

	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	require.NoError(t, err)
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	require.NoError(t, err)
	assert.Equal(t, "ยืนยันอีเมลของคุณ", subject)
	assert.Equal(t, "<buyer@example.com>", msg.Header.Get("To"))
	assert.Contains(t, msg.Header.Get("From"), "no-reply@propertyhub.local")
	assert.Equal(t, "<id-1@propertyhub.local>", msg.Header.Get("Message-Id"))
	assert.Equal(t, "1.0", msg.Header.Get("Mime-Version"))
	date, err := msg.Header.Date()
	require.NoError(t, err)
	assert.True(t, date.Equal(at))

	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	require.NoError(t, err)
	assert.Equal(t, "multipart/alternative", mt)
	mr := multipart.NewReader(msg.Body, params["boundary"])

	var types, bodies []string
	for {
		p, err := mr.NextPart() // decodes quoted-printable
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		b, err := io.ReadAll(p)
		require.NoError(t, err)
		types = append(types, p.Header.Get("Content-Type"))
		bodies = append(bodies, string(b))
	}
	assert.Equal(t, []string{"text/plain; charset=UTF-8", "text/html; charset=UTF-8"}, types, "plain first, HTML preferred")
	assert.Equal(t, []string{"กดลิงก์เพื่อยืนยัน", "<p>กดลิงก์เพื่อยืนยัน</p>"}, bodies)
}

func TestBuild_textOnly(t *testing.T) {
	raw, err := build(Address{Address: "a@b.co"}, Message{To: "c@d.co", Subject: "Hi", Text: "hello"}, at, "<x@b.co>")
	require.NoError(t, err)
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	require.NoError(t, err)
	assert.Equal(t, "text/plain; charset=UTF-8", msg.Header.Get("Content-Type"))
}

func TestMessage_validate(t *testing.T) {
	for name, m := range map[string]Message{
		"no recipient":        {Subject: "s", Text: "t"},
		"bad recipient":       {To: "not-an-email", Subject: "s", Text: "t"},
		"recipient injection": {To: "a@b.co\r\nBcc: evil@x.co", Subject: "s", Text: "t"},
		"subject injection":   {To: "a@b.co", Subject: "hi\r\nBcc: evil@x.co", Text: "t"},
		"no body":             {To: "a@b.co", Subject: "s"},
		"no subject":          {To: "a@b.co", Text: "t"},
		"display name":        {To: "Eve <a@b.co>", Subject: "s", Text: "t"},
	} {
		t.Run(name, func(t *testing.T) {
			err := m.validate()
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "a@b.co", "no email addresses in errors (they reach logs)")
		})
	}
}

func TestNew_validatesConfig(t *testing.T) {
	_, err := New(validConfig(), nil)
	require.NoError(t, err)

	for name, mutate := range map[string]func(*Config){
		"no host":       func(c *Config) { c.Host = "" },
		"bad port":      func(c *Config) { c.Port = 0 },
		"bad from":      func(c *Config) { c.From = "nope" },
		"bad tls":       func(c *Config) { c.TLS = "ssl" },
		"no timeout":    func(c *Config) { c.Timeout = 0 },
		"user, no pass": func(c *Config) { c.Username = "u" },
	} {
		t.Run(name, func(t *testing.T) {
			c := validConfig()
			mutate(&c)
			_, err := New(c, nil)
			assert.Error(t, err)
		})
	}
}

func TestNew_passwordNeverInErrors(t *testing.T) {
	c := validConfig()
	c.Password = "hunter2-secret"
	c.TLS = "bad"
	_, err := New(c, nil)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2-secret")
}

func TestMask(t *testing.T) {
	assert.Equal(t, "bu***@example.com", Mask("buyer@example.com"))
	assert.Equal(t, "a***@x.co", Mask("a@x.co"))
	assert.Equal(t, "***", Mask("garbage"))
}

func TestBuild_longLinesAreWrapped(t *testing.T) {
	long := strings.Repeat("ก", 400)
	raw, err := build(Address{Address: "a@b.co"}, Message{To: "c@d.co", Subject: "s", Text: long}, at, "<x@b.co>")
	require.NoError(t, err)
	for _, line := range strings.Split(string(raw), "\r\n") {
		assert.LessOrEqual(t, len(line), 998, "SMTP line limit")
	}
}
