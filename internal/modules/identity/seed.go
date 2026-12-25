package identity

import (
	"context"
	"fmt"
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

// Seeder creates the demo account with Google linked. Re-running keeps its id and resets it to the FE values.
func Seeder(g *gorm.DB, hasher Hasher) seed.Seeder {
	return seed.Seeder{Name: "identity", Run: func(ctx context.Context, _ seed.Fixtures) error {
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
		return nil
	}}
}
