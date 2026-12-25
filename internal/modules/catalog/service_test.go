package catalog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/modules/identity"
	"github.com/kittiBank/proptech-api/internal/modules/viewing"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/geo"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
)

var now = time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)

// fakeRepo answers the queries of the listing page; the embedded nil Repo panics on any other.
type fakeRepo struct {
	Repo
	listing *Listing
	walks   []StationWalk
	photos  []ListingPhoto
}

func (f *fakeRepo) ListingBySlug(_ context.Context, slug string) (*Listing, error) {
	if f.listing == nil || f.listing.Slug != slug {
		return nil, nil
	}
	return f.listing, nil
}
func (f *fakeRepo) Photos(context.Context, []uuid.UUID) ([]ListingPhoto, error) { return f.photos, nil }
func (f *fakeRepo) ListingStations(context.Context, []uuid.UUID) ([]StationWalk, error) {
	return f.walks, nil
}
func (f *fakeRepo) PlacesNear(context.Context, geo.Point, int, int) ([]PlaceNear, error) {
	return nil, nil
}
func (f *fakeRepo) PosterCount(context.Context, uuid.UUID, PosterKind) (int, error) { return 4, nil }

type fakePeople map[uuid.UUID]identity.Poster

func (f fakePeople) Posters(context.Context, []uuid.UUID) (map[uuid.UUID]identity.Poster, error) {
	return f, nil
}
func (f fakePeople) AgentBySlug(context.Context, string) (*identity.Poster, error) { return nil, nil }

type fakeLeads struct{ got []viewing.Enquiry }

func (f *fakeLeads) AddEnquiry(_ context.Context, e viewing.Enquiry) (*viewing.Lead, error) {
	f.got = append(f.got, e)
	return &viewing.Lead{ID: uuid.New(), CreatedAt: now}, nil
}

type fakeFiles struct{}

func (fakeFiles) PublicObjectURL(bucket, key string) string {
	return "http://cdn/" + bucket + "/" + key
}

type fixture struct {
	repo   *fakeRepo
	people fakePeople
	leads  *fakeLeads
	svc    *Service
}

func newFixture() *fixture {
	poster := uuid.New()
	sale, year := int64(385000000), 2566
	f := &fixture{
		repo: &fakeRepo{listing: &Listing{
			ID: uuid.New(), Slug: "home", PosterID: poster, PosterKind: PosterOwner, Status: ListingPublished, Deal: DealSale,
			SalePrice: &sale, YearBuilt: &year, PublishedAt: &now, Point: geo.Point{Lat: 13.722692, Lng: 100.582071}, ExactLocation: true,
		}},
		people: fakePeople{poster: {ID: poster, Name: "สมชาย", Phone: "0899999999", Agent: &identity.AgentProfile{Slug: "somchai", ResponseMinutes: 5}}},
		leads:  &fakeLeads{},
	}
	f.build(ratelimit.Unlimited{})
	return f
}

func (f *fixture) build(l ratelimit.Checker) {
	f.svc = NewService(Deps{Repo: f.repo, People: f.people, Leads: f.leads, Files: fakeFiles{}, Limits: l, Clock: clock.NewFake(now)},
		Config{DefaultResponseMinutes: 60, DefaultLanguages: []string{"ไทย"}, PhotoBucket: "photos"})
}

func status(err error) int {
	if ae, ok := apperr.As(err); ok {
		return ae.Status
	}
	return 0
}

func TestProperty_mapping(t *testing.T) {
	f := newFixture()
	f.repo.photos = []ListingPhoto{{ListingID: f.repo.listing.ID, ObjectKey: "a.jpg"}, {ListingID: f.repo.listing.ID, ObjectKey: "https://img/b"}}
	f.repo.walks = []StationWalk{{ListingID: f.repo.listing.ID, Code: "E6", DistanceM: 450}, {ListingID: f.repo.listing.ID, Code: "E7", DistanceM: 594}}
	p, err := f.svc.Property(t.Context(), "home")
	require.NoError(t, err)

	assert.InDelta(t, 3850000, p.Price, 0, "baht")
	assert.Equal(t, 2023, *p.YearBuilt, "stored in the Buddhist era")
	assert.Equal(t, "http://cdn/photos/a.jpg", p.Image.Src)
	assert.Equal(t, "https://img/b", p.Gallery[1].Src)
	assert.Equal(t, "E6", p.Station.Code)
	assert.Len(t, p.Location.Stations, 2)
	assert.Equal(t, 60, p.Poster.ResponseMinutes, "an owner gets the defaults")
	assert.Empty(t, p.Poster.ProfileSlug, "an agent's own home doesn't link to their agent page")
	assert.Nil(t, p.Closed)

	f.repo.listing.PosterKind = PosterDeveloper
	f.repo.listing.ExactLocation = false
	p, err = f.svc.Property(t.Context(), "home")
	require.NoError(t, err)
	assert.Equal(t, PosterAgent, p.Agent.Kind)
	assert.Equal(t, "somchai", p.Poster.ProfileSlug)
	assert.Equal(t, geo.Point{Lat: 13.723, Lng: 100.582}, p.Point)
	assert.Equal(t, p.Point, p.Location.Point, "the exact spot stays hidden everywhere")
}

func TestProperty_visibility(t *testing.T) {
	sold, past, future := ClosedSold, now.Add(-time.Hour), now.Add(time.Hour)
	for name, tc := range map[string]struct {
		change func(l *Listing)
		want   int
		closed ClosedReason
	}{
		"live":            {func(l *Listing) { l.ExpiresAt = &future }, 0, ""},
		"pending":         {func(l *Listing) { l.Status = ListingPendingReview }, 404, ""},
		"rejected":        {func(l *Listing) { l.Status = ListingRejected }, 404, ""},
		"hidden":          {func(l *Listing) { l.Hidden = true }, 404, ""},
		"hidden + closed": {func(l *Listing) { l.Hidden, l.Status, l.ClosedReason = true, ListingClosed, &sold }, 404, ""},
		"sold":            {func(l *Listing) { l.Status, l.ClosedReason, l.ClosedAt = ListingClosed, &sold, &past }, 0, ClosedSold},
		"expired":         {func(l *Listing) { l.Status, l.ExpiresAt = ListingExpired, &past }, 0, ClosedRemoved},
		"past its expiry": {func(l *Listing) { l.ExpiresAt = &past }, 0, ClosedRemoved},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			tc.change(f.repo.listing)
			p, err := f.svc.Property(t.Context(), "home")
			assert.Equal(t, tc.want, status(err))
			if tc.closed != "" {
				require.NotNil(t, p)
				assert.Equal(t, &ClosureDTO{Reason: tc.closed, ClosedAt: past}, p.Closed)
			}
		})
	}
}

func TestListing_modeAndPrice(t *testing.T) {
	sale, rent := int64(100), int64(5)
	both := &Listing{Deal: DealBoth, SalePrice: &sale, RentPrice: &rent}
	assert.Equal(t, int64(100), both.price(both.mode(ModeBuy)))
	assert.Equal(t, int64(5), both.price(both.mode(ModeRent)))
	assert.Equal(t, ModeRent, (&Listing{Deal: DealRent}).mode(ModeBuy))
	assert.Equal(t, ModeBuy, (&Listing{Deal: DealSale}).mode(ModeRent))
}

func TestEnquire(t *testing.T) {
	good := EnquiryRequest{Name: " นก ", Phone: "081-234-5678", Message: "ว่างไหม"}
	f := newFixture()
	_, err := f.svc.Enquire(t.Context(), "home", "1.2.3.4", nil, good)
	require.NoError(t, err)
	assert.Equal(t, viewing.Enquiry{
		ListingID: f.repo.listing.ID, ListerID: f.repo.listing.PosterID, Name: "นก", Phone: "0812345678", Message: "ว่างไหม",
	}, f.leads.got[0])

	// Signed in: the phone counts as verified only when it is the one they verified.
	buyer := uuid.New()
	f.people[buyer] = identity.Poster{ID: buyer, Phone: "0812345678", PhoneVerified: true}
	_, err = f.svc.Enquire(t.Context(), "home", "1.2.3.4", &buyer, good)
	require.NoError(t, err)
	assert.True(t, f.leads.got[1].PhoneVerified)
	other := good
	other.Phone = "0800000000"
	_, err = f.svc.Enquire(t.Context(), "home", "1.2.3.4", &buyer, other)
	require.NoError(t, err)
	assert.False(t, f.leads.got[2].PhoneVerified)

	_, err = f.svc.Enquire(t.Context(), "home", "ip", nil, EnquiryRequest{Name: " ", Phone: "12345", Message: "\n"})
	ae, ok := apperr.As(err)
	require.True(t, ok)
	assert.Len(t, ae.Fields, 3)

	_, err = f.svc.Enquire(t.Context(), "nope", "ip", nil, good)
	assert.Equal(t, 404, status(err))
	f.repo.listing.Status = ListingExpired
	_, err = f.svc.Enquire(t.Context(), "home", "ip", nil, good)
	assert.Equal(t, 404, status(err), "nobody is selling any more")

	f = newFixture()
	f.build(blocked{})
	_, err = f.svc.Enquire(t.Context(), "home", "ip", nil, good)
	assert.Equal(t, 429, status(err))
	assert.Empty(t, f.leads.got)
}

type blocked struct{ ratelimit.Unlimited }

func (blocked) Allow(context.Context, ratelimit.Rule, string) (ratelimit.Result, error) {
	return ratelimit.Result{}, nil
}

func TestController_closedListingIs410WithData(t *testing.T) {
	f := newFixture()
	sold := ClosedSold
	l := f.repo.listing
	l.Status, l.ClosedReason, l.ClosedAt = ListingClosed, &sold, &now
	r := chi.NewRouter()
	Routes(r, NewController(f.svc))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/properties/home", nil))
	assert.Equal(t, http.StatusGone, rec.Code)
	var body struct {
		Success bool
		Data    PropertyDetailDTO
		Error   struct{ Code string }
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.False(t, body.Success)
	assert.Equal(t, "gone", body.Error.Code)
	assert.Equal(t, ClosedSold, body.Data.Closed.Reason)
}

func TestProjectFilter(t *testing.T) {
	f, err := projectFilter(url.Values{"status": {"ready"}, "type": {"condo"}, "line": {"mrt-blue"}, "minPrice": {"1000000"}, "featured": {"true"}})
	require.NoError(t, err)
	assert.Equal(t, int64(100000000), *f.MinPrice, "satang")
	assert.True(t, *f.Featured)
	assert.Equal(t, SortNewest, f.Sort)

	_, err = projectFilter(url.Values{
		"status": {"x"}, "type": {"land"}, "line": {"x"}, "sort": {"id"}, "featured": {"1"}, "minPrice": {"-1"}, "maxPrice": {"NaN"},
	})
	ae, ok := apperr.As(err)
	require.True(t, ok)
	assert.Len(t, ae.Fields, 7)
}

func TestController_badQueries(t *testing.T) {
	r := chi.NewRouter()
	Routes(r, NewController(newFixture().svc))
	for _, path := range []string{
		"/v1/properties/home/nearby?limit=25", "/v1/projects?pageSize=51", "/v1/projects/x/nearby?limit=0", "/v1/stations/nearby",
		"/v1/stations/nearby?lat=100&lng=13", "/v1/stations/nearby?lat=NaN&lng=1", "/v1/places/projects?q=" + strings.Repeat("a", 101),
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusUnprocessableEntity, rec.Code, path)
	}
}
