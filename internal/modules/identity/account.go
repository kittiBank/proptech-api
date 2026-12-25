package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/modules/notification"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
)

// The same rules as the FE (proptech-web validation.ts, account-schemas.ts).
var (
	thaiPhone  = regexp.MustCompile(`^0\d{8,9}$`)
	lineID     = regexp.MustCompile(`^[A-Za-z0-9_.\-@]{0,40}$`)
	phoneSpace = strings.NewReplacer(" ", "", "-", "")
)

// exportPendingFor is how long a requested export counts as on its way; after that it is stuck (its job
// is in the DLQ) and the user may ask again.
const exportPendingFor = 24 * time.Hour

// Columns SaveUser writes, per use.
var (
	profileColumns    = []string{"first_name", "last_name", "phone", "phone_verified_at", "line_id", "language", "avatar_key", "marketing_opt_in"}
	onboardingColumns = []string{"account_type", "preferences", "onboarded_at"}
	anonymiseColumns  = append([]string{"email", "email_verified_at", "password_hash", "password_changed_at", "preferences",
		"last_login_at", "anonymised_at"}, profileColumns...)
)

// UpdateProfile saves the fields that were sent and returns the profile; sessionID marks the current
// device. A new phone number has to be verified again.
func (s *Service) UpdateProfile(ctx context.Context, userID uuid.UUID, sessionID string, in UpdateProfileRequest) (*ProfileDTO, error) {
	photo, fields := s.checkProfile(&in)
	if len(fields) > 0 {
		return nil, apperr.Validation(fields)
	}

	var newKey *string
	if photo != nil {
		// A random name: the URL is public and must not lead to the user, and a new URL beats browser caches.
		k := "avatars/" + uuid.NewString() + photo.ext
		if err := s.files.Put(ctx, s.cfg.AvatarBucket, k, bytes.NewReader(photo.data), int64(len(photo.data)), photo.contentType); err != nil {
			return nil, fmt.Errorf("store avatar: %w", err)
		}
		newKey = &k
	}
	var oldKey *string
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		u, err := s.lockActive(ctx, userID)
		if err != nil {
			return err
		}
		if in.AvatarURL.Set {
			oldKey, u.AvatarKey = u.AvatarKey, newKey
		}
		optedIn := u.MarketingOptIn
		applyProfile(u, in)
		if err := s.repo.SaveUser(ctx, u, profileColumns...); err != nil {
			return err
		}
		if u.MarketingOptIn != optedIn {
			if err := s.repo.AddConsents(ctx, []UserConsent{{
				ID: ids.New(), UserID: u.ID, Kind: ConsentMarketing, Version: s.cfg.PrivacyVersion,
				Granted: u.MarketingOptIn, CreatedAt: s.clk.Now().UTC(),
			}}); err != nil {
				return err
			}
		}
		if len(in.Notifications) == 0 {
			return nil
		}
		return s.prefs.Update(ctx, u.ID, toMatrix(in.Notifications))
	})
	if err != nil {
		s.removeAvatar(ctx, newKey)
		return nil, err
	}
	s.removeAvatar(ctx, oldKey)
	return s.Profile(ctx, userID, sessionID)
}

// checkProfile trims the texts in place and returns the parsed photo, if one was sent, and the field errors.
func (s *Service) checkProfile(in *UpdateProfileRequest) (*avatar, map[string]string) {
	fields := map[string]string{}
	for _, x := range []struct {
		v          *string
		field, msg string
	}{{in.FirstName, "firstName", "กรอกชื่อ"}, {in.LastName, "lastName", "กรอกนามสกุล"}} {
		if x.v == nil {
			continue
		}
		if *x.v = strings.TrimSpace(*x.v); *x.v == "" {
			fields[x.field] = x.msg
		}
	}
	if in.Phone != nil {
		if *in.Phone = phoneSpace.Replace(*in.Phone); *in.Phone != "" && !thaiPhone.MatchString(*in.Phone) {
			fields["phone"] = "กรอกเบอร์โทร 9–10 หลัก เช่น 0812345678"
		}
	}
	if in.LineID != nil {
		if *in.LineID = strings.TrimSpace(*in.LineID); !lineID.MatchString(*in.LineID) {
			fields["lineId"] = "LINE ID ใช้ได้แค่ตัวอักษรอังกฤษ ตัวเลข และ . - _ @ ไม่เกิน 40 ตัว"
		}
	}
	if in.AvatarURL.Value == nil {
		return nil, fields
	}
	photo, problem := parseAvatar(*in.AvatarURL.Value, s.cfg.AvatarMaxBytes)
	if problem != "" {
		fields["avatarUrl"] = problem
	}
	return &photo, fields
}

func applyProfile(u *User, in UpdateProfileRequest) {
	if in.FirstName != nil {
		u.FirstName = *in.FirstName
	}
	if in.LastName != nil {
		u.LastName = *in.LastName
	}
	if in.Phone != nil && (u.Phone == nil || *u.Phone != *in.Phone) {
		u.Phone, u.PhoneVerifiedAt = nilIfEmpty(*in.Phone), nil
	}
	if in.LineID != nil {
		u.LineID = nilIfEmpty(*in.LineID)
	}
	if in.Language != nil {
		u.Language = *in.Language
	}
	if in.MarketingOptIn != nil {
		u.MarketingOptIn = *in.MarketingOptIn
	}
}

func toMatrix(in map[string]ChannelsRequest) notification.Matrix {
	m := notification.Matrix{}
	for t, c := range in {
		m[notification.Topic(t)] = notification.Channels{Email: *c.Email, Line: *c.Line, Web: *c.Web}
	}
	return m
}

// removeAvatar deletes a photo no account uses any more. A failure only leaves a file behind.
func (s *Service) removeAvatar(ctx context.Context, key *string) {
	if key == nil {
		return
	}
	if err := s.files.Remove(ctx, s.cfg.AvatarBucket, *key); err != nil {
		logger.From(ctx).WarnContext(ctx, "avatar not deleted", "key", *key, "error", err)
	}
}

// CompleteOnboarding saves the answers that were sent and marks onboarding done (also when skipped).
func (s *Service) CompleteOnboarding(ctx context.Context, userID uuid.UUID, in OnboardingRequest) (*User, error) {
	var out *User
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		u, err := s.lockActive(ctx, userID)
		if err != nil {
			return err
		}
		if in.Role != "" {
			a := AccountType(in.Role)
			u.AccountType = &a
		}
		if in.Preferences != nil {
			b, err := json.Marshal(in.Preferences)
			if err != nil {
				return fmt.Errorf("encode preferences: %w", err)
			}
			u.Preferences = b
		}
		if u.OnboardedAt == nil {
			now := s.clk.Now().UTC()
			u.OnboardedAt = &now
		}
		out = u
		return s.repo.SaveUser(ctx, u, onboardingColumns...)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ChangePassword replaces the password and signs out every other device. Wrong current passwords are
// limited per user, so a stolen session can't be used to guess it.
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, sessionToken string, in ChangePasswordRequest) error {
	u, err := s.active(ctx, userID)
	if err != nil {
		return err
	}
	if u.PasswordHash == nil {
		return apperr.Conflict("password_not_set", "บัญชีนี้ยังไม่ได้ตั้งรหัสผ่าน กรุณาตั้งรหัสผ่านจากเมนูลืมรหัสผ่าน")
	}
	res, err := s.limits.Exceeded(ctx, s.cfg.passwordLimit(), userID.String())
	if err != nil {
		return err
	}
	if !res.Allowed {
		return apperr.RateLimited()
	}
	ok, _, err := s.hasher.Verify(in.CurrentPassword, *u.PasswordHash)
	if err != nil {
		return fmt.Errorf("verify password of %s: %w", u.ID, err)
	}
	if !ok {
		if _, err := s.limits.Allow(ctx, s.cfg.passwordLimit(), userID.String()); err != nil {
			return err
		}
		return apperr.BadRequest("รหัสผ่านปัจจุบันไม่ถูกต้อง")
	}
	msg := passwordProblem(in.NewPassword, u.Email)
	if msg == "" && in.NewPassword == in.CurrentPassword {
		msg = "รหัสผ่านใหม่ต้องไม่ซ้ำกับรหัสเดิม"
	}
	if msg != "" {
		return apperr.Validation(map[string]string{"newPassword": msg})
	}
	hash, err := s.hasher.Hash(in.NewPassword)
	if err != nil {
		return err
	}
	now := s.clk.Now().UTC()
	err = s.tx.Do(ctx, func(ctx context.Context) error {
		if err := s.repo.SetPassword(ctx, userID, hash, now); err != nil {
			return err
		}
		return s.repo.VoidTokens(ctx, userID, PurposeResetPassword, now)
	})
	if err != nil {
		return err
	}
	return s.RevokeOtherSessions(ctx, userID, sessionToken)
}

// RevokeOtherSessions signs out every device except the one with sessionToken.
func (s *Service) RevokeOtherSessions(ctx context.Context, userID uuid.UUID, sessionToken string) error {
	_, err := s.sessions.DeleteUser(ctx, userID, sessionToken)
	return err
}

// SendPhoneOTP texts a code to the profile phone. Limited per user and per number, so one number
// can't be flooded from several accounts.
func (s *Service) SendPhoneOTP(ctx context.Context, userID uuid.UUID) error {
	u, err := s.active(ctx, userID)
	if err != nil {
		return err
	}
	if u.Phone == nil {
		return apperr.BadRequest("กรุณาเพิ่มเบอร์โทรก่อน")
	}
	for _, key := range []string{"user:" + userID.String(), "phone:" + *u.Phone} {
		if err := s.allow(ctx, s.cfg.OTPSendLimit, key); err != nil {
			return err
		}
	}
	code, err := s.otp.Issue(ctx, userID.String(), *u.Phone)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("รหัสยืนยัน PropertyHub คือ %s ใช้ได้ภายใน %s ห้ามบอกรหัสนี้กับผู้อื่น", code, durationTH(s.cfg.OTPTTL))
	if err := s.sms.Send(ctx, *u.Phone, text); err != nil {
		return apperr.Upstream("sms", err)
	}
	return nil
}

// VerifyPhone marks the profile phone verified when code is the one sent to it, and returns the profile.
func (s *Service) VerifyPhone(ctx context.Context, userID uuid.UUID, sessionID, code string) (*ProfileDTO, error) {
	u, err := s.active(ctx, userID)
	if err != nil {
		return nil, err
	}
	badCode := apperr.BadRequest("รหัสไม่ถูกต้องหรือหมดอายุ กรุณาขอรหัสใหม่")
	if u.Phone == nil {
		return nil, badCode
	}
	ok, err := s.otp.Verify(ctx, userID.String(), *u.Phone, strings.TrimSpace(code))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, badCode
	}
	// False when the number changed since the check above.
	ok, err = s.repo.MarkPhoneVerified(ctx, userID, *u.Phone, s.clk.Now().UTC())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, badCode
	}
	return s.Profile(ctx, userID, sessionID)
}

// RequestDataExport queues a PDPA copy of the user's data and returns its id. While one is on its way
// it returns that one.
func (s *Service) RequestDataExport(ctx context.Context, userID uuid.UUID) (uuid.UUID, error) {
	now := s.clk.Now().UTC()
	exports, err := s.repo.Exports(ctx, userID)
	if err != nil {
		return uuid.Nil, err
	}
	for _, e := range exports {
		if e.Status == ExportPending && now.Sub(e.CreatedAt) < exportPendingFor {
			return e.ID, nil
		}
	}
	if err := s.allow(ctx, s.cfg.ExportLimit, userID.String()); err != nil {
		return uuid.Nil, err
	}
	e := &DataExport{ID: ids.New(), UserID: userID, Status: ExportPending, CreatedAt: now, UpdatedAt: now}
	err = s.tx.Do(ctx, func(ctx context.Context) error {
		if err := s.repo.SaveExport(ctx, e); err != nil {
			return err
		}
		return s.outbox.Job(ctx, BuildDataExport{ExportID: e.ID})
	})
	if err != nil {
		return uuid.Nil, err
	}
	return e.ID, nil
}

// DeleteAccount closes the account at once: signed out everywhere, sign-in links gone, the email and
// Google/LINE accounts free to sign up again. The worker anonymises the data after the grace period
// (Privacy); until then only support can bring it back.
func (s *Service) DeleteAccount(ctx context.Context, userID uuid.UUID) error {
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		u, err := s.lockActive(ctx, userID)
		if err != nil {
			return err
		}
		now := s.clk.Now().UTC()
		u.DeletedAt = &now
		if err := s.repo.SaveUser(ctx, u, "deleted_at"); err != nil {
			return err
		}
		if err := s.repo.DeleteOAuthAccounts(ctx, userID); err != nil {
			return err
		}
		if err := s.repo.DeleteTokens(ctx, userID); err != nil {
			return err
		}
		return s.outbox.Event(ctx, UserDeleted{UserID: userID})
	})
	if err != nil {
		return err
	}
	logger.From(ctx).InfoContext(ctx, "account closed", "user_id", userID.String())
	_, err = s.sessions.DeleteUser(ctx, userID, "")
	return err
}

// active returns the signed-in user, or 401 when the account was closed or blocked meanwhile.
func (s *Service) active(ctx context.Context, userID uuid.UUID) (*User, error) {
	u, err := s.Me(ctx, userID)
	if err == nil && u == nil {
		err = apperr.Unauthenticated()
	}
	return u, err
}

// lockActive is active holding the row until the transaction ends, so parallel edits don't overwrite each other.
func (s *Service) lockActive(ctx context.Context, userID uuid.UUID) (*User, error) {
	u, err := s.repo.LockUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil || !u.Active() {
		return nil, apperr.Unauthenticated()
	}
	return u, nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
