// Package scheduler runs periodic jobs in the worker (gocron). A Redis lock lets only one worker
// instance fire each run; a run just publishes a job message, so the work goes through the normal
// queue, retries and DLQ (ARCHITECTURE.md → Scheduled jobs).
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/go-co-op/gocron/v2"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

var discard = slog.New(slog.DiscardHandler)

// Scheduler wraps gocron with names, logging and the distributed lock.
type Scheduler struct {
	s     gocron.Scheduler
	log   *slog.Logger
	names map[string]bool
}

// New returns a stopped Scheduler that reads cron times in loc (Asia/Bangkok). locker may be nil
// (single instance, tests).
func New(loc *time.Location, locker gocron.Locker, log *slog.Logger) (*Scheduler, error) {
	opts := []gocron.SchedulerOption{gocron.WithLocation(loc), gocron.WithStopTimeout(10 * time.Second)}
	if locker != nil {
		opts = append(opts, gocron.WithDistributedLocker(locker))
	}
	s, err := gocron.NewScheduler(opts...)
	if err != nil {
		return nil, fmt.Errorf("new scheduler: %w", err)
	}
	return &Scheduler{s: s, log: log, names: map[string]bool{}}, nil
}

// Add runs fn on the cron spec: 5 fields ("0 3 * * *" = 03:00 daily) or 6 with seconds first.
// name is the lock key and log name; a run still going when the next is due is skipped.
func (s *Scheduler) Add(name, spec string, fn func(ctx context.Context) error) error {
	switch {
	case name == "":
		return errors.New("scheduled job needs a name")
	case fn == nil:
		return fmt.Errorf("scheduled job %s has no function", name)
	case s.names[name]:
		return fmt.Errorf("scheduled job %s is added twice", name)
	}
	task := func(ctx context.Context) {
		if err := fn(ctx); err != nil {
			s.log.ErrorContext(ctx, "scheduled job failed", "job", name, "error", err)
			return
		}
		s.log.InfoContext(ctx, "scheduled job ran", "job", name)
	}
	if _, err := s.s.NewJob(gocron.CronJob(spec, len(strings.Fields(spec)) == 6), gocron.NewTask(task),
		gocron.WithName(name), gocron.WithSingletonMode(gocron.LimitModeReschedule)); err != nil {
		return fmt.Errorf("scheduled job %s (%q): %w", name, spec, err)
	}
	s.names[name] = true
	return nil
}

// Start starts firing jobs.
func (s *Scheduler) Start() { s.s.Start() }

// Shutdown stops the scheduler and waits for running jobs.
func (s *Scheduler) Shutdown() error { return s.s.Shutdown() }

// JobPublisher publishes one message and waits for the confirm (mq.Publisher).
type JobPublisher interface {
	PublishMessage(ctx context.Context, exchange, key string, m mq.Message, headers amqp.Table) error
}

// PublishJob returns a scheduled function that sends job p to proptech.jobs. Ticks publish
// directly, not through the outbox: there is no data to commit with, and the next tick covers a
// failure (ARCHITECTURE.md → When to use the outbox).
func PublishJob(pub JobPublisher, c clock.Clock, p mq.Payload) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		m, err := mq.NewMessage(ids.New(), c.Now(), p)
		if err != nil {
			return err
		}
		return pub.PublishMessage(ctx, mq.ExchangeJobs, m.Type, m, nil)
	}
}
