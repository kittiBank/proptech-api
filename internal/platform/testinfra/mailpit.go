package testinfra

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// MailpitImage is the Mailpit image used by integration tests; it must match compose.yaml (a unit test checks it).
const MailpitImage = "axllent/mailpit:v1.34.1"

// Mailpit is a running Mailpit (SMTP + HTTP API) for one test.
type Mailpit struct {
	Host string
	// SMTPPort receives mail; APIURL is the HTTP API (http://host:port), e.g. APIURL + "/api/v1/messages".
	SMTPPort int
	APIURL   string
}

// StartMailpit starts Mailpit and removes it when t finishes. It fails t on error.
func StartMailpit(t testing.TB) *Mailpit {
	t.Helper()
	ctx := context.Background()

	c, err := testcontainers.Run(ctx, MailpitImage,
		testcontainers.WithExposedPorts("1025/tcp", "8025/tcp"),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/readyz").WithPort("8025/tcp").WithStartupTimeout(time.Minute),
			wait.ForListeningPort("1025/tcp"),
		),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start mailpit: %v", err)
	}
	host, err := c.Host(ctx)
	if err != nil {
		t.Fatalf("mailpit host: %v", err)
	}
	smtpPort, err := c.MappedPort(ctx, "1025/tcp")
	if err != nil {
		t.Fatalf("mailpit smtp port: %v", err)
	}
	api, err := c.PortEndpoint(ctx, "8025/tcp", "http")
	if err != nil {
		t.Fatalf("mailpit api: %v", err)
	}
	port, _ := strconv.Atoi(smtpPort.Port())
	return &Mailpit{Host: host, SMTPPort: port, APIURL: api}
}
