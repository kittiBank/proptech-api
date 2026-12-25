// Package session keeps signed-in sessions in Redis behind an opaque httpOnly cookie (NFR-03).
//
// The cookie holds a random 256-bit token; Redis holds only its SHA-256, so a Redis dump can't be
// replayed as cookies. Each session has its own CSRF token. A per-user index lets password reset
// and "sign out other devices" end every session of a user.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
)

// touchEvery limits writes: a session's idle timeout is pushed back at most once per interval.
const touchEvery = time.Minute

// Config sets the session lifetimes (SESSION_*).
type Config struct {
	// Prefix namespaces the Redis keys ("sess" for users; admins get their own in BE-28).
	Prefix string
	// IdleTTL ends a not-remembered session after this long without requests.
	IdleTTL time.Duration
	// RememberIdleTTL is the idle timeout with "remember me"; also the cookie's Max-Age.
	RememberIdleTTL time.Duration
	// MaxLifetime ends any session this long after sign-in, however active.
	MaxLifetime time.Duration
}

// Validate checks the lifetimes make sense together.
func (c Config) Validate() error {
	var errs []error
	if c.Prefix == "" {
		errs = append(errs, errors.New("session prefix must not be empty"))
	}
	if c.IdleTTL <= 0 || c.RememberIdleTTL <= 0 || c.MaxLifetime <= 0 {
		errs = append(errs, errors.New("SESSION_IDLE_TTL, SESSION_REMEMBER_IDLE_TTL and SESSION_MAX_LIFETIME must be > 0"))
	}
	if c.RememberIdleTTL < c.IdleTTL {
		errs = append(errs, errors.New("SESSION_REMEMBER_IDLE_TTL must be >= SESSION_IDLE_TTL"))
	}
	if c.MaxLifetime < c.RememberIdleTTL {
		errs = append(errs, errors.New("SESSION_MAX_LIFETIME must be >= SESSION_REMEMBER_IDLE_TTL"))
	}
	return errors.Join(errs...)
}

// CookieMaxAge is the cookie lifetime: 0 (browser session) unless remembered.
func (c Config) CookieMaxAge(s Session) time.Duration {
	if s.Remember {
		return c.RememberIdleTTL
	}
	return 0
}

func (c Config) idle(s Session) time.Duration {
	if s.Remember {
		return c.RememberIdleTTL
	}
	return c.IdleTTL
}

// Session is what Redis stores for one signed-in browser.
type Session struct {
	// ID is the SHA-256 (hex) of the cookie token; the token itself is never stored.
	ID       string    `json:"id"`
	UserID   uuid.UUID `json:"userId"`
	CSRF     string    `json:"csrf"`
	Remember bool      `json:"remember"`
	// Device is a readable browser name (DeviceName), or "" when unknown.
	Device     string    `json:"device,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	// Touched is set by Get when it pushed the idle timeout back (refresh a remembered cookie then).
	Touched bool `json:"-"`
}

// Store reads and writes sessions in Redis.
type Store struct {
	rdb redis.Cmdable
	cfg Config
	clk clock.Clock
}

// NewStore returns a Store. cfg should pass Validate. nil clk = system clock.
func NewStore(rdb redis.Cmdable, cfg Config, clk clock.Clock) *Store {
	if clk == nil {
		clk = clock.System()
	}
	return &Store{rdb: rdb, cfg: cfg, clk: clk}
}

// Config returns the lifetimes.
func (s *Store) Config() Config { return s.cfg }

// Create starts a session for userID on device (DeviceName) and returns the cookie token.
func (s *Store) Create(ctx context.Context, userID uuid.UUID, remember bool, device string) (string, Session, error) {
	tok, err := randomToken()
	if err != nil {
		return "", Session{}, err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", Session{}, err
	}
	now := s.clk.Now().UTC()
	sess := Session{ID: hashToken(tok), UserID: userID, CSRF: csrf, Remember: remember, Device: device, CreatedAt: now, LastSeenAt: now}
	if err := s.save(ctx, sess, true); err != nil {
		return "", Session{}, err
	}
	return tok, sess, nil
}

// Get returns the session for a cookie token, or nil when it is unknown, idle-expired or past its
// max lifetime. It slides the idle timeout (at most once a minute).
func (s *Store) Get(ctx context.Context, token string) (*Session, error) {
	if token == "" {
		return nil, nil
	}
	id := hashToken(token)
	raw, err := s.rdb.Get(ctx, s.key(id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("session get: %w", err)
	}
	var sess Session
	if err := json.Unmarshal(raw, &sess); err != nil {
		_ = s.delete(ctx, sess.UserID, id)
		return nil, nil
	}
	now := s.clk.Now().UTC()
	if now.Sub(sess.CreatedAt) >= s.cfg.MaxLifetime {
		return nil, s.delete(ctx, sess.UserID, id)
	}
	if now.Sub(sess.LastSeenAt) >= touchEvery {
		sess.LastSeenAt = now
		if err := s.save(ctx, sess, false); err != nil {
			return nil, err
		}
		sess.Touched = true
	}
	return &sess, nil
}

// Delete ends the session for a cookie token (sign out). Unknown tokens are fine.
func (s *Store) Delete(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	id := hashToken(token)
	var userID uuid.UUID
	if raw, err := s.rdb.Get(ctx, s.key(id)).Bytes(); err == nil {
		var sess Session
		if json.Unmarshal(raw, &sess) == nil {
			userID = sess.UserID
		}
	}
	return s.delete(ctx, userID, id)
}

// List returns the user's live sessions, most recently used first, and drops ended ones from the index.
func (s *Store) List(ctx context.Context, userID uuid.UUID) ([]Session, error) {
	members, err := s.rdb.SMembers(ctx, s.userKey(userID)).Result()
	if err != nil {
		return nil, fmt.Errorf("session list: %w", err)
	}
	out := make([]Session, 0, len(members))
	for _, id := range members {
		raw, err := s.rdb.Get(ctx, s.key(id)).Bytes()
		if errors.Is(err, redis.Nil) {
			if err := s.rdb.SRem(ctx, s.userKey(userID), id).Err(); err != nil {
				return nil, fmt.Errorf("session index: %w", err)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("session list: %w", err)
		}
		var sess Session
		if json.Unmarshal(raw, &sess) == nil {
			out = append(out, sess)
		}
	}
	slices.SortFunc(out, func(a, b Session) int { return b.LastSeenAt.Compare(a.LastSeenAt) })
	return out, nil
}

// DeleteUser ends every session of userID except the one for keepToken ("" = all) and returns how
// many it ended.
func (s *Store) DeleteUser(ctx context.Context, userID uuid.UUID, keepToken string) (int, error) {
	keep := ""
	if keepToken != "" {
		keep = hashToken(keepToken)
	}
	members, err := s.rdb.SMembers(ctx, s.userKey(userID)).Result()
	if err != nil {
		return 0, fmt.Errorf("session list: %w", err)
	}
	n := 0
	for _, id := range members {
		if id == keep {
			continue
		}
		deleted, err := s.rdb.Del(ctx, s.key(id)).Result()
		if err != nil {
			return n, fmt.Errorf("session delete: %w", err)
		}
		n += int(deleted)
		if err := s.rdb.SRem(ctx, s.userKey(userID), id).Err(); err != nil {
			return n, fmt.Errorf("session index: %w", err)
		}
	}
	return n, nil
}

// save writes the session with its idle TTL (capped by the max lifetime) and indexes it by user.
func (s *Store) save(ctx context.Context, sess Session, isNew bool) error {
	b, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	ttl := min(s.cfg.idle(sess), s.cfg.MaxLifetime-s.clk.Now().Sub(sess.CreatedAt))
	if ttl <= 0 {
		return nil
	}
	_, err = s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, s.key(sess.ID), b, ttl)
		if isNew {
			p.SAdd(ctx, s.userKey(sess.UserID), sess.ID)
			p.Expire(ctx, s.userKey(sess.UserID), s.cfg.MaxLifetime)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("session save: %w", err)
	}
	return nil
}

func (s *Store) delete(ctx context.Context, userID uuid.UUID, id string) error {
	_, err := s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Del(ctx, s.key(id))
		if userID != uuid.Nil {
			p.SRem(ctx, s.userKey(userID), id)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("session delete: %w", err)
	}
	return nil
}

func (s *Store) key(id string) string            { return s.cfg.Prefix + ":s:" + id }
func (s *Store) userKey(userID uuid.UUID) string { return s.cfg.Prefix + ":u:" + userID.String() }

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("session: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Cookies writes and reads the session cookie: httpOnly, SameSite=Lax, path /.
type Cookies struct {
	Name string
	// Domain is empty for host-only cookies (local); a parent domain shares it with subdomains.
	Domain string
	// Secure is false only for plain-HTTP local development.
	Secure bool
}

// Set writes the session cookie. maxAge 0 makes a browser-session cookie.
func (c Cookies) Set(w http.ResponseWriter, token string, maxAge time.Duration) {
	//nolint:gosec // HttpOnly + SameSite set; Secure comes from SESSION_COOKIE_SECURE (required true in production)
	http.SetCookie(w, &http.Cookie{
		Name: c.Name, Value: token, Path: "/", Domain: c.Domain, MaxAge: int(maxAge.Seconds()),
		HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode,
	})
}

// Clear deletes the session cookie in the browser.
func (c Cookies) Clear(w http.ResponseWriter) {
	//nolint:gosec // as Set: Secure comes from config
	http.SetCookie(w, &http.Cookie{
		Name: c.Name, Value: "", Path: "/", Domain: c.Domain, MaxAge: -1,
		HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode,
	})
}

// Read returns the session token from the request, or "".
func (c Cookies) Read(r *http.Request) string {
	ck, err := r.Cookie(c.Name)
	if err != nil {
		return ""
	}
	return ck.Value
}
