package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testConfig() Config {
	return Config{
		// Nothing listens on these: presigning must work offline.
		Endpoint:  "127.0.0.1:1",
		PublicURL: "http://localhost:9000",
		AccessKey: "proptech", SecretKey: "s3cret-key", Region: "us-east-1",
		Buckets: Buckets{
			ListingPhotos: "listing-photos", KYC: "kyc-documents", Invoices: "invoices",
			Exports: "data-exports", Chat: "chat-attachments",
		},
	}
}

func mustClient(t *testing.T) *Client {
	t.Helper()
	c, err := New(testConfig())
	require.NoError(t, err)
	return c
}

func TestPresignPut_usesPublicHostOffline(t *testing.T) {
	c := mustClient(t)
	u, err := c.PresignPut(t.Context(), c.Buckets().ListingPhotos, "originals/01JABC.jpg", 15*time.Minute)
	require.NoError(t, err)

	assert.Equal(t, "http", u.Scheme)
	assert.Equal(t, "localhost:9000", u.Host, "the browser uploads to the public host, not the internal one")
	assert.Equal(t, "/listing-photos/originals/01JABC.jpg", u.Path)
	q := u.Query()
	assert.Equal(t, "900", q.Get("X-Amz-Expires"))
	assert.Contains(t, q.Get("X-Amz-Credential"), "/us-east-1/s3/")
	assert.NotEmpty(t, q.Get("X-Amz-Signature"))
	assert.NotContains(t, u.String(), "s3cret-key")
}

func TestPresignGet_ttl(t *testing.T) {
	c := mustClient(t)
	u, err := c.PresignGet(t.Context(), c.Buckets().KYC, "users/1/front.jpg", 5*time.Minute)
	require.NoError(t, err)
	assert.Equal(t, "300", u.Query().Get("X-Amz-Expires"))
}

func TestPresign_rejectsBadInput(t *testing.T) {
	c := mustClient(t)
	for name, tc := range map[string]struct {
		bucket, key string
		ttl         time.Duration
	}{
		"unknown bucket":  {"other", "a.jpg", time.Minute},
		"empty key":       {"invoices", "", time.Minute},
		"leading slash":   {"invoices", "/a.jpg", time.Minute},
		"dot segment":     {"invoices", "a/../b.jpg", time.Minute},
		"zero ttl":        {"invoices", "a.jpg", 0},
		"ttl over 7 days": {"invoices", "a.jpg", 8 * 24 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := c.PresignGet(t.Context(), tc.bucket, tc.key, tc.ttl)
			assert.Error(t, err)
			_, err = c.PresignPut(t.Context(), tc.bucket, tc.key, tc.ttl)
			assert.Error(t, err)
		})
	}
}

func TestPublicObjectURL(t *testing.T) {
	c := mustClient(t)
	assert.Equal(t, "http://localhost:9000/listing-photos/thumbs/01J%20A.jpg",
		c.PublicObjectURL(c.Buckets().ListingPhotos, "thumbs/01J A.jpg"))
}

func TestNew_invalidConfig(t *testing.T) {
	for name, mutate := range map[string]func(*Config){
		"no endpoint":        func(c *Config) { c.Endpoint = "" },
		"endpoint has slash": func(c *Config) { c.Endpoint = "http://minio:9000" },
		"bad public url":     func(c *Config) { c.PublicURL = "localhost:9000" },
		"public url path":    func(c *Config) { c.PublicURL = "http://localhost:9000/files" },
		"no access key":      func(c *Config) { c.AccessKey = "" },
		"no secret key":      func(c *Config) { c.SecretKey = "" },
		"no region":          func(c *Config) { c.Region = "" },
		"missing bucket":     func(c *Config) { c.Buckets.Chat = "" },
		"duplicate bucket":   func(c *Config) { c.Buckets.Chat = c.Buckets.KYC },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := testConfig()
			mutate(&cfg)
			_, err := New(cfg)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "s3cret-key")
		})
	}
}
