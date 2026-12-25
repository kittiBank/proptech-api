package identity

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/mail"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

// Mailer runs in the worker: it mints the emailed tokens and sends the verification and reset
// emails. The raw token exists only in memory and in the email; the table keeps its hash.
//
// Its handlers run inside the consumer's transaction, so a failed send rolls the new token back and
// the job is retried (ARCHITECTURE.md → Worker process).
type Mailer struct {
	repo   Repo
	sender mail.Sender
	clk    clock.Clock
	cfg    Config
}

// NewMailer wires the mailer.
func NewMailer(repo Repo, sender mail.Sender, clk clock.Clock, cfg Config) *Mailer {
	return &Mailer{repo: repo, sender: sender, clk: clk, cfg: cfg}
}

// Consumers lists the identity jobs the worker consumes.
func (m *Mailer) Consumers() []mq.Consumer {
	return []mq.Consumer{
		mq.JobConsumer(SendVerificationEmail{}.MessageType(), m.handleVerification),
		mq.JobConsumer(SendPasswordReset{}.MessageType(), m.handleReset),
	}
}

// handleVerification emails a verify-email link unless the account is verified or gone.
func (m *Mailer) handleVerification(ctx context.Context, msg mq.Message) error {
	var p SendVerificationEmail
	if err := json.Unmarshal(msg.Data, &p); err != nil {
		return fmt.Errorf("decode %s: %w", msg.Type, err)
	}
	u, err := m.repo.FindByID(ctx, p.UserID)
	if err != nil {
		return err
	}
	if u == nil || !u.Active() || u.EmailVerifiedAt != nil {
		return nil
	}
	link, err := m.newLink(ctx, u.ID, PurposeVerifyEmail, m.cfg.VerifyTokenTTL, "/verify-email")
	if err != nil {
		return err
	}
	return m.send(ctx, u, verifyEmail, link, m.cfg.VerifyTokenTTL)
}

// handleReset emails a reset-password link to an active account.
func (m *Mailer) handleReset(ctx context.Context, msg mq.Message) error {
	var p SendPasswordReset
	if err := json.Unmarshal(msg.Data, &p); err != nil {
		return fmt.Errorf("decode %s: %w", msg.Type, err)
	}
	u, err := m.repo.FindByID(ctx, p.UserID)
	if err != nil {
		return err
	}
	if u == nil || !u.Active() {
		return nil
	}
	link, err := m.newLink(ctx, u.ID, PurposeResetPassword, m.cfg.ResetTokenTTL, "/reset-password")
	if err != nil {
		return err
	}
	return m.send(ctx, u, resetEmail, link, m.cfg.ResetTokenTTL)
}

// newLink voids the user's older links of this purpose, stores a new token hash and returns the
// site URL carrying the raw token.
func (m *Mailer) newLink(ctx context.Context, userID uuid.UUID, purpose TokenPurpose, ttl time.Duration, path string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("token: %w", err)
	}
	raw := base64.RawURLEncoding.EncodeToString(b)
	now := m.clk.Now().UTC()
	if err := m.repo.VoidTokens(ctx, userID, purpose, now); err != nil {
		return "", err
	}
	if err := m.repo.CreateToken(ctx, &AuthToken{
		ID: ids.New(), UserID: userID, Purpose: purpose, TokenHash: HashToken(raw),
		ExpiresAt: now.Add(ttl), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		return "", err
	}
	return strings.TrimRight(m.cfg.WebURL, "/") + path + "?token=" + url.QueryEscape(raw), nil
}

type emailCopy struct {
	subject string
	intro   string
	button  string
	outro   string
	// reusable links work until they expire; the others once.
	reusable bool
}

var (
	verifyEmail = emailCopy{
		subject: "ยืนยันอีเมลของคุณ – PropertyHub",
		intro:   "ขอบคุณที่สมัครใช้งาน PropertyHub กดลิงก์ด้านล่างเพื่อยืนยันอีเมลของคุณ",
		button:  "ยืนยันอีเมล",
		outro:   "ถ้าคุณไม่ได้สมัคร PropertyHub ไม่ต้องทำอะไร",
	}
	resetEmail = emailCopy{
		subject: "ตั้งรหัสผ่านใหม่ – PropertyHub",
		intro:   "เราได้รับคำขอตั้งรหัสผ่านใหม่สำหรับบัญชีของคุณ กดลิงก์ด้านล่างเพื่อตั้งรหัสผ่านใหม่",
		button:  "ตั้งรหัสผ่านใหม่",
		outro:   "ถ้าคุณไม่ได้ขอ ไม่ต้องทำอะไร รหัสผ่านเดิมยังใช้ได้",
	}
)

var htmlTmpl = template.Must(template.New("email").Parse(`<!doctype html>
<html lang="th"><body style="font-family:sans-serif;line-height:1.6;color:#1f2937">
<p>สวัสดีคุณ {{.Name}}</p>
<p>{{.Intro}}</p>
<p><a href="{{.Link}}" style="display:inline-block;padding:10px 20px;background:#2563eb;color:#fff;border-radius:6px;text-decoration:none">{{.Button}}</a></p>
<p style="font-size:14px;color:#6b7280">{{.Validity}}<br>{{.Outro}}</p>
</body></html>`))

// send renders and sends one email. Errors carry the user id, never the address.
func (m *Mailer) send(ctx context.Context, u *User, c emailCopy, link string, ttl time.Duration) error {
	validity := "ลิงก์นี้ใช้ได้ภายใน " + durationTH(ttl)
	if !c.reusable {
		validity += " และใช้ได้ครั้งเดียว"
	}
	text := fmt.Sprintf("สวัสดีคุณ %s\n\n%s\n\n%s\n\n%s\n%s\n", u.FirstName, c.intro, link, validity, c.outro)
	var html bytes.Buffer
	if err := htmlTmpl.Execute(&html, map[string]string{
		"Name": u.FirstName, "Intro": c.intro, "Link": link, "Button": c.button, "Validity": validity, "Outro": c.outro,
	}); err != nil {
		return fmt.Errorf("render email: %w", err)
	}
	if err := m.sender.Send(ctx, mail.Message{To: u.Email, Subject: c.subject, Text: text, HTML: html.String()}); err != nil {
		return fmt.Errorf("send %s email to user %s: %w", c.button, u.ID, err)
	}
	logger.From(ctx).InfoContext(ctx, "email sent", "user_id", u.ID.String(), "to", mail.Mask(u.Email), "subject", c.subject)
	return nil
}

// durationTH writes a link lifetime in Thai: whole days of hours as hours, the rest in minutes.
func durationTH(d time.Duration) string {
	if d > time.Hour && d%time.Hour == 0 {
		return fmt.Sprintf("%d ชั่วโมง", int(d.Hours()))
	}
	return fmt.Sprintf("%d นาที", int(d.Minutes()))
}
