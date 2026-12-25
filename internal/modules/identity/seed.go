package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/seed"
)

// demoAccount mirrors the FE mock's signed-in user (proptech-web src/mocks/session.ts demoUser,
// constants.ts DEMO_ACCOUNT), so the same login works against the live API.
var demoAccount = struct{ feID, email, password, first, last, phone string }{
	"u-1", "somying@example.com", "Password1", "สมหญิง", "ใจดี", "0812345678",
}

// demoGoogleID is this account's test user in the Google mock (oauth/mock/fixtures/google.json); the
// FE demo user has Google linked too.
const demoGoogleID = "100000000000000000002"

// Seeder creates the demo account with Google linked, and the people who post the sample listings. Re-running keeps its id and resets it to the FE values.
func Seeder(g *gorm.DB, hasher Hasher) seed.Seeder {
	return seed.Seeder{Name: "identity", Run: func(ctx context.Context, fx seed.Fixtures) error {
		hash, err := hasher.Hash(demoAccount.password)
		if err != nil {
			return err
		}
		at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		seeker := AccountSeeker
		u := User{
			ID: ids.Seed("user", demoAccount.feID), Email: demoAccount.email, EmailVerifiedAt: &at,
			PasswordHash: &hash, PasswordChangedAt: &at, FirstName: demoAccount.first, LastName: demoAccount.last,
			// Not verified yet, like the FE mock (src/mocks/account.ts).
			Phone:    &demoAccount.phone,
			Language: "th", AccountType: &seeker, OnboardedAt: &at, Status: StatusActive, JoinedVia: JoinedEmail,
			CreatedAt: at, UpdatedAt: at,
		}
		if err := seed.Upsert(db.Conn(ctx, g), []User{u}); err != nil {
			return fmt.Errorf("seed users: %w", err)
		}
		// Using the site may have linked Google differently under another row id.
		if err := db.Conn(ctx, g).Where("provider = ? AND (user_id = ? OR provider_user_id = ?)", oauth.Google, u.ID, demoGoogleID).
			Delete(&OAuthAccount{}).Error; err != nil {
			return fmt.Errorf("seed oauth accounts: %w", err)
		}
		if err := seed.Upsert(db.Conn(ctx, g), []OAuthAccount{{
			ID: ids.Seed("oauth_account", demoAccount.feID), UserID: u.ID, Provider: oauth.Google,
			ProviderUserID: demoGoogleID, Email: &demoAccount.email, CreatedAt: at, UpdatedAt: at,
		}}); err != nil {
			return fmt.Errorf("seed oauth accounts: %w", err)
		}
		return seedPosters(db.Conn(ctx, g), fx)
	}}
}

type fxPoster struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Phone         string `json:"phone"`
	LineID        string `json:"lineId"`
	MemberSince   string `json:"memberSince"`
	PhoneVerified bool   `json:"phoneVerified"`
	ProfileSlug   string `json:"profileSlug"`
}

type fxAgent struct {
	Slug            string   `json:"slug"`
	Company         *string  `json:"company"`
	TeamSize        *int     `json:"teamSize"`
	About           string   `json:"about"`
	YearsExperience int      `json:"yearsExperience"`
	Languages       []string `json:"languages"`
	WorkingHours    string   `json:"workingHours"`
	ResponseMinutes int      `json:"responseMinutes"`
}

// seedPosters creates the listings' owners and agents. They have no password, so nobody can sign in as them.
func seedPosters(g *gorm.DB, fx seed.Fixtures) error {
	var listings []struct {
		Poster fxPoster `json:"poster"`
	}
	var agents []fxAgent
	if err := errors.Join(fx.Load("listings", &listings), fx.Load("agents", &agents)); err != nil {
		return err
	}
	bySlug := map[string]fxAgent{}
	for _, a := range agents {
		bySlug[a.Slug] = a
	}
	seen := map[string]bool{demoAccount.feID: true}
	var users []User
	var profiles []AgentProfile
	for _, l := range listings {
		p := l.Poster
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		since, err := time.Parse(time.DateOnly, p.MemberSince)
		if err != nil {
			return fmt.Errorf("seed poster %s: %w", p.ID, err)
		}
		first, last, _ := strings.Cut(p.Name, " ")
		phone := strings.ReplaceAll(p.Phone, "-", "")
		kind := AccountOwner
		if p.Kind == "agent" {
			kind = AccountAgent
		}
		u := User{
			ID: ids.Seed("user", p.ID), Email: "poster-" + p.ID + "@example.com", EmailVerifiedAt: &since, FirstName: first, LastName: last,
			Phone: &phone, Language: "th", AccountType: &kind, OnboardedAt: &since, Status: StatusActive, JoinedVia: JoinedEmail,
			CreatedAt: since, UpdatedAt: since,
		}
		if p.PhoneVerified {
			u.PhoneVerifiedAt = &since
		}
		if p.LineID != "" {
			u.LineID = &p.LineID
		}
		users = append(users, u)
		if a, ok := bySlug[p.ProfileSlug]; ok {
			profiles = append(profiles, AgentProfile{
				ID: ids.Seed("agent_profile", a.Slug), UserID: u.ID, Slug: a.Slug, Company: a.Company, TeamSize: a.TeamSize, About: a.About,
				YearsExperience: a.YearsExperience, Languages: a.Languages, WorkingHours: a.WorkingHours, ResponseMinutes: a.ResponseMinutes,
				CreatedAt: since, UpdatedAt: since,
			})
		}
	}
	if err := seed.Upsert(g, users); err != nil {
		return fmt.Errorf("seed posters: %w", err)
	}
	if err := seed.Upsert(g, profiles); err != nil {
		return fmt.Errorf("seed agent profiles: %w", err)
	}
	return nil
}
