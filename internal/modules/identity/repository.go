package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/db"
)

// ErrEmailTaken is returned by CreateUser when a live account already uses the email.
var ErrEmailTaken = errors.New("identity: email taken")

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
