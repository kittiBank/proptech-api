package mq

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type viewingRequested struct {
	ViewingID string `json:"viewingId"`
}

func (viewingRequested) MessageType() string { return "viewing.requested" }

type badType struct{}

func (badType) MessageType() string { return "ViewingRequested" }

var (
	testID = uuid.MustParse("0193a1d2-7c4e-7000-8000-000000000001")
	testAt = time.Date(2026, 11, 27, 3, 15, 0, 123, time.FixedZone("ICT", 7*3600))
)

func TestNewMessage_leanBody(t *testing.T) {
	m, err := NewMessage(testID, testAt, viewingRequested{ViewingID: "v-1"})
	require.NoError(t, err)

	body, err := json.Marshal(m)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"id": "0193a1d2-7c4e-7000-8000-000000000001",
		"type": "viewing.requested",
		"occurredAt": "2026-11-26T20:15:00Z",
		"data": {"viewingId": "v-1"}
	}`, string(body), "UTC, no sub-second noise, 4 fields only")
}

func TestNewMessage_rejectsBadType(t *testing.T) {
	_, err := NewMessage(testID, testAt, badType{})
	assert.ErrorContains(t, err, `"ViewingRequested"`)
}

func TestValidType(t *testing.T) {
	for typ, want := range map[string]bool{
		"viewing.requested":   true,
		"photo.process":       true,
		"order.paid.v2":       true,
		"saved_search.digest": true,
		"outbox.cleanup":      true,
		"viewing":             false,
		"Viewing.requested":   false,
		"viewing..requested":  false,
		".viewing":            false,
		"viewing.requested.":  false,
		"viewing requested":   false,
		"":                    false,
	} {
		assert.Equal(t, want, ValidType(typ), typ)
	}
}

func TestMessage_Publishing(t *testing.T) {
	m, err := NewMessage(testID, testAt, viewingRequested{ViewingID: "v-1"})
	require.NoError(t, err)

	p, err := m.Publishing(amqp.Table{HeaderRequestID: "req_1"})
	require.NoError(t, err)
	assert.Equal(t, "application/json", p.ContentType)
	assert.Equal(t, amqp.Persistent, p.DeliveryMode)
	assert.Equal(t, testID.String(), p.MessageId)
	assert.Equal(t, "viewing.requested", p.Type)
	assert.Equal(t, m.OccurredAt, p.Timestamp)
	assert.Equal(t, "req_1", p.Headers[HeaderRequestID])

	back, err := ParseMessage(p.Body)
	require.NoError(t, err)
	assert.Equal(t, m.ID, back.ID)
	assert.Equal(t, m.Type, back.Type)
	assert.True(t, m.OccurredAt.Equal(back.OccurredAt))
	assert.JSONEq(t, string(m.Data), string(back.Data))
}

func TestParseMessage_invalid(t *testing.T) {
	for name, body := range map[string]string{
		"not json": `nope`,
		"no id":    `{"type":"a.b","occurredAt":"2026-01-01T00:00:00Z","data":{}}`,
		"bad type": `{"id":"0193a1d2-7c4e-7000-8000-000000000001","type":"x","occurredAt":"2026-01-01T00:00:00Z","data":{}}`,
		"no time":  `{"id":"0193a1d2-7c4e-7000-8000-000000000001","type":"a.b","data":{}}`,
		"no data":  `{"id":"0193a1d2-7c4e-7000-8000-000000000001","type":"a.b","occurredAt":"2026-01-01T00:00:00Z"}`,
	} {
		_, err := ParseMessage([]byte(body))
		assert.Error(t, err, name)
	}
}
