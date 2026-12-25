//go:build integration

package catalog_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/db/seed/fixtures"
	"github.com/kittiBank/proptech-api/internal/modules/catalog"
	"github.com/kittiBank/proptech-api/internal/modules/identity"
	"github.com/kittiBank/proptech-api/internal/modules/viewing"
	"github.com/kittiBank/proptech-api/internal/platform/apispec"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/middleware"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
	"github.com/kittiBank/proptech-api/internal/platform/password"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
	"github.com/kittiBank/proptech-api/internal/platform/seed"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

type files struct{}

func (files) PublicObjectURL(bucket, key string) string { return "http://cdn/" + bucket + "/" + key }

type env struct {
	t        *testing.T
	g        *gorm.DB
	h        http.Handler
	contract *apispec.Contract
	repo     *catalog.Repository
	leads    *viewing.LeadService
}

// setup serves the catalog from a database seeded (twice: seeding is repeatable) with the FE's data.
func setup(t *testing.T) *env {
	t.Helper()
	g := testinfra.StartDB(t)
	hasher := password.NewHasher(password.Params{MemoryKiB: 1024, Iterations: 1, Parallelism: 1})
	runner := seed.NewRunner(db.NewTxManager(g), seed.NewFixtures(fixtures.FS), slog.New(slog.DiscardHandler),
		identity.Seeder(g, hasher), catalog.Seeder(g))
	for range 2 {
		require.NoError(t, runner.Run(t.Context(), config.EnvLocal, nil))
	}
	clk := clock.System()
	e := &env{t: t, g: g, repo: catalog.NewRepository(g), leads: viewing.NewLeadService(viewing.NewLeadRepository(g), clk)}
	svc := catalog.NewService(catalog.Deps{
		Repo: e.repo, People: identity.NewService(identity.Deps{Repo: identity.NewRepository(g), Clock: clk}, identity.Config{}),
		Leads: e.leads, Files: files{}, Limits: ratelimit.Unlimited{}, Clock: clk,
	}, catalog.Config{
		NearbyRadiusM: 5000, WalkFactor: 1.25, StationPageM: 2500, StationSearchM: 1500, StationMax: 3, PlacesRadiusM: 3000, PlacesMax: 4,
		DefaultResponseMinutes: 60, DefaultLanguages: []string{"ไทย"}, PhotoBucket: "photos",
	})
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.MockTracking)
	catalog.Routes(r, catalog.NewController(svc))
	spec, err := apispec.Load(t.Context())
	require.NoError(t, err)
	e.h, e.contract = r, spec.NewContract()
	return e
}

// do sends a request, checks the response against the contract and decodes data into out.
func (e *env) do(method, path, body string, wantStatus int, out any) map[string]any {
	e.t.Helper()
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	raw, err := io.ReadAll(rec.Body)
	require.NoError(e.t, err)
	require.Equal(e.t, wantStatus, rec.Code, "%s %s", path, raw)
	pathOnly, _, _ := strings.Cut(path, "?")
	require.NoError(e.t, e.contract.ValidateResponse(method, pathOnly, rec.Code, raw), "%s %s", path, raw)
	var env struct {
		Data json.RawMessage
		Meta map[string]any
	}
	require.NoError(e.t, json.Unmarshal(raw, &env))
	if out != nil {
		require.NoError(e.t, json.Unmarshal(env.Data, out))
	}
	return env.Meta
}

func (e *env) get(path string, out any) map[string]any {
	e.t.Helper()
	return e.do(http.MethodGet, path, "", http.StatusOK, out)
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	require.NoError(e.t, e.g.Exec(sql, args...).Error)
}

func load[T any](t *testing.T, name string) T {
	t.Helper()
	var v T
	require.NoError(t, seed.NewFixtures(fixtures.FS).Load(name, &v))
	return v
}

func TestCatalog(t *testing.T) {
	e := setup(t)

	t.Run("every listing page matches the FE's data", func(t *testing.T) {
		type fx struct {
			Slug, Title, Mode, District, ProjectName string
			Price                                    float64
			YearBuilt                                int
			Closed                                   *struct{ Reason string }
			Poster                                   struct{ Name string }
			Location                                 struct {
				Stations []struct{ Distance int }
			}
		}
		for _, want := range load[[]fx](t, "listings") {
			status := http.StatusOK
			if want.Closed != nil {
				status = http.StatusGone
			}
			var got fx
			e.do(http.MethodGet, "/v1/properties/"+want.Slug, "", status, &got)
			want.Location.Stations, got.Location.Stations = nil, nil // ours are sorted by distance
			assert.Equal(t, want, got)
		}
		e.do(http.MethodGet, "/v1/properties/nope", "", http.StatusNotFound, nil)
	})

	t.Run("nearby listings", func(t *testing.T) {
		var got []catalog.NearbyPropertyDTO
		e.get("/v1/properties/penthouse-thonglor-river-skyline/nearby?limit=24", &got)
		require.Len(t, got, 24)
		seenRent, last := false, 0
		for _, p := range got {
			assert.NotEqual(t, "penthouse-thonglor-river-skyline", p.Slug)
			assert.LessOrEqual(t, p.Distance, 5000)
			if p.Mode == catalog.ModeRent && !seenRent {
				seenRent, last = true, 0
			}
			assert.Equal(t, seenRent, p.Mode == catalog.ModeRent, "same mode first")
			assert.GreaterOrEqual(t, p.Distance, last)
			last = p.Distance
		}
		e.get("/v1/properties/listing-2010/nearby", &got)
		assert.Len(t, got, 6, "a closed listing still suggests others")
	})

	t.Run("projects", func(t *testing.T) {
		var got []catalog.ProjectDTO
		meta := e.get("/v1/projects", &got)
		assert.Len(t, got, 9)
		counts, _ := meta["counts"].(map[string]any)
		assert.InDelta(t, 20, counts["all"], 0)
		for i := 1; i < len(got); i++ {
			assert.GreaterOrEqual(t, got[i-1].LaunchedAt, got[i].LaunchedAt)
		}
		meta = e.get("/v1/projects?status=ready&pageSize=50&sort=startingPrice", &got)
		pg, _ := meta["pagination"].(map[string]any)
		assert.InDelta(t, len(got), pg["total"], 0)
		assert.Equal(t, counts, meta["counts"], "counts ignore the status filter")
		e.get("/v1/projects?line=mrt-blue&type=condo&minPrice=1000000&maxPrice=9000000&pageSize=50&sort=completionYear", &got)
		require.NotEmpty(t, got)
		for _, p := range got {
			assert.Equal(t, "mrt-blue", p.Station.Line)
			assert.LessOrEqual(t, p.StartingPrice, 9e6)
		}
		e.get("/v1/projects?featured=true&sort=-startingPrice", &got)
		assert.Len(t, got, 1)
		e.do(http.MethodGet, "/v1/projects?status=x", "", http.StatusUnprocessableEntity, nil)

		type fx struct {
			Slug, Name, District, SalesPhone, LaunchedAt string
			StartingPrice, ReservationFee                float64
			Units                                        int
			Gallery                                      []catalog.ImageDTO
			Milestones                                   []catalog.MilestoneDTO
		}
		for _, want := range load[[]fx](t, "projects") {
			var p fx
			e.get("/v1/projects/"+want.Slug, &p)
			assert.Equal(t, want, p)
			var near []catalog.NearbyProjectDTO
			e.get("/v1/projects/"+want.Slug+"/nearby?limit=12", &near)
			for i := 1; i < len(near); i++ {
				assert.GreaterOrEqual(t, near[i].Distance, near[i-1].Distance)
			}
		}
		e.do(http.MethodGet, "/v1/projects/nope", "", http.StatusNotFound, nil)
	})

	t.Run("agents", func(t *testing.T) {
		type fx struct {
			Slug, Name, About, WorkingHours string
			TeamSize                        int
			Languages                       []string
			Counts                          catalog.AgentCountsDTO
		}
		for _, want := range load[[]fx](t, "agents") {
			var got fx
			e.get("/v1/agents/"+want.Slug, &got)
			assert.Equal(t, want, got)
		}
		e.do(http.MethodGet, "/v1/agents/nope", "", http.StatusNotFound, nil)
	})

	t.Run("stations, places and categories", func(t *testing.T) {
		var lines []catalog.TransitLineDTO
		e.get("/v1/stations", &lines)
		require.Len(t, lines, 3)
		n := 0
		for _, l := range lines {
			for _, s := range l.Stations {
				n += s.ListingCount
			}
		}
		assert.Positive(t, n)

		var near []catalog.NearbyStationDTO
		e.get("/v1/stations/nearby?lat=13.7373&lng=100.5608", &near)
		require.NotEmpty(t, near)
		assert.LessOrEqual(t, len(near), 3)
		assert.LessOrEqual(t, near[len(near)-1].Distance, 1500)
		e.get("/v1/stations/nearby?lat=18.79&lng=98.98", &near)
		assert.Empty(t, near)

		var places []catalog.ProjectPlaceDTO
		e.get("/v1/places/projects?q=%E0%B9%80%E0%B8%AD%E0%B8%81%E0%B8%A1%E0%B8%B1%E0%B8%A2", &places) // เอกมัย
		require.NotEmpty(t, places)
		assert.Equal(t, "กรุงเทพมหานคร", places[0].Province)
		e.get("/v1/places/projects?q=%E0%B9%80", &places) // เ
		assert.Len(t, places, 5)
		assert.True(t, strings.HasPrefix(places[0].Name, "เ"), "names that start with it come first")
		e.get("/v1/places/projects?q=%25", &places)
		assert.Empty(t, places, "% is text, not a wildcard")
		e.get("/v1/places/projects?q=", &places)
		assert.Empty(t, places)

		var cs []catalog.CategoryDTO
		e.get("/v1/categories", &cs)
		sum := 0
		for _, c := range cs {
			sum += c.ListingCount
		}
		assert.Equal(t, 174, sum, "176 listings, 2 closed")
	})
}

func TestEnquiryAndClosingAnAccount(t *testing.T) {
	e := setup(t)
	const path = "/v1/properties/penthouse-thonglor-river-skyline/enquiries"
	const form = `{"name":"นก","phone":"081-234-5678","message":"ว่างไหม"}`
	var created catalog.CreatedDTO
	e.do(http.MethodPost, path, form, http.StatusCreated, &created)
	e.do(http.MethodPost, path, `{"name":"","phone":"1","message":""}`, http.StatusUnprocessableEntity, nil)
	e.do(http.MethodPost, "/v1/properties/listing-2010/enquiries", form, http.StatusNotFound, nil)
	var lead viewing.Lead
	require.NoError(t, e.g.Take(&lead, "id = ?", created.ID).Error)
	assert.Equal(t, viewing.LeadForm, lead.Channel)

	agent := lead.ListerID
	buyer := ids.Seed("user", "u-1")
	_, err := e.leads.AddEnquiry(t.Context(), viewing.Enquiry{ListingID: lead.ListingID, ListerID: ids.New(), BuyerID: &buyer, Name: "สมหญิง", Phone: "0812345678", Message: "สนใจ"})
	require.NoError(t, err)

	// The account closes: its listings come down at once.
	mine := catalog.NewUserListings(e.repo, clock.System())
	handle := mine.Consumers()[0].Handle
	data, err := json.Marshal(identity.UserDeleted{UserID: agent})
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, handle(t.Context(), mq.Message{Type: "user.deleted", Data: data}))
	}
	var page catalog.PropertyDetailDTO
	e.do(http.MethodGet, "/v1/properties/penthouse-thonglor-river-skyline", "", http.StatusGone, &page)
	assert.Equal(t, catalog.ClosedRemoved, page.Closed.Reason)
	assert.WithinDuration(t, time.Now(), page.Closed.ClosedAt, time.Minute)

	exported, err := mine.ExportUserData(t.Context(), agent)
	require.NoError(t, err)
	assert.Len(t, exported, 20)

	// Then the personal data goes.
	erase := func(id uuid.UUID) {
		for _, o := range []identity.DataOwner{mine, e.leads} {
			require.NoError(t, o.EraseUserData(context.WithoutCancel(t.Context()), id))
		}
	}
	erase(agent)
	erase(buyer)
	e.do(http.MethodGet, "/v1/properties/penthouse-thonglor-river-skyline", "", http.StatusNotFound, nil)
	var left []viewing.Lead
	require.NoError(t, e.g.Find(&left).Error)
	require.Len(t, left, 1, "enquiries the agent received are deleted")
	assert.Nil(t, left[0].BuyerID)
	assert.Nil(t, left[0].Phone)
	assert.Nil(t, left[0].Message)
	assert.NotEqual(t, "สมหญิง", left[0].Name)
}

func TestVisibilityAndBothDeals(t *testing.T) {
	e := setup(t)
	const rental = "studio-asok-rent"
	e.exec(`UPDATE listings SET deal = 'both', sale_price = 400000000 WHERE slug = ?`, rental)
	var page catalog.PropertyDetailDTO
	e.get("/v1/properties/"+rental, &page)
	assert.Equal(t, catalog.ModeBuy, page.Mode)
	assert.InDelta(t, 4000000, page.Price, 0)

	var a, b []catalog.CategoryDTO
	e.get("/v1/categories", &a)
	e.exec(`UPDATE listings SET expires_at = now() - interval '1 hour' WHERE slug = ?`, rental)
	e.get("/v1/categories", &b)
	assert.Equal(t, a[0].ListingCount-1, b[0].ListingCount, "expired listings don't count")
	e.do(http.MethodGet, "/v1/properties/"+rental, "", http.StatusGone, nil)
	e.exec(`UPDATE listings SET hidden = true WHERE slug = ?`, rental)
	e.do(http.MethodGet, "/v1/properties/"+rental, "", http.StatusNotFound, nil)
}
