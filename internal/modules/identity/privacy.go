package identity

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

// sweepBatch is how many accounts one daily sweep hands out; the rest wait for the next day.
const sweepBatch = 1000

// DataOwner is a module that keeps personal data. cmd/worker lists them; each one is included in the
// PDPA export and erased when a closed account is anonymised.
type DataOwner interface {
	// DataName is the module's file name in the export, without .json.
	DataName() string
	ExportUserData(ctx context.Context, userID uuid.UUID) (any, error)
	EraseUserData(ctx context.Context, userID uuid.UUID) error
}

// Privacy runs in the worker: it builds data exports and anonymises closed accounts (PDPA). Its
// handlers run in the consumer's transaction and may run again after a failure.
type Privacy struct {
	repo   Repo
	outbox Outbox
	files  Files
	mailer *Mailer
	owners []DataOwner
	clk    clock.Clock
	cfg    Config
}

// NewPrivacy wires the jobs.
func NewPrivacy(repo Repo, ob Outbox, files Files, mailer *Mailer, owners []DataOwner, clk clock.Clock, cfg Config) *Privacy {
	return &Privacy{repo: repo, outbox: ob, files: files, mailer: mailer, owners: owners, clk: clk, cfg: cfg}
}

// Consumers lists the privacy jobs the worker consumes.
func (p *Privacy) Consumers() []mq.Consumer {
	return []mq.Consumer{
		mq.JobConsumer(BuildDataExport{}.MessageType(), p.handleExport),
		mq.JobConsumer(ExpireDataExport{}.MessageType(), p.handleExportExpired),
		mq.JobConsumer(SweepClosedAccounts{}.MessageType(), p.handleSweep),
		mq.JobConsumer(AnonymiseUser{}.MessageType(), p.handleAnonymise),
	}
}

var exportEmail = emailCopy{
	subject:  "ไฟล์ข้อมูลของคุณพร้อมแล้ว – PropertyHub",
	intro:    "ไฟล์ข้อมูลส่วนบุคคลที่คุณขอไว้พร้อมให้ดาวน์โหลดแล้ว",
	button:   "ดาวน์โหลดข้อมูล",
	outro:    "ไฟล์นี้มีข้อมูลส่วนตัวของคุณ อย่าส่งต่อลิงก์ให้ผู้อื่น ถ้าคุณไม่ได้ขอ กรุณาเปลี่ยนรหัสผ่าน",
	reusable: true,
}

// handleExport builds the zip, stores it and emails the link. An account closed after asking still
// gets its copy; an anonymised one has nothing left to send.
func (p *Privacy) handleExport(ctx context.Context, msg mq.Message) error {
	var in BuildDataExport
	if err := json.Unmarshal(msg.Data, &in); err != nil {
		return fmt.Errorf("decode %s: %w", msg.Type, err)
	}
	e, err := p.repo.FindExport(ctx, in.ExportID)
	if err != nil || e == nil || e.Status != ExportPending {
		return err
	}
	u, err := p.repo.FindByID(ctx, e.UserID)
	if err != nil || u == nil || u.AnonymisedAt != nil {
		return err
	}
	b, err := p.buildZip(ctx, u)
	if err != nil {
		return err
	}
	key := u.ID.String() + "/" + e.ID.String() + ".zip"
	if err := p.files.Put(ctx, p.cfg.ExportBucket, key, bytes.NewReader(b), int64(len(b)), "application/zip"); err != nil {
		return err
	}
	link, err := p.files.PresignGet(ctx, p.cfg.ExportBucket, key, p.cfg.ExportLinkTTL)
	if err != nil {
		return err
	}
	expires := p.clk.Now().UTC().Add(p.cfg.ExportLinkTTL)
	e.Status, e.ObjectKey, e.ExpiresAt = ExportReady, &key, &expires
	if err := p.repo.SaveExport(ctx, e); err != nil {
		return err
	}
	if err := p.outbox.Delayed(ctx, ExpireDataExport{ExportID: e.ID}, p.cfg.ExportLinkTTL); err != nil {
		return err
	}
	return p.mailer.send(ctx, u, exportEmail, link.String(), p.cfg.ExportLinkTTL)
}

// accountExport is account.json in the zip: everything identity holds about the user except secrets.
type accountExport struct {
	ID             uuid.UUID       `json:"id"`
	Email          string          `json:"email"`
	EmailVerified  *time.Time      `json:"emailVerifiedAt"`
	FirstName      string          `json:"firstName"`
	LastName       string          `json:"lastName"`
	Phone          *string         `json:"phone"`
	PhoneVerified  *time.Time      `json:"phoneVerifiedAt"`
	LineID         *string         `json:"lineId"`
	Language       string          `json:"language"`
	Role           *AccountType    `json:"role"`
	Preferences    json.RawMessage `json:"preferences,omitempty"`
	MarketingOptIn bool            `json:"marketingOptIn"`
	JoinedVia      JoinedVia       `json:"joinedVia"`
	JoinedAt       time.Time       `json:"joinedAt"`
	LastLoginAt    *time.Time      `json:"lastLoginAt"`
	AvatarURL      *string         `json:"avatarUrl"`
	Linked         []linkedExport  `json:"linkedAccounts"`
	Consents       []consentExport `json:"consents"`
	Agent          *agentExport    `json:"agentProfile,omitempty"`
}

type agentExport struct {
	Slug            string   `json:"slug"`
	Company         *string  `json:"company"`
	TeamSize        *int     `json:"teamSize"`
	About           string   `json:"about"`
	YearsExperience int      `json:"yearsExperience"`
	Languages       []string `json:"languages"`
	WorkingHours    string   `json:"workingHours"`
}

type linkedExport struct {
	Provider string    `json:"provider"`
	Email    *string   `json:"email"`
	LinkedAt time.Time `json:"linkedAt"`
}

type consentExport struct {
	Kind    ConsentKind `json:"kind"`
	Version string      `json:"version"`
	Granted bool        `json:"granted"`
	At      time.Time   `json:"at"`
}

func (p *Privacy) accountData(ctx context.Context, u *User) (*accountExport, error) {
	out := &accountExport{
		ID: u.ID, Email: u.Email, EmailVerified: u.EmailVerifiedAt, FirstName: u.FirstName, LastName: u.LastName,
		Phone: u.Phone, PhoneVerified: u.PhoneVerifiedAt, LineID: u.LineID, Language: u.Language, Role: u.AccountType,
		Preferences: json.RawMessage(u.Preferences), MarketingOptIn: u.MarketingOptIn, JoinedVia: u.JoinedVia,
		JoinedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt, Linked: []linkedExport{}, Consents: []consentExport{},
	}
	if u.AvatarKey != nil {
		link := p.files.PublicObjectURL(p.cfg.AvatarBucket, *u.AvatarKey)
		out.AvatarURL = &link
	}
	accs, err := p.repo.OAuthAccounts(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, a := range accs {
		out.Linked = append(out.Linked, linkedExport{string(a.Provider), a.Email, a.CreatedAt})
	}
	agents, err := p.repo.AgentProfiles(ctx, []uuid.UUID{u.ID})
	if err != nil {
		return nil, err
	}
	for _, a := range agents { // at most one
		out.Agent = &agentExport{a.Slug, a.Company, a.TeamSize, a.About, a.YearsExperience, a.Languages, a.WorkingHours}
	}
	cs, err := p.repo.Consents(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		out.Consents = append(out.Consents, consentExport{c.Kind, c.Version, c.Granted, c.CreatedAt})
	}
	return out, nil
}

// buildZip writes one JSON file per module.
func (p *Privacy) buildZip(ctx context.Context, u *User) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, v any) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name + ".json", Method: zip.Deflate, Modified: p.clk.Now().UTC()})
		if err != nil {
			return fmt.Errorf("export %s: %w", name, err)
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(v); err != nil {
			return fmt.Errorf("export %s: %w", name, err)
		}
		return nil
	}
	account, err := p.accountData(ctx, u)
	if err != nil {
		return nil, err
	}
	if err := add("account", account); err != nil {
		return nil, err
	}
	for _, o := range p.owners {
		v, err := o.ExportUserData(ctx, u.ID)
		if err != nil {
			return nil, fmt.Errorf("export %s: %w", o.DataName(), err)
		}
		if err := add(o.DataName(), v); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("export zip: %w", err)
	}
	return buf.Bytes(), nil
}

// handleExportExpired deletes the zip once its link has stopped working.
func (p *Privacy) handleExportExpired(ctx context.Context, msg mq.Message) error {
	var in ExpireDataExport
	if err := json.Unmarshal(msg.Data, &in); err != nil {
		return fmt.Errorf("decode %s: %w", msg.Type, err)
	}
	e, err := p.repo.FindExport(ctx, in.ExportID)
	if err != nil || e == nil || e.ObjectKey == nil {
		return err
	}
	if err := p.files.Remove(ctx, p.cfg.ExportBucket, *e.ObjectKey); err != nil {
		return err
	}
	e.Status, e.ObjectKey = ExportExpired, nil
	return p.repo.SaveExport(ctx, e)
}

// handleSweep queues one job per account whose grace period is over, so one failure doesn't hold up the rest.
func (p *Privacy) handleSweep(ctx context.Context, _ mq.Message) error {
	due, err := p.repo.ClosedUsers(ctx, p.clk.Now().UTC().Add(-p.cfg.DeleteGrace), sweepBatch)
	if err != nil {
		return err
	}
	for _, id := range due {
		if err := p.outbox.Job(ctx, AnonymiseUser{UserID: id}); err != nil {
			return err
		}
	}
	logger.From(ctx).InfoContext(ctx, "closed accounts swept", "due", len(due))
	return nil
}

// handleAnonymise removes the personal data of a closed account and keeps the bare row, so orders and
// invoices still point at something. It checks again that the account is closed and due: support may
// have brought it back since the sweep.
func (p *Privacy) handleAnonymise(ctx context.Context, msg mq.Message) error {
	var in AnonymiseUser
	if err := json.Unmarshal(msg.Data, &in); err != nil {
		return fmt.Errorf("decode %s: %w", msg.Type, err)
	}
	u, err := p.repo.LockUser(ctx, in.UserID)
	if err != nil {
		return err
	}
	now := p.clk.Now().UTC()
	if u == nil || u.DeletedAt == nil || u.AnonymisedAt != nil || now.Sub(*u.DeletedAt) < p.cfg.DeleteGrace {
		return nil
	}
	for _, o := range p.owners {
		if err := o.EraseUserData(ctx, u.ID); err != nil {
			return fmt.Errorf("erase %s: %w", o.DataName(), err)
		}
	}
	exports, err := p.repo.Exports(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, e := range exports {
		if e.ObjectKey == nil {
			continue
		}
		if err := p.files.Remove(ctx, p.cfg.ExportBucket, *e.ObjectKey); err != nil {
			return err
		}
	}
	if err := p.repo.DeleteExports(ctx, u.ID); err != nil {
		return err
	}
	if u.AvatarKey != nil {
		if err := p.files.Remove(ctx, p.cfg.AvatarBucket, *u.AvatarKey); err != nil {
			return err
		}
	}
	if err := p.repo.DeleteOAuthAccounts(ctx, u.ID); err != nil {
		return err
	}
	if err := p.repo.DeleteAgentProfile(ctx, u.ID); err != nil {
		return err
	}
	if err := p.repo.DeleteTokens(ctx, u.ID); err != nil {
		return err
	}

	// .invalid never resolves (RFC 2606), so nothing can be mailed to it.
	u.Email, u.FirstName, u.LastName, u.Language = "deleted-"+u.ID.String()+"@deleted.invalid", "ผู้ใช้", "ที่ลบบัญชี", "th"
	u.EmailVerifiedAt, u.PasswordHash, u.PasswordChangedAt, u.LastLoginAt = nil, nil, nil, nil
	u.Phone, u.PhoneVerifiedAt, u.LineID, u.AvatarKey, u.Preferences, u.MarketingOptIn = nil, nil, nil, nil, nil, false
	u.AnonymisedAt = &now
	if err := p.repo.SaveUser(ctx, u, anonymiseColumns...); err != nil {
		return err
	}
	logger.From(ctx).InfoContext(ctx, "closed account anonymised", "user_id", u.ID.String())
	return nil
}
