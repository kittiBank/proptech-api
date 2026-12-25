package identity

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPosters(t *testing.T) {
	repo := newFakeRepo()
	svc := &Service{repo: repo}
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	phone, line := "0812345678", "somying"
	add := func(status UserStatus, deleted *time.Time, slug string) uuid.UUID {
		id := uuid.New()
		repo.users[id] = &User{
			ID: id, FirstName: "สมหญิง", Phone: &phone, PhoneVerifiedAt: &at, LineID: &line, Status: status, DeletedAt: deleted, CreatedAt: at,
		}
		repo.agents = append(repo.agents, AgentProfile{UserID: id, Slug: slug})
		return id
	}
	open := add(StatusActive, nil, "open")
	closed := add(StatusActive, &at, "closed")

	ps, err := svc.Posters(t.Context(), []uuid.UUID{open, closed, uuid.New()})
	require.NoError(t, err)
	require.Len(t, ps, 2)
	assert.Equal(t, "สมหญิง", ps[open].Name, "no space for a missing last name")
	assert.Equal(t, phone, ps[open].Phone)
	assert.True(t, ps[open].PhoneVerified)
	assert.Equal(t, "open", ps[open].Agent.Slug)
	assert.Empty(t, ps[closed].Phone+ps[closed].LineID, "no contact details of a closed account")
	assert.Nil(t, ps[closed].Agent)

	a, err := svc.AgentBySlug(t.Context(), "open")
	require.NoError(t, err)
	assert.Equal(t, open, a.ID)
	for _, slug := range []string{"closed", "nobody"} {
		a, err = svc.AgentBySlug(t.Context(), slug)
		require.NoError(t, err)
		assert.Nil(t, a, slug)
	}
}
