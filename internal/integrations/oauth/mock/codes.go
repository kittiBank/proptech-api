package mock

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
)

// CodeStore keeps the one-time codes in Redis.
type CodeStore struct {
	rdb redis.Cmdable
	ttl time.Duration
}

// NewCodeStore returns a CodeStore whose codes work once, for ttl.
func NewCodeStore(rdb redis.Cmdable, ttl time.Duration) *CodeStore {
	return &CodeStore{rdb: rdb, ttl: ttl}
}

// Issue stores a new random code for the test user.
func (s *CodeStore) Issue(ctx context.Context, p oauth.Provider, userID string) (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("oauth mock: random: %w", err)
	}
	code := base64.RawURLEncoding.EncodeToString(b)
	if err := s.rdb.Set(ctx, codeKey(p, code), userID, s.ttl).Err(); err != nil {
		return "", fmt.Errorf("oauth mock: issue code: %w", err)
	}
	return code, nil
}

// Redeem returns the code's user and deletes the code, or "" when it is unknown or expired.
func (s *CodeStore) Redeem(ctx context.Context, p oauth.Provider, code string) (string, error) {
	id, err := s.rdb.GetDel(ctx, codeKey(p, code)).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("oauth mock: redeem code: %w", err)
	}
	return id, nil
}

func codeKey(p oauth.Provider, code string) string { return "dev:oauth:" + string(p) + ":" + code }
