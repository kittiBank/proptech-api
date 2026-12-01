// Package testinfra starts real dependencies in Docker (testcontainers-go) for integration tests.
package testinfra

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// PostgresImage is the PostGIS image used by integration tests; it must match compose.yaml (a unit test checks it).
const PostgresImage = "imresamu/postgis:18-3.6"

// Test-only credentials for throwaway containers; never used outside tests.
const (
	pgUser     = "test"
	pgPassword = "test"
	pgDB       = "test"
)

// Postgres is a running PostGIS container for one test (or package).
type Postgres struct {
	// DSN is a connection string reachable from the test process.
	DSN       string
	container *postgres.PostgresContainer
}

// StartPostgres starts a PostGIS container and removes it when t finishes. It fails t on error.
func StartPostgres(t testing.TB) *Postgres {
	t.Helper()
	ctx := context.Background()

	c, err := postgres.Run(ctx, PostgresImage,
		postgres.WithUsername(pgUser),
		postgres.WithPassword(pgPassword),
		postgres.WithDatabase(pgDB),
		postgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}

	dsn, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres dsn: %v", err)
	}
	return &Postgres{DSN: dsn, container: c}
}

// Exec runs one SQL statement with psql inside the container and returns its trimmed output.
// It lets tests check the server before a Go DB driver is wired in.
func (p *Postgres) Exec(ctx context.Context, sql string) (string, error) {
	code, r, err := p.container.Exec(ctx,
		[]string{"psql", "-U", pgUser, "-d", pgDB, "-tA", "-v", "ON_ERROR_STOP=1", "-c", sql},
		tcexec.Multiplexed(),
	)
	if err != nil {
		return "", fmt.Errorf("exec psql: %w", err)
	}
	var out bytes.Buffer
	if _, err := io.Copy(&out, r); err != nil {
		return "", fmt.Errorf("read psql output: %w", err)
	}
	if code != 0 {
		return "", fmt.Errorf("psql exit %d: %s", code, strings.TrimSpace(out.String()))
	}
	return strings.TrimSpace(out.String()), nil
}
