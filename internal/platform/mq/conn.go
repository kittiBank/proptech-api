package mq

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kittiBank/proptech-api/internal/platform/health"
)

// Dial connects to RabbitMQ. app names the connection in the management UI (proptech-worker).
func Dial(rawURL, app string) (*amqp.Connection, error) {
	// Only the scheme is ever reported: the URL holds the password.
	if u, err := url.Parse(rawURL); err != nil || (u.Scheme != "amqp" && u.Scheme != "amqps") {
		return nil, errors.New("rabbitmq url: want amqp:// or amqps://")
	}
	props := amqp.NewConnectionProperties()
	props.SetClientConnectionName("proptech-" + app)
	conn, err := amqp.DialConfig(rawURL, amqp.Config{Properties: props, Heartbeat: 10 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("dial rabbitmq: %w", err)
	}
	return conn, nil
}

// HealthCheck returns the /readyz check for the RabbitMQ connection.
func HealthCheck(conn *amqp.Connection) health.Checker {
	return health.CheckFunc("rabbitmq", func(context.Context) error {
		if conn.IsClosed() {
			return errors.New("connection closed")
		}
		return nil
	})
}

// Publisher publishes with publisher confirms on its own channel: Publish returns only after
// RabbitMQ has taken the message. Safe for concurrent use (publishes are serialised).
type Publisher struct {
	mu sync.Mutex
	ch *amqp.Channel
}

// NewPublisher opens a confirm-mode channel on conn. Close it with Close.
func NewPublisher(conn *amqp.Connection) (*Publisher, error) {
	ch, err := conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("open publish channel: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("confirm mode: %w", err)
	}
	return &Publisher{ch: ch}, nil
}

// Publish sends msg to exchange with key and waits for the broker's confirm (or ctx).
func (p *Publisher) Publish(ctx context.Context, exchange, key string, msg amqp.Publishing) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	dc, err := p.ch.PublishWithDeferredConfirmWithContext(ctx, exchange, key, false, false, msg)
	if err != nil {
		return fmt.Errorf("publish %s to %s: %w", key, exchange, err)
	}
	ok, err := dc.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("confirm %s to %s: %w", key, exchange, err)
	}
	if !ok {
		return fmt.Errorf("publish %s to %s: broker nacked", key, exchange)
	}
	return nil
}

// PublishMessage sends m with headers and waits for the confirm.
func (p *Publisher) PublishMessage(ctx context.Context, exchange, key string, m Message, headers amqp.Table) error {
	pub, err := m.Publishing(headers)
	if err != nil {
		return err
	}
	return p.Publish(ctx, exchange, key, pub)
}

// Close closes the publish channel.
func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ch.Close()
}
