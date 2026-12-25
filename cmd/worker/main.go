// Command worker runs the background side of PropertyHub: the outbox relay, the RabbitMQ
// consumers and the scheduler, plus /healthz and /readyz for the container healthcheck.
//
// Reads APP_ENV, LOG_*, DB_*, RABBITMQ_*, REDIS_*, OUTBOX_*, PROCESSED_MESSAGES_*, SCHEDULER_*,
// SMTP_*, STORAGE_*, INTEGRATION_*, AUTH_*, ACCOUNT_*, NOTIFICATION_DEFAULT_*, WEB_URL, WORKER_HTTP_ADDR (config.LoadWorker). Run it with `task worker`.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"
	_ "time/tzdata" // SCHEDULER_TIMEZONE works in the distroless image too

	"github.com/go-co-op/gocron/v2"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/modules/catalog"
	"github.com/kittiBank/proptech-api/internal/modules/identity"
	"github.com/kittiBank/proptech-api/internal/modules/notification"
	"github.com/kittiBank/proptech-api/internal/modules/viewing"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/health"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/mail"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
	"github.com/kittiBank/proptech-api/internal/platform/outbox"
	"github.com/kittiBank/proptech-api/internal/platform/redisx"
	"github.com/kittiBank/proptech-api/internal/platform/scheduler"
	"github.com/kittiBank/proptech-api/internal/platform/storage"
)

func main() {
	// `worker healthcheck` is the Compose healthcheck: the image has no shell or curl.
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		if err := healthcheck(context.Background(), os.Getenv("WORKER_HTTP_ADDR")); err != nil {
			fmt.Fprintln(os.Stderr, "healthcheck:", err)
			os.Exit(1)
		}
		return
	}
	cfg, err := config.LoadWorker()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	log, err := logger.New(os.Stdout, cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		fmt.Fprintln(os.Stderr, "logger:", err)
		os.Exit(1)
	}
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, cfg, log)
	stop()
	if err != nil {
		log.Error("worker stopped with error", "error", err)
		os.Exit(1)
	}
}

// run connects to Postgres, RabbitMQ and Redis, then works until ctx is cancelled. It fails fast
// when one is unreachable or the RabbitMQ connection drops: the container restarts and reconnects.
func run(ctx context.Context, cfg config.Worker, log *slog.Logger) error {
	cfg.Integrations.Modes().Log(log)
	sender, err := mail.New(mailConfig(cfg.SMTP), clock.System())
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	store, err := storage.New(storageConfig(cfg.Storage))
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}

	g, err := db.Open(ctx, cfg.DB, "worker", log)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer func() { _ = db.Close(g) }()
	pgCheck, err := db.HealthCheck(g)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}

	conn, err := mq.Dial(cfg.RabbitMQ.URL, "worker")
	if err != nil {
		return fmt.Errorf("rabbitmq: %w", err)
	}
	defer func() { _ = conn.Close() }()

	rdb, err := redisx.Open(ctx, cfg.Redis.URL)
	if err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	defer func() { _ = rdb.Close() }()

	return work(ctx, cfg, log, g, conn, rdb, sender, store, pgCheck, mq.HealthCheck(conn), redisx.HealthCheck(rdb))
}

// mailConfig maps the env config to the mail package's config.
func mailConfig(s config.SMTP) mail.Config {
	return mail.Config{
		Host: s.Host, Port: s.Port, Username: s.Username, Password: s.Password,
		From: s.From, TLS: s.TLS, Timeout: s.Timeout,
	}
}

// storageConfig maps the env config to the storage package's config.
func storageConfig(s config.Storage) storage.Config {
	return storage.Config{
		Endpoint: s.Endpoint, UseSSL: s.UseSSL, PublicURL: s.PublicURL,
		AccessKey: s.AccessKey, SecretKey: s.SecretKey, Region: s.Region,
		Buckets: storage.Buckets{
			ListingPhotos: s.Buckets.ListingPhotos, KYC: s.Buckets.KYC, Invoices: s.Buckets.Invoices,
			Exports: s.Buckets.Exports, Chat: s.Buckets.Chat,
		},
	}
}

// consumers lists every queue the worker consumes. Module consumers go here (CODE_RULES §1: each
// module's consumers.go), next to the platform cleanup jobs.
func consumers(cleaner *outbox.Cleaner, identityMailer *identity.Mailer, privacy *identity.Privacy, listings *catalog.UserListings) []mq.Consumer {
	return slices.Concat(
		cleaner.Consumers(),
		identityMailer.Consumers(),
		privacy.Consumers(),
		listings.Consumers(),
	)
}

// newScheduler registers the periodic jobs; each tick only publishes a job message.
func newScheduler(cfg config.Worker, rdb *redis.Client, pub scheduler.JobPublisher, log *slog.Logger) (*scheduler.Scheduler, error) {
	// No Redis (tests): no distributed lock.
	var locker gocron.Locker
	if rdb != nil {
		locker = scheduler.NewRedisLocker(rdb, cfg.Scheduler.LockTTL)
	}
	s, err := scheduler.New(cfg.Scheduler.Location, locker, log)
	if err != nil {
		return nil, err
	}
	clk := clock.System()
	err = errors.Join(
		s.Add(outbox.CleanupOutbox{}.MessageType(), cfg.Outbox.CleanupCron, scheduler.PublishJob(pub, clk, outbox.CleanupOutbox{})),
		s.Add(outbox.CleanupProcessed{}.MessageType(), cfg.ProcessedMessages.CleanupCron, scheduler.PublishJob(pub, clk, outbox.CleanupProcessed{})),
		s.Add(identity.SweepClosedAccounts{}.MessageType(), cfg.Account.DeleteSweepCron, scheduler.PublishJob(pub, clk, identity.SweepClosedAccounts{})),
	)
	if err != nil {
		_ = s.Shutdown()
		return nil, err
	}
	return s, nil
}

// work declares the topology, then runs the relay, the consumers, the scheduler and the health
// server until ctx is cancelled or one of them fails.
func work(ctx context.Context, cfg config.Worker, log *slog.Logger, g *gorm.DB, conn *amqp.Connection,
	rdb *redis.Client, sender mail.Sender, store *storage.Client, checks ...health.Checker) error {
	clk := clock.System()
	day := 24 * time.Hour
	cleaner := outbox.NewCleaner(g, clk,
		time.Duration(cfg.Outbox.RetentionDays)*day, time.Duration(cfg.ProcessedMessages.RetentionDays)*day)
	identityCfg := identity.Config{
		VerifyTokenTTL: cfg.Auth.VerifyTokenTTL, ResetTokenTTL: cfg.Auth.ResetTokenTTL, WebURL: cfg.WebURL,
		AvatarBucket: cfg.Storage.Buckets.ListingPhotos, ExportBucket: cfg.Storage.Buckets.Exports,
		ExportLinkTTL: cfg.Account.ExportLinkTTL, DeleteGrace: time.Duration(cfg.Account.DeleteGraceDays) * day,
	}
	identityRepo := identity.NewRepository(g)
	mailer := identity.NewMailer(identityRepo, sender, clk, identityCfg)
	// Every module that keeps personal data joins this list (PDPA export and erasure).
	listings := catalog.NewUserListings(catalog.NewRepository(g), clk)
	owners := []identity.DataOwner{
		listings,
		viewing.NewLeadService(viewing.NewLeadRepository(g), clk),
		notification.NewService(notification.NewRepository(g), notification.Defaults(cfg.Notification)),
	}
	privacy := identity.NewPrivacy(identityRepo, outbox.NewWriter(g, clk), store, mailer, owners, clk, identityCfg)
	cs := consumers(cleaner, mailer, privacy, listings)

	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("rabbitmq channel: %w", err)
	}
	if err := mq.Declare(ch, cs); err != nil {
		_ = ch.Close()
		return fmt.Errorf("declare topology: %w", err)
	}
	_ = ch.Close()

	pub, err := mq.NewPublisher(conn)
	if err != nil {
		return err
	}
	defer func() { _ = pub.Close() }()

	sched, err := newScheduler(cfg, rdb, pub, log)
	if err != nil {
		return err
	}
	relay := outbox.NewRelay(g, pub, clk,
		outbox.RelayConfig{Interval: cfg.Outbox.RelayInterval, BatchSize: cfg.Outbox.BatchSize}, log)
	runner := mq.NewRunner(conn, pub, outbox.NewInbox(g, clk), mq.RunnerConfig{
		Prefetch:       cfg.RabbitMQ.Prefetch,
		HandlerTimeout: cfg.RabbitMQ.HandlerTimeout,
		RetryDelays:    cfg.RabbitMQ.RetryDelays,
	}, log)

	eg, ctx := errgroup.WithContext(ctx)
	eg.Go(func() error { return relay.Run(ctx) })
	eg.Go(func() error { return runner.Run(ctx, cs) })
	eg.Go(func() error { return serveHealth(ctx, cfg, log, checks...) })
	eg.Go(func() error { return watchConnection(ctx, conn) })
	sched.Start()
	log.Info("worker started", "consumers", len(cs), "env", cfg.AppEnv)

	err = eg.Wait()
	if serr := sched.Shutdown(); serr != nil {
		log.Error("scheduler shutdown", "error", serr)
	}
	if err != nil {
		return err
	}
	log.Info("worker stopped")
	return nil
}

// watchConnection fails when the RabbitMQ connection drops, so the worker restarts and reconnects.
func watchConnection(ctx context.Context, conn *amqp.Connection) error {
	closed := conn.NotifyClose(make(chan *amqp.Error, 1))
	select {
	case <-ctx.Done():
		return nil
	case err := <-closed:
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("rabbitmq connection lost: %w", err)
	}
}

// serveHealth serves /healthz and /readyz on cfg.HTTPAddr until ctx is cancelled.
func serveHealth(ctx context.Context, cfg config.Worker, log *slog.Logger, checks ...health.Checker) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.HTTPAddr, err)
	}
	hh := health.NewHandler(log, cfg.ReadinessTimeout, checks...)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", hh.Live)
	mux.HandleFunc("GET /readyz", hh.Ready)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case err := <-errCh:
		return fmt.Errorf("health server: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Only probes connect here, so cutting off what is left loses nothing. Shutdown waits 5 s for a
		// connection that never sent a request, which can outlast the timeout.
		log.Warn("health server shutdown timed out, closing connections", "error", err)
		_ = srv.Close()
	}
	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("health server: %w", err)
	}
	return nil
}

// healthcheck asks the worker in this container (127.0.0.1, port from addr) for /readyz and fails unless 200.
func healthcheck(ctx context.Context, addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("WORKER_HTTP_ADDR %q: %w", addr, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Always loopback: only the port comes from our own env.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort("127.0.0.1", port)+"/readyz", nil) //nolint:gosec // loopback only

	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // loopback only
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("/readyz answered %d", resp.StatusCode)
	}
	return nil
}
