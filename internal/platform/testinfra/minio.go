package testinfra

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// MinIOImage is the MinIO image used by integration tests; it must match compose.yaml (a unit test checks it).
const MinIOImage = "bitnamilegacy/minio:2025.7.23"

// MinIO is a running MinIO for one test.
type MinIO struct {
	// Endpoint is host:port reachable from the test process.
	Endpoint  string
	AccessKey string
	SecretKey string
}

// StartMinIO starts MinIO with buckets created (bitnami syntax: "name" or "name:download" for
// public-read) and removes it when t finishes. It fails t on error.
func StartMinIO(t testing.TB, buckets ...string) *MinIO {
	t.Helper()
	ctx := context.Background()
	m := &MinIO{AccessKey: "testuser", SecretKey: "testpassword"}

	c, err := testcontainers.Run(ctx, MinIOImage,
		testcontainers.WithExposedPorts("9000/tcp"),
		testcontainers.WithEnv(map[string]string{
			"MINIO_ROOT_USER":       m.AccessKey,
			"MINIO_ROOT_PASSWORD":   m.SecretKey,
			"MINIO_DEFAULT_BUCKETS": strings.Join(buckets, ","),
		}),
		testcontainers.WithWaitStrategy(
			// Bitnami creates the buckets on a temporary server, then logs this and starts the real one.
			wait.ForLog("** Starting MinIO **").WithStartupTimeout(2*time.Minute),
			wait.ForHTTP("/minio/health/live").WithPort("9000/tcp"),
		),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start minio: %v", err)
	}
	m.Endpoint, err = c.PortEndpoint(ctx, "9000/tcp", "")
	if err != nil {
		t.Fatalf("minio endpoint: %v", err)
	}
	return m
}
