package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/db"
)

// ErrEmailTaken is returned by CreateUser when a live account already uses the email.
var ErrEmailTaken = errors.New("identity: email taken")

// ErrOAuthTaken is returned by CreateOAuthAccount when the provider account is linked already, or the
// user has another account of that provider.
var ErrOAuthTaken = errors.New("identity: oauth account taken")

// Repository reads and writes the identity tables. Every query goes through db.Conn, so it joins
// the service's transaction when there is one.
type Repository struct {
	db *gorm.DB
}

// NewRepository returns a Repository on g.
func NewRepository(g *gorm.DB) *Repository { return &Repository{db: g} }

// CreateUser inserts u; a duplicate live email returns ErrEmailTaken.
func (r *Repository) CreateUser(ctx context.Context, u *User) error {
	err := db.Conn(ctx, r.db).Create(u).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return ErrEmailTaken
	}
	if err != nil {
		return fmt.Errorf("create user: %w", err)
	}
	return nil
}

// AddConsents appends consent records.
func (r *Repository) AddConsents(ctx context.Context, cs []UserConsent) error {
	if len(cs) == 0 {
		return nil
	}
	if err := db.Conn(ctx, r.db).Create(&cs).Error; err != nil {
		return fmt.Errorf("add consents: %w", err)
	}
	return nil
}

// FindByEmail returns the live (not deleted) account with this email, case-insensitive, or nil.
func (r *Repository) FindByEmail(ctx context.Context, email string) (*User, error) {
	var u User
	err := db.Conn(ctx, r.db).Where("lower(email) = lower(?) AND deleted_at IS NULL", email).Take(&u).Error
	return found(&u, err, "find user by email")
}

// FindByID returns the user, deleted or not, or nil.
func (r *Repository) FindByID(ctx context.Context, id uuid.UUID) (*User, error) {
	var u User
	err := db.Conn(ctx, r.db).Where("id = ?", id).Take(&u).Error
	return found(&u, err, "find user")
}

// RecordLogin sets last_login_at and, when newHash is set, upgrades the password hash parameters.
func (r *Repository) RecordLogin(ctx context.Context, id uuid.UUID, at time.Time, newHash *string) error {
	updates := map[string]any{"last_login_at": at}
	if newHash != nil {
		updates["password_hash"] = *newHash
	}
	return exec(db.Conn(ctx, r.db).Model(&User{}).Where("id = ?", id).Updates(updates), "record login")
}

// MarkEmailVerified sets email_verified_at if it is not set yet.
func (r *Repository) MarkEmailVerified(ctx context.Context, id uuid.UUID, at time.Time) error {
	return exec(db.Conn(ctx, r.db).Model(&User{}).Where("id = ? AND email_verified_at IS NULL", id).
		Update("email_verified_at", at), "verify email")
}

// SetPassword stores a new password hash.
func (r *Repository) SetPassword(ctx context.Context, id uuid.UUID, hash string, at time.Time) error {
	return exec(db.Conn(ctx, r.db).Model(&User{}).Where("id = ?", id).
		Updates(map[string]any{"password_hash": hash, "password_changed_at": at}), "set password")
}

// CreateToken inserts an emailed token (hash only).
func (r *Repository) CreateToken(ctx context.Context, t *AuthToken) error {
	return exec(db.Conn(ctx, r.db).Create(t), "create token")
}

// FindToken returns the token with this hash and purpose, or nil.
func (r *Repository) FindToken(ctx context.Context, hash string, purpose TokenPurpose) (*AuthToken, error) {
	var t AuthToken
	err := db.Conn(ctx, r.db).Where("token_hash = ? AND purpose = ?", hash, purpose).Take(&t).Error
	return found(&t, err, "find token")
}

// UseToken marks the token used; false when it was already used (a concurrent request won).
func (r *Repository) UseToken(ctx context.Context, id uuid.UUID, at time.Time) (bool, error) {
	res := db.Conn(ctx, r.db).Model(&AuthToken{}).Where("id = ? AND used_at IS NULL", id).Update("used_at", at)
	if res.Error != nil {
		return false, fmt.Errorf("use token: %w", res.Error)
	}
	return res.RowsAffected == 1, nil
}

// VoidTokens marks every unused token of the user and purpose used, so only the newest link works.
func (r *Repository) VoidTokens(ctx context.Context, userID uuid.UUID, purpose TokenPurpose, at time.Time) error {
	return exec(db.Conn(ctx, r.db).Model(&AuthToken{}).
		Where("user_id = ? AND purpose = ? AND used_at IS NULL", userID, purpose).
		Update("used_at", at), "void tokens")
}

// LockUser is FindByID holding the row until the transaction ends.
func (r *Repository) LockUser(ctx context.Context, id uuid.UUID) (*User, error) {
	var u User
	err := db.Conn(ctx, r.db).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&u).Error
	return found(&u, err, "lock user")
}

// FindOAuthAccount returns the link of a provider account, or nil.
func (r *Repository) FindOAuthAccount(ctx context.Context, p oauth.Provider, providerUserID string) (*OAuthAccount, error) {
	var a OAuthAccount
	err := db.Conn(ctx, r.db).Where("provider = ? AND provider_user_id = ?", p, providerUserID).Take(&a).Error
	return found(&a, err, "find oauth account")
}

// OAuthAccounts returns the user's linked provider accounts.
func (r *Repository) OAuthAccounts(ctx context.Context, userID uuid.UUID) ([]OAuthAccount, error) {
	var as []OAuthAccount
	if err := db.Conn(ctx, r.db).Where("user_id = ?", userID).Order("provider").Find(&as).Error; err != nil {
		return nil, fmt.Errorf("list oauth accounts: %w", err)
	}
	return as, nil
}

// CreateOAuthAccount links a provider account; a duplicate returns ErrOAuthTaken.
func (r *Repository) CreateOAuthAccount(ctx context.Context, a *OAuthAccount) error {
	err := db.Conn(ctx, r.db).Create(a).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return ErrOAuthTaken
	}
	if err != nil {
		return fmt.Errorf("create oauth account: %w", err)
	}
	return nil
}

// DeleteOAuthAccounts unlinks the user's given providers, or all of them when none is given.
func (r *Repository) DeleteOAuthAccounts(ctx context.Context, userID uuid.UUID, providers ...oauth.Provider) error {
	q := db.Conn(ctx, r.db).Where("user_id = ?", userID)
	if len(providers) > 0 {
		q = q.Where("provider IN ?", providers)
	}
	return exec(q.Delete(&OAuthAccount{}), "delete oauth accounts")
}

// SaveUser writes the given columns of u.
func (r *Repository) SaveUser(ctx context.Context, u *User, columns ...string) error {
	return exec(db.Conn(ctx, r.db).Model(&User{}).Where("id = ?", u.ID).Select(columns).Updates(u), "save user")
}

// MarkPhoneVerified sets phone_verified_at if phone is still the user's number; false when it is not.
func (r *Repository) MarkPhoneVerified(ctx context.Context, id uuid.UUID, phone string, at time.Time) (bool, error) {
	res := db.Conn(ctx, r.db).Model(&User{}).Where("id = ? AND phone = ?", id, phone).Update("phone_verified_at", at)
	if res.Error != nil {
		return false, fmt.Errorf("verify phone: %w", res.Error)
	}
	return res.RowsAffected == 1, nil
}

// DeleteTokens removes every emailed token of the user.
func (r *Repository) DeleteTokens(ctx context.Context, userID uuid.UUID) error {
	return exec(db.Conn(ctx, r.db).Where("user_id = ?", userID).Delete(&AuthToken{}), "delete tokens")
}

// Consents returns the user's consent history, oldest first.
func (r *Repository) Consents(ctx context.Context, userID uuid.UUID) ([]UserConsent, error) {
	var cs []UserConsent
	if err := db.Conn(ctx, r.db).Where("user_id = ?", userID).Order("created_at, id").Find(&cs).Error; err != nil {
		return nil, fmt.Errorf("list consents: %w", err)
	}
	return cs, nil
}

// ClosedUsers returns accounts closed before the given time that still hold personal data, oldest first.
func (r *Repository) ClosedUsers(ctx context.Context, before time.Time, limit int) ([]uuid.UUID, error) {
	var out []uuid.UUID
	err := db.Conn(ctx, r.db).Model(&User{}).Where("deleted_at < ? AND anonymised_at IS NULL", before).
		Order("deleted_at").Limit(limit).Pluck("id", &out).Error
	if err != nil {
		return nil, fmt.Errorf("list closed users: %w", err)
	}
	return out, nil
}

// UsersByID returns the users with these ids, closed accounts included.
func (r *Repository) UsersByID(ctx context.Context, ids []uuid.UUID) ([]User, error) {
	var us []User
	if err := db.Conn(ctx, r.db).Where("id IN ?", ids).Find(&us).Error; err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return us, nil
}

// AgentProfiles returns the public agent profiles of these users.
func (r *Repository) AgentProfiles(ctx context.Context, userIDs []uuid.UUID) ([]AgentProfile, error) {
	var as []AgentProfile
	if err := db.Conn(ctx, r.db).Where("user_id IN ?", userIDs).Find(&as).Error; err != nil {
		return nil, fmt.Errorf("list agent profiles: %w", err)
	}
	return as, nil
}

// AgentProfileBySlug returns the agent profile, or nil.
func (r *Repository) AgentProfileBySlug(ctx context.Context, slug string) (*AgentProfile, error) {
	var a AgentProfile
	err := db.Conn(ctx, r.db).Where("slug = ?", slug).Take(&a).Error
	return found(&a, err, "find agent profile")
}

// DeleteAgentProfile removes the user's public agent profile.
func (r *Repository) DeleteAgentProfile(ctx context.Context, userID uuid.UUID) error {
	return exec(db.Conn(ctx, r.db).Where("user_id = ?", userID).Delete(&AgentProfile{}), "delete agent profile")
}

// SaveExport inserts or updates a data export.
func (r *Repository) SaveExport(ctx context.Context, e *DataExport) error {
	return exec(db.Conn(ctx, r.db).Save(e), "save data export")
}

// FindExport returns the data export, or nil.
func (r *Repository) FindExport(ctx context.Context, id uuid.UUID) (*DataExport, error) {
	var e DataExport
	err := db.Conn(ctx, r.db).Where("id = ?", id).Take(&e).Error
	return found(&e, err, "find data export")
}

// Exports returns the user's data exports, newest first.
func (r *Repository) Exports(ctx context.Context, userID uuid.UUID) ([]DataExport, error) {
	var es []DataExport
	if err := db.Conn(ctx, r.db).Where("user_id = ?", userID).Order("created_at DESC").Find(&es).Error; err != nil {
		return nil, fmt.Errorf("list data exports: %w", err)
	}
	return es, nil
}

// DeleteExports removes the user's data export rows.
func (r *Repository) DeleteExports(ctx context.Context, userID uuid.UUID) error {
	return exec(db.Conn(ctx, r.db).Where("user_id = ?", userID).Delete(&DataExport{}), "delete data exports")
}

func found[T any](v *T, err error, op string) (*T, error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return v, nil
}

func exec(res *gorm.DB, op string) error {
	if res.Error != nil {
		return fmt.Errorf("%s: %w", op, res.Error)
	}
	return nil
}
