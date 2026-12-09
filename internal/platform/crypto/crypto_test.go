package crypto

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// key returns a base64 32-byte key filled with b.
func key(b byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, KeySize))
}

func mustKeyring(t *testing.T, keys, active string) *Keyring {
	t.Helper()
	k, err := NewKeyring(keys, active)
	require.NoError(t, err)
	return k
}

func TestKeyring_roundTrip(t *testing.T) {
	k := mustKeyring(t, "k1:"+key(1), "k1")
	aad := []byte("chat.message:01JABC")

	s, err := k.Encrypt([]byte("สวัสดีครับ"), aad)
	require.NoError(t, err)
	assert.Equal(t, "k1", s.KeyID)
	assert.Len(t, s.Nonce, NonceSize)
	assert.NotContains(t, string(s.Ciphertext), "สวัสดี")

	got, err := k.Decrypt(s, aad)
	require.NoError(t, err)
	assert.Equal(t, "สวัสดีครับ", string(got))
}

func TestKeyring_freshNonceEveryTime(t *testing.T) {
	k := mustKeyring(t, "k1:"+key(1), "k1")
	a, err := k.Encrypt([]byte("same"), nil)
	require.NoError(t, err)
	b, err := k.Encrypt([]byte("same"), nil)
	require.NoError(t, err)
	assert.NotEqual(t, a.Nonce, b.Nonce)
	assert.NotEqual(t, a.Ciphertext, b.Ciphertext)
}

func TestKeyring_wrongAADFails(t *testing.T) {
	k := mustKeyring(t, "k1:"+key(1), "k1")
	s, err := k.Encrypt([]byte("secret"), []byte("chat.message:1"))
	require.NoError(t, err)

	_, err = k.Decrypt(s, []byte("identity.totp:1"))
	assert.ErrorIs(t, err, ErrDecrypt, "a ciphertext is bound to its purpose")
}

func TestKeyring_tamperedFails(t *testing.T) {
	k := mustKeyring(t, "k1:"+key(1), "k1")
	s, err := k.Encrypt([]byte("secret"), nil)
	require.NoError(t, err)
	s.Ciphertext[0] ^= 0xff

	_, err = k.Decrypt(s, nil)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestKeyring_rotation(t *testing.T) {
	old := mustKeyring(t, "k1:"+key(1), "k1")
	s, err := old.Encrypt([]byte("old message"), nil)
	require.NoError(t, err)

	rotated := mustKeyring(t, "k1:"+key(1)+",k2:"+key(2), "k2")
	got, err := rotated.Decrypt(s, nil)
	require.NoError(t, err, "old ciphertexts still decrypt with their key id")
	assert.Equal(t, "old message", string(got))

	s2, err := rotated.Encrypt([]byte("new"), nil)
	require.NoError(t, err)
	assert.Equal(t, "k2", s2.KeyID, "new data uses the active key")
}

func TestKeyring_unknownKeyID(t *testing.T) {
	k := mustKeyring(t, "k1:"+key(1), "k1")
	_, err := k.Decrypt(Sealed{KeyID: "gone", Nonce: make([]byte, NonceSize), Ciphertext: []byte("x")}, nil)
	assert.ErrorIs(t, err, ErrUnknownKey)
}

func TestKeyring_badNonceSize(t *testing.T) {
	k := mustKeyring(t, "k1:"+key(1), "k1")
	_, err := k.Decrypt(Sealed{KeyID: "k1", Nonce: []byte("short"), Ciphertext: []byte("x")}, nil)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestNewKeyring_invalid(t *testing.T) {
	secret := key(7)
	for name, tc := range map[string]struct{ keys, active string }{
		"empty":          {"", "k1"},
		"no colon":       {secret, "k1"},
		"empty id":       {":" + secret, ""},
		"bad base64":     {"k1:!!notbase64!!", "k1"},
		"short key":      {"k1:" + base64.StdEncoding.EncodeToString([]byte("short")), "k1"},
		"duplicate id":   {"k1:" + secret + ",k1:" + key(8), "k1"},
		"active missing": {"k1:" + secret, "k2"},
		"active empty":   {"k1:" + secret, ""},
		"id with space":  {"k 1:" + secret, "k 1"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewKeyring(tc.keys, tc.active)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), secret, "key material never appears in errors")
			assert.NotContains(t, err.Error(), strings.TrimRight(secret, "="))
		})
	}
}

func TestNewKeyring_trimsSpaces(t *testing.T) {
	k := mustKeyring(t, " k1:"+key(1)+" , k2:"+key(2)+" ", "k2")
	assert.Equal(t, "k2", k.ActiveKeyID())
}

func TestSealed_String_hidesBytes(t *testing.T) {
	s := Sealed{KeyID: "k1", Nonce: []byte("nonce"), Ciphertext: []byte("cipher")}
	assert.NotContains(t, s.String(), "cipher")
}
