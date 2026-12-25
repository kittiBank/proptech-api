package catalog

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/auth"
	"github.com/kittiBank/proptech-api/internal/platform/geo"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/money"
)

// The FE's page sizes (proptech-web src/mocks/handlers.ts).
var (
	projectPage    = httpx.PageRule{Default: 9, Max: 50}
	nearbyListings = httpx.PageRule{Default: 6, Max: 24}
	nearbyProjects = httpx.PageRule{Default: 3, Max: 12}
)

// Controller serves the public catalog endpoints.
type Controller struct{ svc *Service }

// NewController wires the controller.
func NewController(svc *Service) *Controller { return &Controller{svc: svc} }

// Property handles GET /properties/:slug. A closed listing is 410 and still sends data, for the page
// that says why and shows similar listings.
func (c *Controller) Property(w http.ResponseWriter, r *http.Request) {
	p, err := c.svc.Property(r.Context(), chi.URLParam(r, "slug"))
	if err == nil && p.Closed != nil {
		httpx.ErrorWithData(w, r, apperr.Gone("ประกาศนี้ปิดแล้ว"), p)
		return
	}
	respond(w, r, p, err)
}

// NearbyProperties handles GET /properties/:slug/nearby.
func (c *Controller) NearbyProperties(w http.ResponseWriter, r *http.Request) {
	limit, err := limitParam(r, nearbyListings)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := c.svc.NearbyProperties(r.Context(), chi.URLParam(r, "slug"), limit)
	respond(w, r, out, err)
}

// Enquire handles POST /properties/:slug/enquiries. Guests may send it.
func (c *Controller) Enquire(w http.ResponseWriter, r *http.Request) {
	var req EnquiryRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	var userID *uuid.UUID
	if u, ok := auth.FromContext(r.Context()); ok {
		userID = &u.UserID
	}
	out, err := c.svc.Enquire(r.Context(), chi.URLParam(r, "slug"), clientIP(r), userID, req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, r, out)
}

// Projects handles GET /projects.
func (c *Controller) Projects(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r, projectPage)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f, err := projectFilter(r.URL.Query())
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f.Offset, f.Limit = page.Offset(), page.PageSize
	items, counts, err := c.svc.Projects(r.Context(), f)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	total := counts["all"]
	if f.Status != "" {
		total = counts[string(f.Status)]
	}
	httpx.ListWithMeta(w, r, items, httpx.NewPagePagination(page, total), map[string]any{"counts": counts})
}

// Project handles GET /projects/:slug.
func (c *Controller) Project(w http.ResponseWriter, r *http.Request) {
	out, err := c.svc.Project(r.Context(), chi.URLParam(r, "slug"))
	respond(w, r, out, err)
}

// NearbyProjects handles GET /projects/:slug/nearby.
func (c *Controller) NearbyProjects(w http.ResponseWriter, r *http.Request) {
	limit, err := limitParam(r, nearbyProjects)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := c.svc.NearbyProjects(r.Context(), chi.URLParam(r, "slug"), limit)
	respond(w, r, out, err)
}

// Agent handles GET /agents/:slug.
func (c *Controller) Agent(w http.ResponseWriter, r *http.Request) {
	out, err := c.svc.Agent(r.Context(), chi.URLParam(r, "slug"))
	respond(w, r, out, err)
}

// Stations handles GET /stations.
func (c *Controller) Stations(w http.ResponseWriter, r *http.Request) {
	out, err := c.svc.TransitLines(r.Context())
	respond(w, r, out, err)
}

// NearbyStations handles GET /stations/nearby?lat=&lng=.
func (c *Controller) NearbyStations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fields := map[string]string{}
	coord := func(name string, limit float64) float64 {
		v, err := strconv.ParseFloat(q.Get(name), 64)
		if err != nil || math.IsNaN(v) || math.Abs(v) > limit {
			fields[name] = "พิกัดไม่ถูกต้อง"
		}
		return v
	}
	p := geo.Point{Lat: coord("lat", 90), Lng: coord("lng", 180)}
	if len(fields) > 0 {
		httpx.Error(w, r, apperr.Validation(fields))
		return
	}
	out, err := c.svc.StationsNear(r.Context(), p)
	respond(w, r, out, err)
}

// maxQuery is longer than any project name.
const maxQuery = 100

// ProjectPlaces handles GET /places/projects?q=.
func (c *Controller) ProjectPlaces(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len([]rune(q)) > maxQuery {
		httpx.Error(w, r, apperr.Validation(map[string]string{"q": fmt.Sprintf("ต้องไม่เกิน %d ตัวอักษร", maxQuery)}))
		return
	}
	out, err := c.svc.ProjectPlaces(r.Context(), q)
	respond(w, r, out, err)
}

// Categories handles GET /categories.
func (c *Controller) Categories(w http.ResponseWriter, r *http.Request) {
	out, err := c.svc.Categories(r.Context())
	respond(w, r, out, err)
}

func respond(w http.ResponseWriter, r *http.Request, data any, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, data)
}

func limitParam(r *http.Request, rule httpx.PageRule) (int, error) {
	q, err := httpx.ParseCursor(r, httpx.CursorRule(rule))
	return q.Limit, err
}

// projectFilter reads the filters of GET /projects. Prices arrive in baht.
func projectFilter(q url.Values) (ProjectFilter, error) {
	const badChoice = "ค่าที่เลือกไม่ถูกต้อง"
	fields := map[string]string{}
	f := ProjectFilter{Status: ProjectStatus(q.Get("status")), Type: PropertyType(q.Get("type")), Line: q.Get("line"), Sort: SortNewest}
	if f.Status != "" && !f.Status.Valid() {
		fields["status"] = badChoice
	}
	if f.Type != "" && !f.Type.ForProject() {
		fields["type"] = badChoice
	}
	if f.Line != "" && !ValidLine(f.Line) {
		fields["line"] = badChoice
	}
	if s := q.Get("sort"); s != "" {
		if f.Sort = ProjectSort(s); !f.Sort.Valid() {
			fields["sort"] = badChoice
		}
	}
	if s := q.Get("featured"); s != "" {
		if s != "true" && s != "false" {
			fields["featured"] = badChoice
		}
		b := s == "true"
		f.Featured = &b
	}
	price := func(name string) *int64 {
		s := q.Get(name)
		if s == "" {
			return nil
		}
		v, err := strconv.ParseFloat(s, 64)
		// The upper bound keeps satang inside int64; no property costs a trillion baht.
		if err != nil || math.IsNaN(v) || v < 0 || v > 1e12 {
			fields[name] = "ราคาไม่ถูกต้อง"
			return nil
		}
		satang := money.Satang(v)
		return &satang
	}
	f.MinPrice, f.MaxPrice = price("minPrice"), price("maxPrice")
	if len(fields) > 0 {
		return f, apperr.Validation(fields)
	}
	return f, nil
}

// clientIP is the connection's address. Behind a proxy this is the proxy (follow-up: trusted X-Forwarded-For).
func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
