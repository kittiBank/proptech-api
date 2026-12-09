// Package password hashes and checks passwords with argon2id (NFR-03), stored in the PHC string
// format ($argon2id$v=19$m=…,t=…,p=…$salt$hash) so parameters can change without a migration.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	saltLen = 16
	keyLen  = 32
	// maxMemoryKiB guards Verify against a stored hash asking for absurd memory (1 GiB).
	maxMemoryKiB = 1 << 20
)

// ErrMalformed means the stored hash isn't an argon2id PHC string we can read.
var ErrMalformed = errors.New("password: malformed hash")

// Params are the argon2id cost settings (PASSWORD_ARGON2_*).
type Params struct {
	MemoryKiB   uint32
	Iterations  uint32
	Parallelism uint8
}

// Validate rejects parameters too weak or invalid to use.
func (p Params) Validate() error {
	var errs []error
	if p.MemoryKiB < 1024 || p.MemoryKiB > maxMemoryKiB {
		errs = append(errs, errors.New("PASSWORD_ARGON2_MEMORY_KIB must be between 1024 and 1048576"))
	}
	if p.Iterations < 1 {
		errs = append(errs, errors.New("PASSWORD_ARGON2_ITERATIONS must be >= 1"))
	}
	if p.Parallelism < 1 {
		errs = append(errs, errors.New("PASSWORD_ARGON2_PARALLELISM must be >= 1"))
	}
	return errors.Join(errs...)
}

// Hasher hashes new passwords with its Params and verifies hashes made with any Params.
type Hasher struct {
	p     Params
	dummy string
}

// NewHasher returns a Hasher. p should pass Validate (config does it at startup).
func NewHasher(p Params) *Hasher {
	h := &Hasher{p: p}
	h.dummy, _ = h.Hash("dummy-password-for-timing")
	return h
}

// Hash returns the PHC string for plain with a fresh random salt.
func (h *Hasher) Hash(plain string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password: salt: %w", err)
	}
	key := argon2.IDKey([]byte(plain), salt, h.p.Iterations, h.p.MemoryKiB, h.p.Parallelism, keyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.p.MemoryKiB, h.p.Iterations, h.p.Parallelism, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether plain matches encoded, and whether encoded should be re-hashed because
// it was made with other parameters (do it after a successful login).
func (h *Hasher) Verify(plain, encoded string) (ok, needsRehash bool, err error) {
	p, salt, key, err := parse(encoded)
	if err != nil {
		return false, false, err
	}
	got := argon2.IDKey([]byte(plain), salt, p.Iterations, p.MemoryKiB, p.Parallelism, uint32(len(key))) //nolint:gosec // parse bounds len(key) to 16..64
	if subtle.ConstantTimeCompare(got, key) != 1 {
		return false, false, nil
	}
	return true, p != h.p, nil
}

// DummyVerify spends the same time as a real check. Login calls it when the email is unknown, so
// response time doesn't reveal which emails have accounts.
func (h *Hasher) DummyVerify(plain string) {
	_, _, _ = h.Verify(plain, h.dummy)
}

func parse(encoded string) (Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	// "", "argon2id", "v=19", "m=…,t=…,p=…", salt, hash
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return Params{}, nil, nil, ErrMalformed
	}
	var p Params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.MemoryKiB, &p.Iterations, &p.Parallelism); err != nil {
		return Params{}, nil, nil, ErrMalformed
	}
	if p.MemoryKiB == 0 || p.MemoryKiB > maxMemoryKiB || p.Iterations == 0 || p.Parallelism == 0 {
		return Params{}, nil, nil, ErrMalformed
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return Params{}, nil, nil, ErrMalformed
	}
	key, err := b64.DecodeString(parts[5])
	if err != nil || len(key) < 16 || len(key) > 64 {
		return Params{}, nil, nil, ErrMalformed
	}
	return p, salt, key, nil
}
