package testinfra

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// RabbitMQImage is the local RabbitMQ image with the delayed-message plugin, built from
// deploy/rabbitmq. It must match compose.yaml (a unit test checks it). `task test:int` and CI
// build it before the integration tests; it is never pulled from a registry.
const RabbitMQImage = "proptech-rabbitmq:4.2.9-delayed-4.2.0"

// RabbitMQ is a running broker for one test.
type RabbitMQ struct {
	// URL is an amqp:// URL reachable from the test process.
	URL string
}

// StartRabbitMQ starts RabbitMQ and removes it when t finishes. It fails t on error.
func StartRabbitMQ(t testing.TB) *RabbitMQ {
	t.Helper()
	ctx := context.Background()

	c, err := testcontainers.Run(ctx, RabbitMQImage,
		testcontainers.WithExposedPorts("5672/tcp"),
		testcontainers.WithEnv(map[string]string{"RABBITMQ_DEFAULT_USER": "test", "RABBITMQ_DEFAULT_PASS": "test"}),
		testcontainers.WithWaitStrategy(
			wait.ForLog("Server startup complete").WithStartupTimeout(2*time.Minute),
			wait.ForListeningPort("5672/tcp"),
		),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start rabbitmq (build the image first: task test:int does): %v", err)
	}
	endpoint, err := c.PortEndpoint(ctx, "5672/tcp", "")
	if err != nil {
		t.Fatalf("rabbitmq endpoint: %v", err)
	}
	return &RabbitMQ{URL: fmt.Sprintf("amqp://test:test@%s/", endpoint)}
}
