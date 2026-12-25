package notification

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
)

type fakeRepo struct{ rows map[uuid.UUID]map[key]bool }

func (f *fakeRepo) Overrides(_ context.Context, u uuid.UUID) ([]Preference, error) {
	var out []Preference
	for k, on := range f.rows[u] {
		out = append(out, Preference{UserID: u, Topic: k.topic, Channel: k.channel, Enabled: on})
	}
	return out, nil
}

func (f *fakeRepo) SetOverride(_ context.Context, p Preference) error {
	if f.rows[p.UserID] == nil {
		f.rows[p.UserID] = map[key]bool{}
	}
	f.rows[p.UserID][key{p.Topic, p.Channel}] = p.Enabled
	return nil
}

func (f *fakeRepo) ClearOverride(_ context.Context, u uuid.UUID, t Topic, c Channel) error {
	delete(f.rows[u], key{t, c})
	return nil
}

func (f *fakeRepo) DeleteUser(_ context.Context, u uuid.UUID) error {
	delete(f.rows, u)
	return nil
}

func defaults() Matrix {
	return Matrix{
		TopicSavedSearch:   {Email: true, Line: true, Web: true},
		TopicPriceDrop:     {Email: true, Line: true, Web: true},
		TopicMessage:       {Email: true, Web: true},
		TopicListingClosed: {Web: true},
		TopicNewProject:    {Web: true},
	}
}

func TestService_preferences(t *testing.T) {
	repo := &fakeRepo{rows: map[uuid.UUID]map[key]bool{}}
	s := NewService(repo, defaults())
	ctx, u := t.Context(), ids.New()

	m, err := s.Preferences(ctx, u)
	require.NoError(t, err)
	assert.Equal(t, defaults(), m)

	require.NoError(t, s.Update(ctx, u, Matrix{TopicMessage: {Email: false, Line: true, Web: true}}))
	assert.Equal(t, map[key]bool{{TopicMessage, ChannelEmail}: false, {TopicMessage, ChannelLine}: true}, repo.rows[u],
		"only what differs from the defaults is stored")
	m, err = s.Preferences(ctx, u)
	require.NoError(t, err)
	want := defaults()
	want[TopicMessage] = Channels{Line: true, Web: true}
	assert.Equal(t, want, m, "other topics unchanged")
	assert.True(t, defaults()[TopicMessage].Email)

	require.NoError(t, s.Update(ctx, u, Matrix{TopicMessage: defaults()[TopicMessage]}))
	assert.Empty(t, repo.rows[u], "back to the defaults")

	data, err := s.ExportUserData(ctx, u)
	require.NoError(t, err)
	assert.Equal(t, defaults(), data)
	require.NoError(t, s.Update(ctx, u, Matrix{TopicNewProject: {}}))
	require.NoError(t, s.EraseUserData(ctx, u))
	assert.Empty(t, repo.rows)
}

func TestService_Update_unknownTopic(t *testing.T) {
	s := NewService(&fakeRepo{rows: map[uuid.UUID]map[key]bool{}}, defaults())
	err := s.Update(t.Context(), ids.New(), Matrix{"spam": {Email: true}})
	ae, ok := apperr.As(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusUnprocessableEntity, ae.Status)
	assert.Contains(t, ae.Fields, "notifications.spam")
}
