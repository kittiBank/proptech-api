package identity

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Poster is what the public may see of a user who posts listings.
type Poster struct {
	ID   uuid.UUID
	Name string
	// Phone and LineID are empty once the account is closed or blocked.
	Phone         string
	LineID        string
	PhoneVerified bool
	// IDVerified stays false until KYC exists (BE-25).
	IDVerified  bool
	MemberSince time.Time
	// Agent is set for agents with a public page.
	Agent *AgentProfile
}

// Posters returns the users by id. Unknown ids are left out.
func (s *Service) Posters(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]Poster, error) {
	out := make(map[uuid.UUID]Poster, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	users, err := s.repo.UsersByID(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	profiles, err := s.repo.AgentProfiles(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	agents := make(map[uuid.UUID]*AgentProfile, len(profiles))
	for i := range profiles {
		agents[profiles[i].UserID] = &profiles[i]
	}
	for i := range users {
		out[users[i].ID] = toPoster(&users[i], agents[users[i].ID])
	}
	return out, nil
}

// AgentBySlug returns the agent with this public page, or nil when there is none or the account is
// closed or blocked.
func (s *Service) AgentBySlug(ctx context.Context, slug string) (*Poster, error) {
	a, err := s.repo.AgentProfileBySlug(ctx, slug)
	if err != nil || a == nil {
		return nil, err
	}
	u, err := s.repo.FindByID(ctx, a.UserID)
	if err != nil || u == nil || !u.Active() {
		return nil, err
	}
	p := toPoster(u, a)
	return &p, nil
}

func toPoster(u *User, a *AgentProfile) Poster {
	p := Poster{ID: u.ID, Name: strings.TrimSpace(u.FirstName + " " + u.LastName), MemberSince: u.CreatedAt}
	if !u.Active() {
		return p
	}
	p.Agent, p.PhoneVerified = a, u.PhoneVerifiedAt != nil
	if u.Phone != nil {
		p.Phone = *u.Phone
	}
	if u.LineID != nil {
		p.LineID = *u.LineID
	}
	return p
}
