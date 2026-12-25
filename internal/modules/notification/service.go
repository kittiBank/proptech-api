// Package notification owns what users are notified about and how. BE-12 adds the preferences
// (saved through PATCH /me/profile); the notifications themselves come in BE-27.
package notification

import (
	"context"
	"maps"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/platform/apperr"
)

// Channels says which channels are on for a topic.
type Channels struct {
	Email bool `json:"email"`
	Line  bool `json:"line"`
	Web   bool `json:"web"`
}

// Matrix is the FE NotificationMatrix.
type Matrix map[Topic]Channels

type key struct {
	topic   Topic
	channel Channel
}

// Repo is what the service needs from the tables (Repository in production).
type Repo interface {
	Overrides(ctx context.Context, userID uuid.UUID) ([]Preference, error)
	SetOverride(ctx context.Context, p Preference) error
	ClearOverride(ctx context.Context, userID uuid.UUID, t Topic, c Channel) error
	DeleteUser(ctx context.Context, userID uuid.UUID) error
}

// Service is the notification business logic.
type Service struct {
	repo     Repo
	defaults Matrix
}

// NewService wires the service; defaults has every topic (config.Notification).
func NewService(repo Repo, defaults Matrix) *Service { return &Service{repo: repo, defaults: defaults} }

// Preferences returns every topic: the defaults with the user's own switches on top.
func (s *Service) Preferences(ctx context.Context, userID uuid.UUID) (Matrix, error) {
	rows, err := s.repo.Overrides(ctx, userID)
	if err != nil {
		return nil, err
	}
	m := maps.Clone(s.defaults)
	for _, p := range rows {
		c, ok := m[p.Topic]
		if !ok {
			continue
		}
		switch p.Channel {
		case ChannelEmail:
			c.Email = p.Enabled
		case ChannelLine:
			c.Line = p.Enabled
		case ChannelWeb:
			c.Web = p.Enabled
		}
		m[p.Topic] = c
	}
	return m, nil
}

// Update saves the topics in patch and leaves the others alone. Only switches that differ from the
// defaults are stored, so a changed default reaches everyone who never touched that switch.
// Call it in a transaction.
func (s *Service) Update(ctx context.Context, userID uuid.UUID, patch Matrix) error {
	fields := map[string]string{}
	for t := range patch {
		if _, ok := s.defaults[t]; !ok {
			fields["notifications."+string(t)] = "ไม่รู้จักหัวข้อการแจ้งเตือนนี้"
		}
	}
	if len(fields) > 0 {
		return apperr.Validation(fields)
	}
	for t, want := range patch {
		def := s.defaults[t]
		for _, x := range []struct {
			c         Channel
			want, def bool
		}{{ChannelEmail, want.Email, def.Email}, {ChannelLine, want.Line, def.Line}, {ChannelWeb, want.Web, def.Web}} {
			var err error
			if x.want == x.def {
				err = s.repo.ClearOverride(ctx, userID, t, x.c)
			} else {
				err = s.repo.SetOverride(ctx, Preference{UserID: userID, Topic: t, Channel: x.c, Enabled: x.want})
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// DataName is this module's file name in a PDPA export (identity.DataOwner).
func (s *Service) DataName() string { return "notification_preferences" }

// ExportUserData returns the user's settings for a PDPA export.
func (s *Service) ExportUserData(ctx context.Context, userID uuid.UUID) (any, error) {
	return s.Preferences(ctx, userID)
}

// EraseUserData deletes the user's settings when a closed account is anonymised.
func (s *Service) EraseUserData(ctx context.Context, userID uuid.UUID) error {
	return s.repo.DeleteUser(ctx, userID)
}
