// Package mail sends email over SMTP: Mailpit locally, a real provider (SES, Resend) later.
// It is not a mocked integration: local mail really goes out, to Mailpit (http://localhost:8025).
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
)

// TLS modes for the SMTP connection.
const (
	TLSNone     = "none"     // plain (Mailpit)
	TLSStartTLS = "starttls" // upgrade on port 587
	TLSImplicit = "tls"      // TLS from the start, port 465
)

// Config holds the SMTP server settings.
type Config struct {
	Host string
	Port int
	// Username and Password enable PLAIN auth (needs TLS, except to localhost). Empty = no auth.
	Username string
	Password string
	// From is the sender, e.g. "PropertyHub <no-reply@propertyhub.local>".
	From    string
	TLS     string
	Timeout time.Duration
}

// Message is one email to one recipient. Text is required; HTML is optional.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

// Address is a parsed sender or recipient.
type Address = mail.Address

// Sender sends email. Services depend on this interface; tests use a fake.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// SMTP sends mail through one SMTP server, one connection per message.
type SMTP struct {
	cfg  Config
	from *Address
	clk  clock.Clock
}

// New checks cfg and returns an SMTP sender. clk stamps the Date header (nil = system clock).
func New(cfg Config, clk clock.Clock) (*SMTP, error) {
	if clk == nil {
		clk = clock.System()
	}
	var errs []error
	if strings.TrimSpace(cfg.Host) == "" {
		errs = append(errs, errors.New("SMTP_HOST must not be empty"))
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		errs = append(errs, errors.New("SMTP_PORT must be between 1 and 65535"))
	}
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		errs = append(errs, errors.New(`SMTP_FROM must be an address like "PropertyHub <no-reply@example.com>"`))
	}
	switch cfg.TLS {
	case TLSNone, TLSStartTLS, TLSImplicit:
	default:
		errs = append(errs, fmt.Errorf("SMTP_TLS %q: want none, starttls or tls", cfg.TLS))
	}
	if cfg.Timeout <= 0 {
		errs = append(errs, errors.New("SMTP_TIMEOUT must be > 0"))
	}
	if (cfg.Username == "") != (cfg.Password == "") {
		errs = append(errs, errors.New("SMTP_USERNAME and SMTP_PASSWORD must be set together"))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &SMTP{cfg: cfg, from: from, clk: clk}, nil
}

// Send delivers m. The connection is bounded by cfg.Timeout and ctx's deadline.
// Errors never contain the recipient address (use Mask in logs).
func (s *SMTP) Send(ctx context.Context, m Message) error {
	if err := m.validate(); err != nil {
		return err
	}
	domain := s.from.Address[strings.LastIndex(s.from.Address, "@")+1:]
	raw, err := build(*s.from, m, s.clk.Now(), "<"+ids.New().String()+"@"+domain+">")
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()
	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("smtp dial %s: %w", addr, err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	tlsCfg := &tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}
	if s.cfg.TLS == TLSImplicit {
		conn = tls.Client(conn, tlsCfg)
	}

	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return fmt.Errorf("smtp hello: %w", err)
	}
	defer c.Close()
	if s.cfg.TLS == TLSStartTLS {
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if s.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)); err != nil {
			return errors.New("smtp auth failed")
		}
	}
	if err := c.Mail(s.from.Address); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := c.Rcpt(m.To); err != nil {
		return errors.New("smtp rcpt to: recipient refused")
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp data end: %w", err)
	}
	return c.Quit()
}

// validate rejects messages that would break the SMTP headers. Errors never quote the address.
func (m Message) validate() error {
	a, err := mail.ParseAddress(m.To)
	if err != nil || a.Name != "" || a.Address != m.To {
		return errors.New("mail: recipient must be a plain email address")
	}
	if strings.TrimSpace(m.Subject) == "" || strings.ContainsAny(m.Subject, "\r\n") {
		return errors.New("mail: subject must be one non-empty line")
	}
	if m.Text == "" {
		return errors.New("mail: text body is required")
	}
	return nil
}

// build writes the RFC 5322 message: UTF-8 subject, quoted-printable text (and HTML) parts.
func build(from Address, m Message, now time.Time, messageID string) ([]byte, error) {
	var buf bytes.Buffer
	h := func(k, v string) { fmt.Fprintf(&buf, "%s: %s\r\n", k, v) }
	h("From", from.String())
	h("To", (&Address{Address: m.To}).String())
	h("Subject", mime.QEncoding.Encode("UTF-8", m.Subject))
	h("Date", now.UTC().Format(time.RFC1123Z))
	h("Message-ID", messageID)
	h("MIME-Version", "1.0")

	if m.HTML == "" {
		h("Content-Type", "text/plain; charset=UTF-8")
		h("Content-Transfer-Encoding", "quoted-printable")
		buf.WriteString("\r\n")
		if err := writeQP(&buf, m.Text); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	mw := multipart.NewWriter(&buf)
	h("Content-Type", mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": mw.Boundary()}))
	buf.WriteString("\r\n")
	for _, part := range []struct{ ctype, body string }{
		{"text/plain; charset=UTF-8", m.Text}, // plain first: clients show the last part they understand
		{"text/html; charset=UTF-8", m.HTML},
	} {
		pw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.ctype},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		if err := writeQP(pw, part.body); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeQP(w interface{ Write([]byte) (int, error) }, s string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := qp.Write([]byte(s)); err != nil {
		return err
	}
	return qp.Close()
}

// Mask hides most of an email address for logs: buyer@example.com → bu***@example.com.
func Mask(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || domain == "" {
		return "***"
	}
	keep := min(2, len(local))
	if len(local) <= 2 {
		keep = 1
	}
	return local[:keep] + "***@" + domain
}
