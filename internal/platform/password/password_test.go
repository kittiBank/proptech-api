package password

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fast keeps tests quick; production values come from env.
var fast = Params{MemoryKiB: 1024, Iterations: 1, Parallelism: 1}

func TestHashVerify(t *testing.T) {
	h := NewHasher(fast)
	enc, err := h.Hash("Password1")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(enc, "$argon2id$v=19$m=1024,t=1,p=1$"), enc)
	assert.NotContains(t, enc, "Password1")

	ok, rehash, err := h.Verify("Password1", enc)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.False(t, rehash)

	ok, _, err = h.Verify("password1", enc)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestHash_saltedPerCall(t *testing.T) {
	h := NewHasher(fast)
	a, _ := h.Hash("same")
	b, _ := h.Hash("same")
	assert.NotEqual(t, a, b)
}

func TestVerify_needsRehashWhenParamsChange(t *testing.T) {
	old, _ := NewHasher(fast).Hash("Password1")
	ok, rehash, err := NewHasher(Params{MemoryKiB: 2048, Iterations: 1, Parallelism: 1}).Verify("Password1", old)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.True(t, rehash)
}

func TestVerify_malformed(t *testing.T) {
	h := NewHasher(fast)
	for _, enc := range []string{"", "plain", "$argon2i$v=19$m=1024,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=18$m=1024,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2g", "$argon2id$v=19$m=x,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=1024,t=1,p=1$!!$aGFzaA", "$argon2id$v=19$m=99999999,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2g"} {
		ok, _, err := h.Verify("x", enc)
		assert.Error(t, err, enc)
		assert.False(t, ok)
	}
}

func TestDummyVerify_doesWork(t *testing.T) {
	h := NewHasher(fast)
	assert.NotPanics(t, func() { h.DummyVerify("anything") })
}

func TestParams_Validate(t *testing.T) {
	assert.NoError(t, fast.Validate())
	assert.Error(t, Params{MemoryKiB: 8, Iterations: 1, Parallelism: 1}.Validate())
	assert.Error(t, Params{MemoryKiB: 1024, Iterations: 0, Parallelism: 1}.Validate())
	assert.Error(t, Params{MemoryKiB: 1024, Iterations: 1, Parallelism: 0}.Validate())
}
