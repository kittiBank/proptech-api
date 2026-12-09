//go:build integration

package mail_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/mail"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

func TestSMTP_sendsToMailpit(t *testing.T) {
	mp := testinfra.StartMailpit(t)
	s, err := mail.New(mail.Config{
		Host: mp.Host, Port: mp.SMTPPort, TLS: mail.TLSNone, Timeout: 5 * time.Second,
		From: "PropertyHub <no-reply@propertyhub.local>",
	}, nil)
	require.NoError(t, err)

	require.NoError(t, s.Send(t.Context(), mail.Message{
		To: "buyer@example.com", Subject: "ยืนยันอีเมลของคุณ",
		Text: "กดลิงก์เพื่อยืนยัน", HTML: "<p>กดลิงก์เพื่อยืนยัน</p>",
	}))

	var list struct {
		Messages []struct {
			ID      string `json:"ID"`
			Subject string `json:"Subject"`
			To      []struct {
				Address string `json:"Address"`
			} `json:"To"`
			From struct {
				Address string `json:"Address"`
			} `json:"From"`
		} `json:"messages"`
	}
	getJSON(t, mp.APIURL+"/api/v1/messages", &list)
	require.Len(t, list.Messages, 1)
	m := list.Messages[0]
	assert.Equal(t, "ยืนยันอีเมลของคุณ", m.Subject)
	assert.Equal(t, "buyer@example.com", m.To[0].Address)
	assert.Equal(t, "no-reply@propertyhub.local", m.From.Address)

	var full struct {
		Text string `json:"Text"`
		HTML string `json:"HTML"`
	}
	getJSON(t, mp.APIURL+"/api/v1/message/"+m.ID, &full)
	assert.Contains(t, full.Text, "กดลิงก์เพื่อยืนยัน")
	assert.Contains(t, full.HTML, "<p>กดลิงก์เพื่อยืนยัน</p>")
}

func TestSMTP_unreachableServerFailsWithinTimeout(t *testing.T) {
	s, err := mail.New(mail.Config{
		Host: "127.0.0.1", Port: 1, TLS: mail.TLSNone, Timeout: time.Second, From: "a@b.co",
	}, nil)
	require.NoError(t, err)
	start := time.Now()
	err = s.Send(t.Context(), mail.Message{To: "c@d.co", Subject: "s", Text: "t"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "c@d.co")
	assert.Less(t, time.Since(start), 3*time.Second)
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.NewDecoder(resp.Body).Decode(v))
}
