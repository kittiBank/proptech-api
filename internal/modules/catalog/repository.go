package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/geo"
)

// Repository reads and writes the catalog tables, in the caller's transaction when there is one.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on g.
func NewRepository(g *gorm.DB) *Repository { return &Repository{db: g} }

// isPublic is the condition for listings (alias l) anyone may see.
const isPublic = "l.status = 'published' AND NOT l.hidden AND (l.expires_at IS NULL OR l.expires_at > now())"

// ListingBySlug returns the listing in any state, or nil.
func (r *Repository) ListingBySlug(ctx context.Context, slug string) (*Listing, error) {
	return take[Listing](db.Conn(ctx, r.db).Where("slug = ?", slug), "find listing")
}

// NearbyListing is a listing and its straight-line distance.
type NearbyListing struct {
	Listing
	DistanceM float64
}

// NearbyListings returns public listings within radius metres of origin, those offering mode first,
// then the closest.
func (r *Repository) NearbyListings(ctx context.Context, origin *Listing, mode ListingMode, radius, limit int) ([]NearbyListing, error) {
	deal := DealSale
	if mode == ModeRent {
		deal = DealRent
	}
	var out []NearbyListing
	err := db.Conn(ctx, r.db).Table("listings l").Select("l.*, ST_Distance(l.point, ?) AS distance_m", origin.Point).
		Where(isPublic).Where("l.id <> ? AND ST_DWithin(l.point, ?, ?)", origin.ID, origin.Point, radius).
		Order(orderBy("(l.deal IN (?, 'both')) DESC, distance_m, l.id", deal)).Limit(limit).Scan(&out).Error
	return out, wrap(err, "nearby listings")
}

// Photos returns the listings' photos without floor plans, cover first.
func (r *Repository) Photos(ctx context.Context, listingIDs []uuid.UUID) ([]ListingPhoto, error) {
	var out []ListingPhoto
	err := db.Conn(ctx, r.db).Where("listing_id IN ?", listingIDs).Order("listing_id, is_floor_plan, position").Find(&out).Error
	return out, wrap(err, "listing photos")
}

// StationWalk is a station and the walking distance to it.
type StationWalk struct {
	ListingID uuid.UUID
	Code      string
	Name      string
	LineID    string
	DistanceM int
}

// ListingStations returns the stations stored for the listings, closest first.
func (r *Repository) ListingStations(ctx context.Context, listingIDs []uuid.UUID) ([]StationWalk, error) {
	var out []StationWalk
	err := db.Conn(ctx, r.db).Table("listing_stations ls").Joins("JOIN stations s ON s.id = ls.station_id").
		Select("ls.listing_id, s.code, s.name, s.line_id, ls.distance_m").
		Where("ls.listing_id IN ?", listingIDs).Order("ls.listing_id, ls.distance_m, ls.station_id").Scan(&out).Error
	return out, wrap(err, "listing stations")
}

// Walk says how straight-line distance becomes walking distance, and how far and how many to return.
type Walk struct {
	Factor float64
	MaxM   int
	Limit  int
}

// StationsNear returns the closest stations to p within w.
func (r *Repository) StationsNear(ctx context.Context, p geo.Point, w Walk) ([]StationWalk, error) {
	var out []StationWalk
	err := db.Conn(ctx, r.db).Table("stations s").
		Select("s.code, s.name, s.line_id, round(ST_Distance(s.point, ?) * ?)::int AS distance_m", p, w.Factor).
		Where("ST_DWithin(s.point, ?, ?)", p, float64(w.MaxM)/w.Factor).
		Order("distance_m, s.code").Limit(w.Limit).Scan(&out).Error
	return out, wrap(err, "stations near a point")
}

// PlaceNear is a point of interest and its straight-line distance.
type PlaceNear struct {
	Name      string
	Category  string
	DistanceM int
}

// PlacesNear returns the closest points of interest to p.
func (r *Repository) PlacesNear(ctx context.Context, p geo.Point, radius, limit int) ([]PlaceNear, error) {
	var out []PlaceNear
	err := db.Conn(ctx, r.db).Table("places").
		Select("name, category, round(ST_Distance(point, ?))::int AS distance_m", p).
		Where("ST_DWithin(point, ?, ?)", p, radius).Order("distance_m, name").Limit(limit).Scan(&out).Error
	return out, wrap(err, "places near a point")
}

// CountListings counts public listings. where narrows them (alias l), e.g. "l.poster_id = ?".
func (r *Repository) countListings(ctx context.Context, where string, args ...any) (int, error) {
	var n int64
	err := db.Conn(ctx, r.db).Table("listings l").Where(isPublic).Where(where, args...).Count(&n).Error
	return int(n), wrap(err, "count listings")
}

// PosterCount counts the user's public listings posted as kind.
func (r *Repository) PosterCount(ctx context.Context, posterID uuid.UUID, kind PosterKind) (int, error) {
	return r.countListings(ctx, "l.poster_id = ? AND l.poster_kind = ?", posterID, kind)
}

// ProjectListingCounts counts public listings per project.
func (r *Repository) ProjectListingCounts(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	var rows []struct {
		ProjectID uuid.UUID
		N         int
	}
	err := db.Conn(ctx, r.db).Table("listings l").Select("l.project_id, count(*) AS n").
		Where(isPublic).Where("l.project_id IN ?", projectIDs).Group("l.project_id").Scan(&rows).Error
	out := make(map[uuid.UUID]int, len(rows))
	for _, x := range rows {
		out[x.ProjectID] = x.N
	}
	return out, wrap(err, "count project listings")
}

// AgentCounts counts the agent's public listings; one offering both counts under buy and rent.
func (r *Repository) AgentCounts(ctx context.Context, userID uuid.UUID) (AgentCountsDTO, error) {
	var out AgentCountsDTO
	err := db.Conn(ctx, r.db).Table("listings l").
		Select(`count(*) AS "all", count(*) FILTER (WHERE l.deal <> 'rent') AS buy, count(*) FILTER (WHERE l.deal <> 'sale') AS rent`).
		Where(isPublic).Where("l.poster_id = ? AND l.poster_kind = 'agent'", userID).Scan(&out).Error
	return out, wrap(err, "count agent listings")
}

// StationCount is a station and how many public listings have it as their closest one.
type StationCount struct {
	Code   string
	Name   string
	LineID string
	N      int
}

// StationCounts counts public listings per closest station, busiest first; only posterID's agent
// listings when given. limit 0 = all.
func (r *Repository) StationCounts(ctx context.Context, posterID *uuid.UUID, limit int) ([]StationCount, error) {
	g := db.Conn(ctx, r.db)
	closest := g.Table("listing_stations ls").Joins("JOIN listings l ON l.id = ls.listing_id").
		Select("DISTINCT ON (ls.listing_id) ls.station_id").Where(isPublic).
		Order("ls.listing_id, ls.distance_m, ls.station_id")
	if posterID != nil {
		closest = closest.Where("l.poster_id = ? AND l.poster_kind = 'agent'", *posterID)
	}
	q := g.Table("(?) c", closest).Joins("JOIN stations s ON s.id = c.station_id").
		Select("s.code, s.name, s.line_id, count(*) AS n").Group("s.code, s.name, s.line_id").Order("n DESC, s.code")
	if limit > 0 {
		q = q.Limit(limit)
	}
	var out []StationCount
	return out, wrap(q.Scan(&out).Error, "count listings per station")
}

// Lines returns the transit lines in order.
func (r *Repository) Lines(ctx context.Context) ([]TransitLine, error) {
	var out []TransitLine
	return out, wrap(db.Conn(ctx, r.db).Order("position").Find(&out).Error, "list transit lines")
}

// Stations returns every station in line order.
func (r *Repository) Stations(ctx context.Context) ([]Station, error) {
	var out []Station
	return out, wrap(db.Conn(ctx, r.db).Order("line_id, position").Find(&out).Error, "list stations")
}

// Categories returns the property types in order.
func (r *Repository) Categories(ctx context.Context) ([]Category, error) {
	var out []Category
	return out, wrap(db.Conn(ctx, r.db).Order("position").Find(&out).Error, "list categories")
}

// TypeCounts counts public listings per property type.
func (r *Repository) TypeCounts(ctx context.Context) (map[PropertyType]int, error) {
	var rows []struct {
		Type PropertyType
		N    int
	}
	err := db.Conn(ctx, r.db).Table("listings l").Select("l.type, count(*) AS n").Where(isPublic).Group("l.type").Scan(&rows).Error
	out := make(map[PropertyType]int, len(rows))
	for _, x := range rows {
		out[x.Type] = x.N
	}
	return out, wrap(err, "count listings per type")
}

// ProjectRow is a project with its developer and closest station.
type ProjectRow struct {
	Project
	DeveloperName string
	StationCode   *string
	StationName   *string
	StationLine   *string
	StationWalkM  *int
	DistanceM     float64
}

// projects starts a query over projects (p) with the developer (d) and the closest station in w (s).
func (r *Repository) projects(ctx context.Context, w Walk) *gorm.DB {
	return db.Conn(ctx, r.db).Table("projects p").Joins("JOIN developers d ON d.id = p.developer_id").
		Joins(`LEFT JOIN LATERAL (
			SELECT st.code, st.name, st.line_id, round(ST_Distance(st.point, p.point) * ?)::int AS walk_m
			FROM stations st WHERE ST_DWithin(st.point, p.point, ?)
			ORDER BY walk_m, st.code LIMIT 1) s ON true`, w.Factor, float64(w.MaxM)/w.Factor)
}

const projectColumns = `p.*, d.name AS developer_name, s.code AS station_code, s.name AS station_name,
	s.line_id AS station_line, s.walk_m AS station_walk_m`

// ProjectFilter narrows GET /projects. Prices are satang.
type ProjectFilter struct {
	Status             ProjectStatus
	Type               PropertyType
	Line               string
	MinPrice, MaxPrice *int64
	Featured           *bool
	Sort               ProjectSort
	Offset, Limit      int
}

func (f ProjectFilter) apply(q *gorm.DB) *gorm.DB {
	if f.Type != "" {
		q = q.Where("p.type = ?", f.Type)
	}
	if f.Line != "" {
		q = q.Where("s.line_id = ?", f.Line)
	}
	if f.MinPrice != nil {
		q = q.Where("p.starting_price >= ?", *f.MinPrice)
	}
	if f.MaxPrice != nil {
		q = q.Where("p.starting_price <= ?", *f.MaxPrice)
	}
	if f.Featured != nil {
		q = q.Where("p.is_featured = ?", *f.Featured)
	}
	return q
}

// projectOrder maps each sort to its ORDER BY; ids break ties so pages don't overlap.
var projectOrder = map[ProjectSort]string{
	SortNewest:     "p.launched_at DESC, p.id",
	SortPriceAsc:   "p.starting_price, p.id",
	SortPriceDesc:  "p.starting_price DESC, p.id",
	SortCompletion: "p.completion_year, p.launched_at, p.id",
}

// ListProjects returns one page.
func (r *Repository) ListProjects(ctx context.Context, f ProjectFilter, w Walk) ([]ProjectRow, error) {
	q := f.apply(r.projects(ctx, w))
	if f.Status != "" {
		q = q.Where("p.status = ?", f.Status)
	}
	var out []ProjectRow
	err := q.Select(projectColumns).Order(projectOrder[f.Sort]).Offset(f.Offset).Limit(f.Limit).Scan(&out).Error
	return out, wrap(err, "list projects")
}

// ProjectStatusCounts counts projects per status for the filters other than status.
func (r *Repository) ProjectStatusCounts(ctx context.Context, f ProjectFilter, w Walk) (map[ProjectStatus]int, error) {
	var rows []struct {
		Status ProjectStatus
		N      int
	}
	err := f.apply(r.projects(ctx, w)).Select("p.status, count(*) AS n").Group("p.status").Scan(&rows).Error
	out := make(map[ProjectStatus]int, len(rows))
	for _, x := range rows {
		out[x.Status] = x.N
	}
	return out, wrap(err, "count projects")
}

// ProjectBySlug returns the project, or nil.
func (r *Repository) ProjectBySlug(ctx context.Context, slug string, w Walk) (*ProjectRow, error) {
	var out []ProjectRow
	err := r.projects(ctx, w).Select(projectColumns).Where("p.slug = ?", slug).Scan(&out).Error
	if err != nil || len(out) == 0 {
		return nil, wrap(err, "find project")
	}
	return &out[0], nil
}

// NearbyProjects returns other projects within radius metres, closest first.
func (r *Repository) NearbyProjects(ctx context.Context, origin *ProjectRow, w Walk, radius, limit int) ([]ProjectRow, error) {
	var out []ProjectRow
	err := r.projects(ctx, w).Select(projectColumns+", ST_Distance(p.point, ?) AS distance_m", origin.Point).
		Where("p.id <> ? AND ST_DWithin(p.point, ?, ?)", origin.ID, origin.Point, radius).
		Order("distance_m, p.id").Limit(limit).Scan(&out).Error
	return out, wrap(err, "nearby projects")
}

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// SearchProjects returns projects whose name contains term, those starting with it first.
func (r *Repository) SearchProjects(ctx context.Context, term string, limit int) ([]Project, error) {
	esc := likeEscape.Replace(term)
	var out []Project
	err := db.Conn(ctx, r.db).Where("name ILIKE ?", "%"+esc+"%").
		Order(orderBy("(name ILIKE ?) DESC, name", esc+"%")).Limit(limit).Find(&out).Error
	return out, wrap(err, "search projects")
}

// ProjectNames returns the names by id.
func (r *Repository) ProjectNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	var ps []Project
	err := db.Conn(ctx, r.db).Select("id", "name").Where("id IN ?", ids).Find(&ps).Error
	out := make(map[uuid.UUID]string, len(ps))
	for _, p := range ps {
		out[p.ID] = p.Name
	}
	return out, wrap(err, "project names")
}

// ProjectParts is what the project page shows besides the project itself.
type ProjectParts struct {
	Photos            []ProjectPhoto
	Units             []ProjectUnitType
	Milestones        []ProjectMilestone
	DeveloperProjects int64
}

// ProjectParts loads the project page's lists.
func (r *Repository) ProjectParts(ctx context.Context, p *Project) (ProjectParts, error) {
	g := db.Conn(ctx, r.db)
	var out ProjectParts
	err := errors.Join(
		g.Where("project_id = ?", p.ID).Order("position").Find(&out.Photos).Error,
		g.Where("project_id = ?", p.ID).Order("position").Find(&out.Units).Error,
		g.Where("project_id = ?", p.ID).Order("position").Find(&out.Milestones).Error,
		g.Model(&Project{}).Where("developer_id = ?", p.DeveloperID).Count(&out.DeveloperProjects).Error,
	)
	return out, wrap(err, "project page")
}

// UserListings returns everything the user posted, oldest first.
func (r *Repository) UserListings(ctx context.Context, userID uuid.UUID) ([]Listing, error) {
	var out []Listing
	return out, wrap(db.Conn(ctx, r.db).Where("poster_id = ?", userID).Order("created_at, id").Find(&out).Error, "user listings")
}

// CloseUserListings takes down every listing of the user that isn't closed yet.
func (r *Repository) CloseUserListings(ctx context.Context, userID uuid.UUID, at time.Time) (int64, error) {
	res := db.Conn(ctx, r.db).Model(&Listing{}).Where("poster_id = ? AND status <> ?", userID, ListingClosed).
		Updates(map[string]any{"status": ListingClosed, "closed_reason": ClosedRemoved, "closed_at": at})
	return res.RowsAffected, wrap(res.Error, "close user listings")
}

// EraseUserListings hides the user's listings for good and removes what they wrote and photographed.
func (r *Repository) EraseUserListings(ctx context.Context, userID uuid.UUID) error {
	g := db.Conn(ctx, r.db)
	mine := g.Model(&Listing{}).Select("id").Where("poster_id = ?", userID)
	if err := g.Where("listing_id IN (?)", mine).Delete(&ListingPhoto{}).Error; err != nil {
		return wrap(err, "delete user listing photos")
	}
	return wrap(g.Model(&Listing{}).Where("poster_id = ?", userID).Updates(map[string]any{
		"hidden": true, "description": "", "house_no": nil, "soi": nil, "road": nil, "address": "", "video_url": nil, "exact_location": false,
	}).Error, "erase user listings")
}

// orderBy is an ORDER BY with values in it. Order silently ignores a plain gorm.Expr.
func orderBy(sql string, vars ...any) clause.OrderBy {
	return clause.OrderBy{Expression: clause.Expr{SQL: sql, Vars: vars}}
}

func take[T any](q *gorm.DB, op string) (*T, error) {
	var v T
	err := q.Take(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, wrap(err, op)
	}
	return &v, nil
}

func wrap(err error, op string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", op, err)
}
