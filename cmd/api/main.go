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

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/integrations/devapi"
	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	oauthmock "github.com/kittiBank/proptech-api/internal/integrations/oauth/mock"
	"github.com/kittiBank/proptech-api/internal/integrations/sms"
	smsmock "github.com/kittiBank/proptech-api/internal/integrations/sms/mock"
	"github.com/kittiBank/proptech-api/internal/modules/catalog"
	"github.com/kittiBank/proptech-api/internal/modules/identity"
	"github.com/kittiBank/proptech-api/internal/modules/notification"
	"github.com/kittiBank/proptech-api/internal/modules/viewing"
	"github.com/kittiBank/proptech-api/internal/platform/apidocs"
	"github.com/kittiBank/proptech-api/internal/platform/apispec"
	"github.com/kittiBank/proptech-api/internal/platform/auth"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/crypto"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/health"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/middleware"
	"github.com/kittiBank/proptech-api/internal/platform/otp"
	"github.com/kittiBank/proptech-api/internal/platform/outbox"
	"github.com/kittiBank/proptech-api/internal/platform/password"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
	"github.com/kittiBank/proptech-api/internal/platform/redisx"
	"github.com/kittiBank/proptech-api/internal/platform/session"
	"github.com/kittiBank/proptech-api/internal/platform/storage"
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
// Postgres, Redis or the config of storage, encryption or integrations is broken, so the container
// restarts instead of serving 500s.
func run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	modes := cfg.Integrations.Modes()
	modes.Log(log)
	// Modules get the keyring with their tables (identity TOTP, messaging chat, trust KYC);
	// building it here fails fast on a bad ENCRYPTION_KEYS.
	if _, err := crypto.NewKeyring(cfg.Encryption.Keys, cfg.Encryption.ActiveKey); err != nil {
		return fmt.Errorf("encryption keys: %w", err)
	}
	store, err := storage.New(storageConfig(cfg.Storage))
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}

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

	rdb, err := redisx.Open(ctx, cfg.Redis.URL)
	if err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	defer func() { _ = rdb.Close() }()
	devOutbox, err := devoutbox.New(rdb, cfg.Dev.OutboxMax, cfg.Dev.OutboxTTL, clock.System())
	if err != nil {
		return err
	}

	oauthMocks, err := newOAuthMocks(modes, oauthmock.NewCodeStore(rdb, cfg.Dev.OAuthCodeTTL))
	if err != nil {
		return err
	}
	oauthAdapters := oauth.Adapters{}
	devOAuth := map[oauth.Provider]devapi.OAuthMock{}
	for p, m := range oauthMocks {
		oauthAdapters[p], devOAuth[p] = m, m
	}

	smsSender, otpTestCode, err := newSMS(modes, devOutbox)
	if err != nil {
		return err
	}

	clk := clock.System()
	sessions := session.NewStore(rdb, cfg.Session.Store(), clk)
	ipRule, loginRule, sendRule := cfg.Auth.Rules()
	identitySvc := identity.NewService(identity.Deps{
		Repo: identity.NewRepository(g), Tx: db.NewTxManager(g), Outbox: outbox.NewWriter(g, clk), Sessions: sessions,
		Hasher: password.NewHasher(cfg.Password.Params()), Limits: ratelimit.New(rdb, clk),
		OAuth: oauthAdapters, SMS: smsSender,
		OTP:         otp.New(rdb, otp.Config{TTL: cfg.Account.OTPTTL, MaxTries: cfg.Account.OTPMaxTries, TestCode: otpTestCode}),
		Files:       store,
		Preferences: notification.NewService(notification.NewRepository(g), notification.Defaults(cfg.Notification)),
		Clock:       clk,
	}, identity.Config{
		TermsVersion: cfg.Legal.TermsVersion, PrivacyVersion: cfg.Legal.PrivacyVersion,
		IPLimit: ipRule, LoginEmailLimit: loginRule, EmailSendLimit: sendRule,
		OTPSendLimit: cfg.Account.OTPSendRule(), OTPTTL: cfg.Account.OTPTTL, ExportLimit: cfg.Account.ExportRule(),
		// The only public-read bucket; photos get their own prefix.
		AvatarBucket: cfg.Storage.Buckets.ListingPhotos, AvatarMaxBytes: cfg.Account.AvatarMaxBytes,
	})

	catalogSvc := catalog.NewService(catalog.Deps{
		Repo: catalog.NewRepository(g), People: identitySvc, Files: store, Clock: clk,
		Leads: viewing.NewLeadService(viewing.NewLeadRepository(g), clk), Limits: ratelimit.New(rdb, clk),
	}, catalog.Config{
		NearbyRadiusM: cfg.Catalog.NearbyRadiusM, WalkFactor: cfg.Catalog.WalkFactor,
		StationPageM: cfg.Catalog.StationPageM, StationSearchM: cfg.Catalog.StationSearchM, StationMax: cfg.Catalog.StationMax,
		PlacesRadiusM: cfg.Catalog.PlacesRadiusM, PlacesMax: cfg.Catalog.PlacesMax, EnquiryLimit: cfg.Catalog.EnquiryRule(),
		DefaultResponseMinutes: cfg.Catalog.DefaultResponseMinutes, DefaultLanguages: cfg.Catalog.DefaultLanguages,
		PhotoBucket: cfg.Storage.Buckets.ListingPhotos,
	})

	authMW := auth.New(sessions, identitySvc, cfg.Session.Cookies(), cfg.CORS.AllowedOrigins, log).
		SkipTokenCheck(identity.SessionStartPaths...)

	// MinIO is checked by /readyz, not at startup: the API can serve most reads without it.
	return serve(ctx, cfg, log, deps{
		checks:    []health.Checker{pgCheck, redisx.HealthCheck(rdb), storage.HealthCheck(store)},
		devOutbox: devOutbox,
		devOAuth:  devOAuth,
		auth:      authMW,
		identity:  identity.NewController(identitySvc, cfg.Session.Cookies(), cfg.Session.Store()),
		catalog:   catalog.NewController(catalogSvc),
	})
}

// newOAuthMocks returns the sign-in providers' mock adapters. Live adapters join here when they exist;
// until then the config refuses INTEGRATION_GOOGLE=live and INTEGRATION_LINE_LOGIN=live.
func newOAuthMocks(modes integrations.Modes, codes oauthmock.Codes) (map[oauth.Provider]*oauthmock.Provider, error) {
	out := map[oauth.Provider]*oauthmock.Provider{}
	for p, i := range map[oauth.Provider]integrations.Provider{oauth.Google: integrations.Google, oauth.LINE: integrations.LINELogin} {
		if modes[i] != integrations.ModeMock {
			return nil, fmt.Errorf("%s=%s: no adapter", i.EnvName(), modes[i])
		}
		m, err := oauthmock.New(p, codes)
		if err != nil {
			return nil, err
		}
		out[p] = m
	}
	return out, nil
}

// newSMS returns the SMS adapter and the OTP that always works with the mock ("" with a live one).
func newSMS(modes integrations.Modes, box *devoutbox.Store) (sms.Sender, string, error) {
	if m := modes[integrations.SMS]; m != integrations.ModeMock {
		return nil, "", fmt.Errorf("%s=%s: no adapter", integrations.SMS.EnvName(), m)
	}
	return smsmock.New(box), smsmock.TestCode, nil
}

// deps are what the router needs from the outside world. Module services join here as they're built.
type deps struct {
	// checks run on /readyz.
	checks    []health.Checker
	devOutbox devapi.Outbox
	devOAuth  map[oauth.Provider]devapi.OAuthMock
	// auth is the session + CSRF middleware; nil in router tests that need no sign-in.
	auth     *auth.Middleware
	identity *identity.Controller
	catalog  *catalog.Controller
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

// serve serves HTTP until ctx is cancelled, then shuts down gracefully within cfg.HTTP.ShutdownTimeout.
func serve(ctx context.Context, cfg config.Config, log *slog.Logger, d deps) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.HTTP.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.HTTP.Addr, err)
	}

	handler, err := newRouter(ctx, cfg, log, d)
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
// Order (CODE_RULES.md §8): RequestID → Logger → Recover → CORS → BodyLimit → MockTracking →
// Session → CSRF. Logger sits outside Recover so a recovered panic is logged as a 500.
// Rate limits are per route (identity service); RequireAuth/RequireRole per route group.
// Every api/openapi.yaml operation without a real handler answers 501 not_implemented.
func newRouter(ctx context.Context, cfg config.Config, log *slog.Logger, d deps) (http.Handler, error) {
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
		middleware.BodyLimit(cfg.HTTP.MaxBodyBytes, middleware.RouteLimit{
			Method: http.MethodPatch, Path: identity.ProfilePath, MaxBytes: cfg.Account.ProfileBodyBytes(cfg.HTTP.MaxBodyBytes),
		}),
		middleware.MockTracking,
	)
	if d.auth != nil {
		r.Use(d.auth.Session, d.auth.CSRF)
	}
	r.NotFound(httpx.NotFound)
	r.MethodNotAllowed(httpx.MethodNotAllowed)

	hh := health.NewHandler(log, cfg.ReadinessTimeout, d.checks...)
	r.Get("/healthz", hh.Live)
	r.Get("/readyz", hh.Ready)
	apidocs.Register(r, cfg.DocsEnabled)
	devapi.Register(r, cfg.Dev.EndpointsEnabled, devapi.Deps{
		Outbox: d.devOutbox, OAuth: d.devOAuth, RedirectOrigins: cfg.CORS.AllowedOrigins,
	})
	if d.identity != nil {
		identity.Routes(r, d.identity)
	}
	if d.catalog != nil {
		catalog.Routes(r, d.catalog)
	}

	// Module routes go above this line.
	spec.RegisterUnimplemented(r, log)
	return r, nil
}
