//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/storage"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

var buckets = storage.Buckets{
	ListingPhotos: "listing-photos", KYC: "kyc-documents", Invoices: "invoices",
	Exports: "data-exports", Chat: "chat-attachments",
}

func newClient(t *testing.T, m *testinfra.MinIO, b storage.Buckets) *storage.Client {
	t.Helper()
	c, err := storage.New(storage.Config{
		Endpoint: m.Endpoint, PublicURL: "http://" + m.Endpoint,
		AccessKey: m.AccessKey, SecretKey: m.SecretKey, Region: "us-east-1", Buckets: b,
	})
	require.NoError(t, err)
	return c
}

func do(t *testing.T, method, url string, body []byte, header http.Header) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, bytes.NewReader(body))
	require.NoError(t, err)
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestStorage_presignedUploadAndDownload(t *testing.T) {
	m := testinfra.StartMinIO(t, "listing-photos:download", "kyc-documents", "invoices", "data-exports", "chat-attachments")
	c := newClient(t, m, buckets)
	ctx := t.Context()
	require.NoError(t, storage.HealthCheck(c).Check(ctx))

	// Browser uploads straight to storage.
	put, err := c.PresignPut(ctx, buckets.KYC, "users/u1/front.jpg", time.Minute)
	require.NoError(t, err)
	code, _ := do(t, http.MethodPut, put.String(), []byte("jpeg-bytes"), http.Header{"Content-Type": {"image/jpeg"}})
	require.Equal(t, http.StatusOK, code)

	// Confirm endpoint checks the object.
	info, err := c.Stat(ctx, buckets.KYC, "users/u1/front.jpg")
	require.NoError(t, err)
	assert.Equal(t, int64(10), info.Size)
	assert.Equal(t, "image/jpeg", info.ContentType)

	// Private bucket: anonymous read refused, presigned read works.
	code, _ = do(t, http.MethodGet, "http://"+m.Endpoint+"/kyc-documents/users/u1/front.jpg", nil, nil)
	assert.Equal(t, http.StatusForbidden, code)
	get, err := c.PresignGet(ctx, buckets.KYC, "users/u1/front.jpg", time.Minute)
	require.NoError(t, err)
	code, body := do(t, http.MethodGet, get.String(), nil, nil)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "jpeg-bytes", string(body))

	// A tampered signature is refused.
	q := get.Query()
	q.Set("X-Amz-Expires", "604800")
	get.RawQuery = q.Encode()
	code, _ = do(t, http.MethodGet, get.String(), nil, nil)
	assert.Equal(t, http.StatusForbidden, code)
}

func TestStorage_putGetRemove(t *testing.T) {
	m := testinfra.StartMinIO(t, "listing-photos:download", "kyc-documents", "invoices", "data-exports", "chat-attachments")
	c := newClient(t, m, buckets)
	ctx := t.Context()

	data := []byte("%PDF-1.7 invoice")
	require.NoError(t, c.Put(ctx, buckets.Invoices, "2026/12/INV-1.pdf", bytes.NewReader(data), int64(len(data)), "application/pdf"))
	rc, err := c.Get(ctx, buckets.Invoices, "2026/12/INV-1.pdf")
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, data, got)

	// Public-read bucket: the plain URL works.
	require.NoError(t, c.Put(ctx, buckets.ListingPhotos, "thumbs/p1.jpg", bytes.NewReader([]byte("img")), 3, "image/jpeg"))
	code, body := do(t, http.MethodGet, c.PublicObjectURL(buckets.ListingPhotos, "thumbs/p1.jpg"), nil, nil)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "img", string(body))

	require.NoError(t, c.Remove(ctx, buckets.Invoices, "2026/12/INV-1.pdf"))
	_, err = c.Stat(ctx, buckets.Invoices, "2026/12/INV-1.pdf")
	assert.ErrorIs(t, err, storage.ErrNotFound)
	_, err = c.Get(ctx, buckets.Invoices, "2026/12/INV-1.pdf")
	assert.ErrorIs(t, err, storage.ErrNotFound)
	assert.NoError(t, c.Remove(ctx, buckets.Invoices, "2026/12/INV-1.pdf"), "removing twice is fine")
}

func TestStorage_healthCheckFailsOnMissingBucket(t *testing.T) {
	m := testinfra.StartMinIO(t, "listing-photos", "kyc-documents", "invoices", "data-exports") // no chat bucket
	c := newClient(t, m, buckets)
	assert.ErrorContains(t, storage.HealthCheck(c).Check(t.Context()), "chat-attachments")

	down := newClient(t, &testinfra.MinIO{Endpoint: "127.0.0.1:1", AccessKey: "a", SecretKey: "b"}, buckets)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	assert.Error(t, storage.HealthCheck(down).Check(ctx))
}
