//go:build integration

package identity_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/db/seed/fixtures"
	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	oauthmock "github.com/kittiBank/proptech-api/internal/integrations/oauth/mock"
	smsmock "github.com/kittiBank/proptech-api/internal/integrations/sms/mock"
	"github.com/kittiBank/proptech-api/internal/modules/identity"
	"github.com/kittiBank/proptech-api/internal/modules/notification"
	"github.com/kittiBank/proptech-api/internal/platform/apispec"
	"github.com/kittiBank/proptech-api/internal/platform/auth"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/mail"
	"github.com/kittiBank/proptech-api/internal/platform/middleware"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
	"github.com/kittiBank/proptech-api/internal/platform/otp"
	"github.com/kittiBank/proptech-api/internal/platform/outbox"
	"github.com/kittiBank/proptech-api/internal/platform/password"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
	"github.com/kittiBank/proptech-api/internal/platform/redisx"
	"github.com/kittiBank/proptech-api/internal/platform/seed"
	"github.com/kittiBank/proptech-api/internal/platform/session"
	"github.com/kittiBank/proptech-api/internal/platform/storage"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

const webOrigin = "http://localhost:3000"

type env struct {
	t        *testing.T
	srv      *httptest.Server
	g        *gorm.DB
	contract *apispec.Contract
	mailer   *identity.Mailer
	privacy  *identity.Privacy
	files    *storage.Client
	outbox   *devoutbox.Store
	google   *oauthmock.Provider
	sender   *captureSender
}

type captureSender struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (c *captureSender) Send(_ context.Context, m mail.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, m)
	return nil
}

func (c *captureSender) last() mail.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sent[len(c.sent)-1]
}

func setup(t *testing.T) *env {
	t.Helper()
	g := testinfra.StartDB(t)
	rdb, err := redisx.Open(t.Context(), testinfra.StartRedis(t).URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })

	clk := clock.System()
	log := slog.New(slog.DiscardHandler)
	sessCfg := session.Config{Prefix: "sess", IdleTTL: time.Hour, RememberIdleTTL: 10 * time.Hour, MaxLifetime: 20 * time.Hour}
	cookies := session.Cookies{Name: "ph_session"}
	store := session.NewStore(rdb, sessCfg, clk)
	hasher := password.NewHasher(password.Params{MemoryKiB: 1024, Iterations: 1, Parallelism: 1})
	repo := identity.NewRepository(g)
	cfg := identity.Config{
		TermsVersion: "2026-11", PrivacyVersion: "2026-11",
		IPLimit:         ratelimit.Rule{Limit: 1000, Window: time.Minute},
		LoginEmailLimit: ratelimit.Rule{Limit: 3, Window: time.Minute},
		EmailSendLimit:  ratelimit.Rule{Limit: 100, Window: time.Minute},
		VerifyTokenTTL:  48 * time.Hour, ResetTokenTTL: time.Hour, WebURL: webOrigin,
		OTPSendLimit: ratelimit.Rule{Limit: 3, Window: time.Hour}, OTPTTL: time.Minute,
		ExportLimit:  ratelimit.Rule{Limit: 1, Window: 24 * time.Hour},
		AvatarBucket: "photos", ExportBucket: "exports", AvatarMaxBytes: 1 << 20,
		ExportLinkTTL: time.Hour, DeleteGrace: 30 * 24 * time.Hour,
	}
	codes := oauthmock.NewCodeStore(rdb, time.Minute)
	google, err := oauthmock.New(oauth.Google, codes)
	require.NoError(t, err)
	line, err := oauthmock.New(oauth.LINE, codes)
	require.NoError(t, err)
	m := testinfra.StartMinIO(t, "photos:download", "kyc", "invoices", "exports", "chat")
	files, err := storage.New(storage.Config{
		Endpoint: m.Endpoint, PublicURL: "http://" + m.Endpoint, AccessKey: m.AccessKey, SecretKey: m.SecretKey, Region: "us-east-1",
		Buckets: storage.Buckets{ListingPhotos: "photos", KYC: "kyc", Invoices: "invoices", Exports: "exports", Chat: "chat"},
	})
	require.NoError(t, err)
	box, err := devoutbox.New(rdb, 10, time.Hour, clk)
	require.NoError(t, err)
	prefs := notification.NewService(notification.NewRepository(g), notification.Matrix{
		notification.TopicSavedSearch: {Email: true, Line: true, Web: true}, notification.TopicPriceDrop: {Email: true, Line: true, Web: true},
		notification.TopicMessage: {Email: true, Web: true}, notification.TopicListingClosed: {Web: true}, notification.TopicNewProject: {Web: true},
	})
	svc := identity.NewService(identity.Deps{
		Repo: repo, Tx: db.NewTxManager(g), Outbox: outbox.NewWriter(g, clk), Sessions: store, Hasher: hasher,
		Limits: ratelimit.New(rdb, clk), OAuth: oauth.Adapters{oauth.Google: google, oauth.LINE: line},
		SMS: smsmock.New(box), OTP: otp.New(rdb, otp.Config{TTL: time.Minute, MaxTries: 5, TestCode: smsmock.TestCode}),
		Files: files, Preferences: prefs, Clock: clk,
	}, cfg)
	mw := auth.New(store, svc, cookies, []string{webOrigin}, log).SkipTokenCheck(identity.SessionStartPaths...)

	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.MockTracking, mw.Session, mw.CSRF)
	r.NotFound(httpx.NotFound)
	identity.Routes(r, identity.NewController(svc, cookies, sessCfg))
	r.With(auth.RequireRole(auth.SellerRoles...)).Get("/v1/test/seller", func(w http.ResponseWriter, r *http.Request) {
		httpx.OK(w, r, nil)
	})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	spec, err := apispec.Load(t.Context())
	require.NoError(t, err)
	sender := &captureSender{}
	mailer := identity.NewMailer(repo, sender, clk, cfg)
	return &env{t: t, srv: srv, g: g, contract: spec.NewContract(), sender: sender, google: google,
		mailer: mailer, files: files, outbox: box,
		privacy: identity.NewPrivacy(repo, outbox.NewWriter(g, clk), files, mailer, []identity.DataOwner{prefs}, clk, cfg)}
}

// browser is one cookie jar + the CSRF token the API last handed it, like the FE.
type browser struct {
	e    *env
	c    *http.Client
	csrf string
	ua   string
}

func (e *env) browser() *browser {
	jar, err := cookiejar.New(nil)
	require.NoError(e.t, err)
	return &browser{e: e, c: &http.Client{Jar: jar}}
}

type resp struct {
	Status int
	Header http.Header
	Body   map[string]any
	raw    []byte
}

func (r resp) data() map[string]any {
	d, _ := r.Body["data"].(map[string]any)
	return d
}

func (r resp) code() string {
	e, _ := r.Body["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

// do sends a request like the web app (Origin + CSRF header) and checks the response against the contract.
func (b *browser) do(method, path string, body any) resp {
	return b.send(method, path, body, webOrigin, true)
}

func (b *browser) send(method, path string, body any, origin string, withCSRF bool) resp {
	t := b.e.t
	t.Helper()
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, b.e.srv.URL+path, rd)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	if b.ua != "" {
		req.Header.Set("User-Agent", b.ua)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if withCSRF && b.csrf != "" {
		req.Header.Set(auth.CSRFHeader, b.csrf)
	}
	res, err := b.c.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	if tok := res.Header.Get(auth.CSRFHeader); tok != "" {
		b.csrf = tok
	}
	out := resp{Status: res.StatusCode, Header: res.Header, raw: raw}
	require.NoError(t, json.Unmarshal(raw, &out.Body), string(raw))
	if !strings.HasPrefix(path, "/v1/test/") {
		assert.NoError(t, b.e.contract.ValidateResponse(method, path, res.StatusCode, raw), "contract")
	}
	return out
}

// runJobs feeds the queued outbox jobs of type typ to their consumer, as the worker would, and marks them sent.
func (e *env) runJobs(typ string) {
	t := e.t
	t.Helper()
	var rows []struct {
		ID      string
		Payload string
	}
	require.NoError(t, e.g.Raw(`SELECT id::text, payload::text FROM outbox WHERE routing_key = ? AND published_at IS NULL ORDER BY created_at`, typ).Scan(&rows).Error)
	require.NotEmpty(t, rows, "no %s job queued", typ)
	consumers := map[string]mq.Handler{}
	for _, c := range slices.Concat(e.mailer.Consumers(), e.privacy.Consumers()) {
		consumers[strings.TrimPrefix(c.Queue, "jobs.")] = c.Handle
	}
	for _, r := range rows {
		m, err := mq.ParseMessage([]byte(r.Payload))
		require.NoError(t, err)
		require.NoError(t, db.NewTxManager(e.g).Do(t.Context(), func(ctx context.Context) error {
			return consumers[typ](ctx, m)
		}))
		require.NoError(t, e.g.Exec(`UPDATE outbox SET published_at = now() WHERE id = ?`, r.ID).Error)
	}
}

func tokenFrom(t *testing.T, m mail.Message, path string) string {
	t.Helper()
	i := strings.Index(m.Text, webOrigin+path+"?token=")
	require.GreaterOrEqual(t, i, 0)
	u, err := url.Parse(strings.Fields(m.Text[i:])[0])
	require.NoError(t, err)
	return u.Query().Get("token")
}

var newUser = map[string]any{
	"firstName": "สมชาย", "lastName": "ใจดี", "email": "Somchai@Example.com",
	"password": "Password1", "acceptTerms": true, "marketing": false,
}

func TestAuth_registerVerifyLogoutLogin(t *testing.T) {
	e := setup(t)
	b := e.browser()

	me := b.do(http.MethodGet, "/v1/auth/me", nil)
	assert.Equal(t, http.StatusOK, me.Status)
	assert.Nil(t, me.Body["data"], "signed out: data null, not 401")

	reg := b.do(http.MethodPost, "/v1/auth/register", newUser)
	require.Equal(t, http.StatusCreated, reg.Status, string(reg.raw))
	assert.Equal(t, "somchai@example.com", reg.data()["email"])
	assert.Equal(t, false, reg.data()["emailVerified"])
	assert.NotEmpty(t, b.csrf, "CSRF token handed over with the new session")
	ck := cookieOf(t, reg)
	assert.True(t, ck.HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, ck.SameSite)
	assert.Positive(t, ck.MaxAge, "sign-up is remembered")

	var consents int64
	require.NoError(t, e.g.Table("user_consents").Count(&consents).Error)
	assert.Equal(t, int64(3), consents)

	me = b.do(http.MethodGet, "/v1/auth/me", nil)
	assert.Equal(t, "somchai@example.com", me.data()["email"])

	// The worker sends the verification email; the link carries the raw token.
	e.runJobs("user.send_verification_email")
	verifyTok := tokenFrom(t, e.sender.last(), "/verify-email")
	var stored int64
	require.NoError(t, e.g.Table("auth_tokens").Where("token_hash = ?", identity.HashToken(verifyTok)).Count(&stored).Error)
	assert.Equal(t, int64(1), stored, "only the hash is in the database")

	// Logout needs the CSRF token.
	out := b.send(http.MethodPost, "/v1/auth/logout", nil, webOrigin, false)
	assert.Equal(t, http.StatusForbidden, out.Status)
	out = b.do(http.MethodPost, "/v1/auth/logout", nil)
	assert.Equal(t, http.StatusOK, out.Status)
	assert.Nil(t, b.do(http.MethodGet, "/v1/auth/me", nil).Body["data"])

	// The link works without a session and doesn't sign in.
	v := b.do(http.MethodPost, "/v1/auth/verify-email", map[string]string{"token": verifyTok})
	require.Equal(t, http.StatusOK, v.Status, string(v.raw))
	assert.Equal(t, true, v.data()["emailVerified"])
	assert.Nil(t, b.do(http.MethodGet, "/v1/auth/me", nil).Body["data"], "verifying never signs in")
	assert.Equal(t, http.StatusOK, b.do(http.MethodPost, "/v1/auth/verify-email", map[string]string{"token": verifyTok}).Status,
		"clicking the link twice is fine")
	assert.Equal(t, http.StatusBadRequest, b.do(http.MethodPost, "/v1/auth/verify-email", map[string]string{"token": "nope"}).Status)

	bad := b.do(http.MethodPost, "/v1/auth/login", map[string]any{"email": "somchai@example.com", "password": "wrong999", "remember": false})
	assert.Equal(t, http.StatusUnauthorized, bad.Status)
	assert.Equal(t, "unauthenticated", bad.code())

	in := b.do(http.MethodPost, "/v1/auth/login", map[string]any{"email": "SOMCHAI@example.com", "password": "Password1", "remember": false})
	require.Equal(t, http.StatusOK, in.Status)
	assert.Equal(t, true, in.data()["emailVerified"])
	assert.Equal(t, 0, cookieOf(t, in).MaxAge, "not remembered: browser-session cookie")

	dup := e.browser().do(http.MethodPost, "/v1/auth/register", newUser)
	assert.Equal(t, http.StatusConflict, dup.Status)
}

func TestAuth_forgotAndResetSignsOutEverywhere(t *testing.T) {
	e := setup(t)
	phone, laptop, anon := e.browser(), e.browser(), e.browser()
	require.Equal(t, http.StatusCreated, phone.do(http.MethodPost, "/v1/auth/register", newUser).Status)
	require.Equal(t, http.StatusOK, laptop.do(http.MethodPost, "/v1/auth/login",
		map[string]any{"email": "somchai@example.com", "password": "Password1", "remember": true}).Status)

	assert.Equal(t, http.StatusAccepted, anon.do(http.MethodPost, "/v1/auth/forgot-password", map[string]string{"email": "nobody@example.com"}).Status)
	assert.Equal(t, http.StatusAccepted, anon.do(http.MethodPost, "/v1/auth/forgot-password", map[string]string{"email": "somchai@example.com"}).Status)
	e.runJobs("user.send_password_reset")
	tok := tokenFrom(t, e.sender.last(), "/reset-password")

	weak := anon.do(http.MethodPost, "/v1/auth/reset-password", map[string]string{"token": tok, "password": "short"})
	assert.Equal(t, http.StatusUnprocessableEntity, weak.Status)

	ok := anon.do(http.MethodPost, "/v1/auth/reset-password", map[string]string{"token": tok, "password": "NewPass99"})
	require.Equal(t, http.StatusOK, ok.Status, string(ok.raw))
	assert.Equal(t, http.StatusBadRequest, anon.do(http.MethodPost, "/v1/auth/reset-password",
		map[string]string{"token": tok, "password": "NewPass99"}).Status, "single use")

	assert.Nil(t, phone.do(http.MethodGet, "/v1/auth/me", nil).Body["data"], "phone signed out")
	assert.Nil(t, laptop.do(http.MethodGet, "/v1/auth/me", nil).Body["data"], "laptop signed out")

	assert.Equal(t, http.StatusUnauthorized, anon.do(http.MethodPost, "/v1/auth/login",
		map[string]any{"email": "somchai@example.com", "password": "Password1", "remember": false}).Status)
	assert.Equal(t, http.StatusOK, anon.do(http.MethodPost, "/v1/auth/login",
		map[string]any{"email": "somchai@example.com", "password": "NewPass99", "remember": false}).Status)
}

func TestAuth_failedLoginsAreLimitedPerEmail(t *testing.T) {
	e := setup(t)
	b := e.browser()
	require.Equal(t, http.StatusCreated, b.do(http.MethodPost, "/v1/auth/register", newUser).Status)
	attacker := e.browser()
	for range 3 {
		assert.Equal(t, http.StatusUnauthorized, attacker.do(http.MethodPost, "/v1/auth/login",
			map[string]any{"email": "somchai@example.com", "password": "guess1234", "remember": false}).Status)
	}
	limited := attacker.do(http.MethodPost, "/v1/auth/login",
		map[string]any{"email": "somchai@example.com", "password": "Password1", "remember": false})
	assert.Equal(t, http.StatusTooManyRequests, limited.Status, "blocked even with the right password until the window ends")
	assert.Equal(t, "rate_limited", limited.code())
}

func TestAuth_csrfAndRoles(t *testing.T) {
	e := setup(t)
	b := e.browser()

	evil := b.send(http.MethodPost, "/v1/auth/register", newUser, "http://evil.test", false)
	assert.Equal(t, http.StatusForbidden, evil.Status, "writes from other sites are refused")

	require.Equal(t, http.StatusCreated, b.do(http.MethodPost, "/v1/auth/register", newUser).Status)
	assert.Equal(t, http.StatusForbidden, b.send(http.MethodPost, "/v1/auth/resend-verification", nil, webOrigin, false).Status)
	assert.Equal(t, http.StatusAccepted, b.do(http.MethodPost, "/v1/auth/resend-verification", nil).Status)

	assert.Equal(t, http.StatusForbidden, b.do(http.MethodGet, "/v1/test/seller", nil).Status, "no role yet")
	require.NoError(t, e.g.Exec(`UPDATE users SET account_type = 'owner'`).Error)
	assert.Equal(t, http.StatusOK, b.do(http.MethodGet, "/v1/test/seller", nil).Status)
	assert.Equal(t, http.StatusUnauthorized, e.browser().do(http.MethodGet, "/v1/test/seller", nil).Status)

	require.NoError(t, e.g.Exec(`UPDATE users SET status = 'suspended'`).Error)
	assert.Nil(t, b.do(http.MethodGet, "/v1/auth/me", nil).Body["data"], "a suspended user's session ends")
	sus := e.browser().do(http.MethodPost, "/v1/auth/login",
		map[string]any{"email": "somchai@example.com", "password": "Password1", "remember": false})
	assert.Equal(t, http.StatusForbidden, sus.Status)
}

// A leftover session cookie (earlier sign-in, Bruno's cookie jar) must not block signing in again.
func TestAuth_leftoverSessionDoesNotBlockRegisterOrLogin(t *testing.T) {
	e := setup(t)
	b := e.browser()
	require.Equal(t, http.StatusCreated, b.do(http.MethodPost, "/v1/auth/register", newUser).Status)

	other := map[string]any{"firstName": "สมหญิง", "lastName": "ใจดี", "email": "other@example.com",
		"password": "Password1", "acceptTerms": true, "marketing": false}
	reg := b.send(http.MethodPost, "/v1/auth/register", other, webOrigin, false)
	assert.Equal(t, http.StatusCreated, reg.Status, string(reg.raw))

	in := b.send(http.MethodPost, "/v1/auth/login",
		map[string]any{"email": "somchai@example.com", "password": "Password1", "remember": false}, webOrigin, false)
	assert.Equal(t, http.StatusOK, in.Status, string(in.raw))

	evil := b.send(http.MethodPost, "/v1/auth/login",
		map[string]any{"email": "somchai@example.com", "password": "Password1", "remember": false}, "http://evil.test", false)
	assert.Equal(t, http.StatusForbidden, evil.Status, "other sites still can't sign the browser in")

	assert.Equal(t, http.StatusForbidden, b.send(http.MethodPost, "/v1/auth/logout", nil, webOrigin, false).Status,
		"other writes still need the token")
}

func TestSeeder_demoAccountCanSignIn(t *testing.T) {
	e := setup(t)
	hasher := password.NewHasher(password.Params{MemoryKiB: 1024, Iterations: 1, Parallelism: 1})
	run := identity.Seeder(e.g, hasher).Run
	tx := db.NewTxManager(e.g)
	for range 2 { // re-runnable
		require.NoError(t, tx.Do(t.Context(), func(ctx context.Context) error { return run(ctx, nilFixtures()) }))
	}
	in := e.browser().do(http.MethodPost, "/v1/auth/login",
		map[string]any{"email": "somying@example.com", "password": "Password1", "remember": true})
	require.Equal(t, http.StatusOK, in.Status, string(in.raw))
	assert.Equal(t, "seeker", in.data()["role"])
	assert.Equal(t, true, in.data()["onboarded"])

	// The demo user has Google linked, like the FE mock: that Google account signs in to it.
	g := e.browser().do(http.MethodPost, "/v1/auth/oauth/google", map[string]string{"code": e.googleCode("somying@example.com")})
	require.Equal(t, http.StatusOK, g.Status, string(g.raw))
	assert.Equal(t, in.data()["id"], g.data()["id"])

	// Re-seeding works after the link was made again under another row id.
	require.NoError(t, e.g.Exec(`UPDATE oauth_accounts SET id = gen_random_uuid()`).Error)
	require.NoError(t, tx.Do(t.Context(), func(ctx context.Context) error { return run(ctx, nilFixtures()) }))
}

// googleCode is the code the consent page hands out for the test user with this email.
func (e *env) googleCode(email string) string {
	e.t.Helper()
	for _, a := range e.google.Accounts() {
		if a.Email == email {
			code, err := e.google.IssueCode(e.t.Context(), a.UserID)
			require.NoError(e.t, err)
			return code
		}
	}
	e.t.Fatalf("no Google test user %s", email)
	return ""
}

func linkedOf(r resp) map[string]any {
	l, _ := r.data()["linked"].(map[string]any)
	return l
}

func TestOAuth_signUpLinkUnlink(t *testing.T) {
	e := setup(t)
	b := e.browser()

	// No body, like the FE today: the mock's fixed test user.
	in := b.do(http.MethodPost, "/v1/auth/oauth/google", nil)
	require.Equal(t, http.StatusOK, in.Status, string(in.raw))
	assert.Equal(t, "google.user@example.com", in.data()["email"])
	assert.Equal(t, true, in.data()["emailVerified"])
	assert.Equal(t, false, in.data()["onboarded"])
	assert.Equal(t, true, in.Body["meta"].(map[string]any)["mock"])
	assert.Positive(t, cookieOf(t, in).MaxAge)
	again := b.send(http.MethodPost, "/v1/auth/oauth/google", nil, webOrigin, false)
	require.Equal(t, http.StatusOK, again.Status, "a leftover session needs no CSRF token here")
	assert.Equal(t, in.data()["id"], again.data()["id"])

	// Google is the only way in, so it can't be unlinked until LINE is linked.
	last := b.do(http.MethodDelete, "/v1/me/linked/google", nil)
	assert.Equal(t, http.StatusConflict, last.Status)
	assert.Equal(t, "last_sign_in_method", last.code())
	line := b.do(http.MethodPost, "/v1/me/linked/line", nil)
	require.Equal(t, http.StatusOK, line.Status, string(line.raw))
	assert.Equal(t, map[string]any{"google": "google.user@example.com", "line": true}, linkedOf(line))
	assert.Len(t, line.data()["devices"], 1, "the second sign-in replaced the first session")
	assert.NotContains(t, line.data(), "passwordChangedAt")
	off := b.do(http.MethodDelete, "/v1/me/linked/google", nil)
	require.Equal(t, http.StatusOK, off.Status, string(off.raw))
	assert.Equal(t, map[string]any{"line": true}, linkedOf(off))
	assert.Equal(t, http.StatusConflict, b.do(http.MethodDelete, "/v1/me/linked/line", nil).Status)

	assert.Equal(t, http.StatusForbidden, b.send(http.MethodPost, "/v1/me/linked/google", nil, webOrigin, false).Status, "CSRF")
	assert.Equal(t, http.StatusUnauthorized, e.browser().do(http.MethodPost, "/v1/me/linked/google", nil).Status)
}

func TestOAuth_codesAndErrors(t *testing.T) {
	e := setup(t)
	b := e.browser()
	code := map[string]string{"code": e.googleCode("google.unverified@example.com")}
	in := b.do(http.MethodPost, "/v1/auth/oauth/google", code)
	require.Equal(t, http.StatusOK, in.Status, string(in.raw))
	assert.Equal(t, false, in.data()["emailVerified"])
	e.runJobs("user.send_verification_email")
	assert.Equal(t, http.StatusBadRequest, b.do(http.MethodPost, "/v1/auth/oauth/google", code).Status, "single use")
	line := map[string]string{"code": e.googleCode("google.user@example.com")}
	assert.Equal(t, http.StatusBadRequest, b.do(http.MethodPost, "/v1/auth/oauth/line", line).Status, "code of the other provider")
	assert.Equal(t, http.StatusForbidden, b.send(http.MethodPost, "/v1/auth/oauth/google", nil, "http://evil.test", false).Status)
	assert.Equal(t, http.StatusUnprocessableEntity,
		b.do(http.MethodPost, "/v1/auth/oauth/google", map[string]string{"code": strings.Repeat("x", 3000)}).Status)
}

func TestOAuth_existingEmail(t *testing.T) {
	e := setup(t)
	user := map[string]any{"firstName": "สมหญิง", "lastName": "ใจดี", "email": "google.user@example.com",
		"password": "Password1", "acceptTerms": true, "marketing": false}
	owner := e.browser()
	reg := owner.do(http.MethodPost, "/v1/auth/register", user)
	require.Equal(t, http.StatusCreated, reg.Status)

	refused := e.browser().do(http.MethodPost, "/v1/auth/oauth/google", nil)
	assert.Equal(t, http.StatusConflict, refused.Status, "the account never verified this email")
	assert.Equal(t, "account_exists", refused.code())

	require.NoError(t, e.g.Exec(`UPDATE users SET email_verified_at = now()`).Error)
	in := e.browser().do(http.MethodPost, "/v1/auth/oauth/google", nil)
	require.Equal(t, http.StatusOK, in.Status, string(in.raw))
	assert.Equal(t, reg.data()["id"], in.data()["id"])

	other := e.browser()
	require.Equal(t, http.StatusCreated, other.do(http.MethodPost, "/v1/auth/register", newUser).Status)
	taken := other.do(http.MethodPost, "/v1/me/linked/google", map[string]string{"code": e.googleCode("google.user@example.com")})
	assert.Equal(t, http.StatusConflict, taken.Status, "linked to another user")
	own := other.do(http.MethodPost, "/v1/me/linked/google", nil)
	require.Equal(t, http.StatusOK, own.Status, string(own.raw))
	assert.Equal(t, "somchai@example.com", linkedOf(own)["google"])
}

// Double click: concurrent first sign-ins end in one account.
func TestOAuth_concurrentFirstSignIn(t *testing.T) {
	e := setup(t)
	const n = 6
	got := make([]resp, n)
	bs := make([]*browser, n)
	for i := range bs {
		bs[i] = e.browser()
	}
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, e.srv.URL+"/v1/auth/oauth/line", nil)
			if err != nil {
				return
			}
			res, err := bs[i].c.Do(req)
			if err != nil {
				return
			}
			_ = res.Body.Close()
			got[i].Status = res.StatusCode
		})
	}
	wg.Wait()
	for i := range got {
		assert.Equal(t, http.StatusOK, got[i].Status)
	}
	var users, links int64
	require.NoError(t, e.g.Table("users").Count(&users).Error)
	require.NoError(t, e.g.Table("oauth_accounts").Count(&links).Error)
	assert.Equal(t, []int64{1, 1}, []int64{users, links})
}

func cookieOf(t *testing.T, r resp) *http.Cookie {
	t.Helper()
	for _, c := range (&http.Response{Header: r.Header}).Cookies() {
		if c.Name == "ph_session" && c.Value != "" {
			return c
		}
	}
	t.Fatal("no session cookie set")
	return nil
}

func nilFixtures() seed.Fixtures { return seed.NewFixtures(fixtures.FS) }
