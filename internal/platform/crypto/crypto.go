// Package crypto encrypts sensitive fields (chat text, TOTP secrets, ID numbers) with AES-256-GCM
// before they are saved. Keys come from env as a keyring, so they can rotate: new data uses the
// active key, old data decrypts with the key id stored next to it.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// KeySize is the AES-256 key length in bytes.
const KeySize = 32

// NonceSize is the GCM nonce length in bytes (random per encryption).
const NonceSize = 12

// ErrUnknownKey means the ciphertext names a key id the keyring doesn't hold (a removed key).
var ErrUnknownKey = errors.New("crypto: unknown key id")

// ErrDecrypt means the ciphertext, nonce or associated data don't match: tampered or wrong purpose.
var ErrDecrypt = errors.New("crypto: decrypt failed")

// Sealed is an encrypted value as stored in the database: `*_ciphertext`, `*_nonce`, `key_id`.
type Sealed struct {
	Ciphertext []byte
	Nonce      []byte
	KeyID      string
}

// String keeps the bytes out of logs and error messages.
func (s Sealed) String() string { return fmt.Sprintf("crypto.Sealed{key_id=%s}", s.KeyID) }

// Keyring holds every key that may still decrypt data, and the one new data is encrypted with.
type Keyring struct {
	aeads  map[string]cipher.AEAD
	active string
}

// NewKeyring parses keys ("id:base64key,id2:base64key2", each key 32 bytes) and selects active.
// Errors never quote key material.
func NewKeyring(keys, active string) (*Keyring, error) {
	k := &Keyring{aeads: map[string]cipher.AEAD{}, active: strings.TrimSpace(active)}
	for i, entry := range strings.Split(keys, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		id, b64, ok := strings.Cut(entry, ":")
		id = strings.TrimSpace(id)
		if !ok || id == "" || strings.ContainsAny(id, " \t") {
			return nil, fmt.Errorf("key %d: want id:base64key with an id without spaces", i+1)
		}
		if _, dup := k.aeads[id]; dup {
			return nil, fmt.Errorf("key %q listed twice", id)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
		if err != nil {
			return nil, fmt.Errorf("key %q: not valid base64", id)
		}
		if len(raw) != KeySize {
			return nil, fmt.Errorf("key %q: want %d bytes, got %d", id, KeySize, len(raw))
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", id, err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", id, err)
		}
		k.aeads[id] = aead
	}
	if len(k.aeads) == 0 {
		return nil, errors.New("no keys")
	}
	if _, ok := k.aeads[k.active]; !ok {
		return nil, fmt.Errorf("active key %q is not in the key list", k.active)
	}
	return k, nil
}

// ActiveKeyID is the key id new data is encrypted with.
func (k *Keyring) ActiveKeyID() string { return k.active }

// Encrypt seals plaintext with the active key and a fresh random nonce. aad binds the ciphertext to
// its purpose and row (e.g. "chat.message:<id>"): the same aad is needed to decrypt.
func (k *Keyring) Encrypt(plaintext, aad []byte) (Sealed, error) {
	nonce := make([]byte, NonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return Sealed{}, fmt.Errorf("crypto: nonce: %w", err)
	}
	ct := k.aeads[k.active].Seal(nil, nonce, plaintext, aad)
	return Sealed{Ciphertext: ct, Nonce: nonce, KeyID: k.active}, nil
}

// Decrypt opens s with the key it names and the same aad it was sealed with.
func (k *Keyring) Decrypt(s Sealed, aad []byte) ([]byte, error) {
	aead, ok := k.aeads[s.KeyID]
	if !ok {
		return nil, ErrUnknownKey
	}
	if len(s.Nonce) != NonceSize {
		return nil, ErrDecrypt
	}
	pt, err := aead.Open(nil, s.Nonce, s.Ciphertext, aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}
