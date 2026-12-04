// Command api runs the PropertyHub HTTP API.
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
	"syscall"

	"github.com/go-chi/chi/v5"

	"github.com/kittiBank/proptech-api/internal/platform/apidocs"
	"github.com/kittiBank/proptech-api/internal/platform/apispec"
	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/health"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/middleware"
)

func main() {
	cfg, err := config.Load()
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
		log.Error("api stopped with error", "error", err)
		os.Exit(1)
	}
}

// run connects to the dependencies, then serves until ctx is cancelled. It fails fast when
// Postgres is unreachable, so the container restarts instead of serving 500s.
func run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	g, err := db.Open(ctx, cfg.DB, "api", log)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer func() {
		if err := db.Close(g); err != nil {
			log.Error("close database", "error", err)
		}
	}()
	pgCheck, err := db.HealthCheck(g)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	return serve(ctx, cfg, log, pgCheck)
}

// serve serves HTTP until ctx is cancelled, then shuts down gracefully within cfg.HTTP.ShutdownTimeout.
// checks are the /readyz dependency checks.
func serve(ctx context.Context, cfg config.Config, log *slog.Logger, checks ...health.Checker) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.HTTP.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.HTTP.Addr, err)
	}

	handler, err := newRouter(ctx, cfg, log, checks...)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("router: %w", err)
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
		BaseContext:       func(net.Listener) context.Context { return logger.WithLogger(context.Background(), log) },
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", ln.Addr().String(), "env", cfg.AppEnv)
		errCh <- srv.Serve(ln)
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	log.Info("api shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.HTTP.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	log.Info("api stopped")
	return nil
}

// newRouter wires the middleware chain and all routes.
//
// Order (CODE_RULES.md §8): RequestID → Logger → Recover → CORS → BodyLimit → MockTracking.
// Logger sits outside Recover so a recovered panic is logged as a 500.
// Rate limit, session, CSRF and RequireAuth/RequireRole are added with identity (BE-10).
// Every api/openapi.yaml operation without a real handler answers 501 not_implemented.
// checks run on /readyz.
func newRouter(ctx context.Context, cfg config.Config, log *slog.Logger, checks ...health.Checker) (http.Handler, error) {
	spec, err := apispec.Load(ctx)
	if err != nil {
		return nil, err
	}
	cors, err := middleware.CORS(middleware.CORSOptions{
		AllowedOrigins: cfg.CORS.AllowedOrigins,
		MaxAge:         cfg.CORS.MaxAge,
	})
	if err != nil {
		return nil, err
	}

	r := chi.NewRouter()
	r.Use(
		middleware.RequestID,
		middleware.Logger(log, "/healthz", "/readyz"),
		middleware.Recover,
		cors,
		middleware.BodyLimit(cfg.HTTP.MaxBodyBytes),
		middleware.MockTracking,
	)
	r.NotFound(httpx.NotFound)
	r.MethodNotAllowed(httpx.MethodNotAllowed)

	// TODO(#9): add the MinIO readiness check with its client; Redis comes with sessions (#10).
	hh := health.NewHandler(log, cfg.ReadinessTimeout, checks...)
	r.Get("/healthz", hh.Live)
	r.Get("/readyz", hh.Ready)
	apidocs.Register(r, cfg.DocsEnabled)

	// Module routes go above this line.
	spec.RegisterUnimplemented(r, log)
	return r, nil
}
