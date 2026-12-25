package catalog

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/modules/identity"
	"github.com/kittiBank/proptech-api/internal/modules/viewing"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/geo"
	"github.com/kittiBank/proptech-api/internal/platform/money"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
)

// Repo is the catalog tables (Repository).
type Repo interface {
	ListingBySlug(ctx context.Context, slug string) (*Listing, error)
	NearbyListings(ctx context.Context, origin *Listing, mode ListingMode, radius, limit int) ([]NearbyListing, error)
	Photos(ctx context.Context, listingIDs []uuid.UUID) ([]ListingPhoto, error)
	ListingStations(ctx context.Context, listingIDs []uuid.UUID) ([]StationWalk, error)
	StationsNear(ctx context.Context, p geo.Point, w Walk) ([]StationWalk, error)
	PlacesNear(ctx context.Context, p geo.Point, radius, limit int) ([]PlaceNear, error)
	PosterCount(ctx context.Context, posterID uuid.UUID, kind PosterKind) (int, error)
	ProjectListingCounts(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]int, error)
	AgentCounts(ctx context.Context, userID uuid.UUID) (AgentCountsDTO, error)
	StationCounts(ctx context.Context, posterID *uuid.UUID, limit int) ([]StationCount, error)
	Lines(ctx context.Context) ([]TransitLine, error)
	Stations(ctx context.Context) ([]Station, error)
	Categories(ctx context.Context) ([]Category, error)
	TypeCounts(ctx context.Context) (map[PropertyType]int, error)
	ListProjects(ctx context.Context, f ProjectFilter, w Walk) ([]ProjectRow, error)
	ProjectStatusCounts(ctx context.Context, f ProjectFilter, w Walk) (map[ProjectStatus]int, error)
	ProjectBySlug(ctx context.Context, slug string, w Walk) (*ProjectRow, error)
	NearbyProjects(ctx context.Context, origin *ProjectRow, w Walk, radius, limit int) ([]ProjectRow, error)
	SearchProjects(ctx context.Context, term string, limit int) ([]Project, error)
	ProjectNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error)
	ProjectParts(ctx context.Context, p *Project) (ProjectParts, error)
	UserListings(ctx context.Context, userID uuid.UUID) ([]Listing, error)
	CloseUserListings(ctx context.Context, userID uuid.UUID, at time.Time) (int64, error)
	EraseUserListings(ctx context.Context, userID uuid.UUID) error
}

// People looks up who posts listings (identity.Service).
type People interface {
	Posters(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]identity.Poster, error)
	AgentBySlug(ctx context.Context, slug string) (*identity.Poster, error)
}

// Leads records enquiries (viewing.LeadService).
type Leads interface {
	AddEnquiry(ctx context.Context, e viewing.Enquiry) (*viewing.Lead, error)
}

// Files gives public photo URLs (storage.Client).
type Files interface {
	PublicObjectURL(bucket, key string) string
}

// Config holds the rules of the public pages.
type Config struct {
	NearbyRadiusM            int
	WalkFactor               float64
	StationPageM             int
	StationSearchM           int
	StationMax               int
	PlacesRadiusM, PlacesMax int
	EnquiryLimit             ratelimit.Rule
	DefaultResponseMinutes   int
	DefaultLanguages         []string
	PhotoBucket              string
}

// Deps are the service's collaborators.
type Deps struct {
	Repo   Repo
	People People
	Leads  Leads
	Files  Files
	Limits ratelimit.Checker
	Clock  clock.Clock
}

// Service is the public catalog.
type Service struct {
	Deps
	cfg Config
}

// NewService wires the service.
func NewService(d Deps, cfg Config) *Service { return &Service{Deps: d, cfg: cfg} }

const (
	maxAgentAreas    = 6
	maxPlaceProjects = 5
	// buddhistOffset turns the stored Buddhist year into the year the FE expects.
	buddhistOffset = 543
)

// Property returns the listing page. A listing that is no longer live has Closed set.
func (s *Service) Property(ctx context.Context, slug string) (*PropertyDetailDTO, error) {
	l, err := s.visible(ctx, slug)
	if err != nil {
		return nil, err
	}
	cards, posters, err := s.cards(ctx, []Listing{*l}, ModeBuy)
	if err != nil {
		return nil, err
	}
	walks, err := s.Repo.ListingStations(ctx, []uuid.UUID{l.ID})
	if err != nil {
		return nil, err
	}
	loc, err := s.location(ctx, l.Address, publicPoint(l), walks)
	if err != nil {
		return nil, err
	}
	active, err := s.Repo.PosterCount(ctx, l.PosterID, l.PosterKind)
	if err != nil {
		return nil, err
	}
	out := &PropertyDetailDTO{
		PropertyDTO: cards[0], Code: l.Code, Description: l.Description, UpdatedAt: l.UpdatedAt.UTC(),
		TotalFloors: l.TotalFloors, Furnishing: l.Furnishing, Facing: l.Facing, CommonFee: bahtPtr(l.CommonFee),
		DepositMonths: l.DepositMonths, AdvanceMonths: l.AdvanceMonths, MinContractMonths: l.MinContractMonths,
		Features: list(l.Features), Facilities: list(l.Facilities), Highlights: list(l.Highlights),
		Location: loc, Poster: s.poster(posters[l.PosterID], publicKind(l.PosterKind), active),
	}
	if l.Parking != nil {
		out.Parking = *l.Parking
	}
	if l.YearBuilt != nil {
		y := *l.YearBuilt - buddhistOffset
		out.YearBuilt = &y
	}
	if reason, at := l.closure(s.Clock.Now()); reason != "" {
		out.Closed = &ClosureDTO{Reason: reason}
		if at != nil {
			out.Closed.ClosedAt = at.UTC()
		}
	}
	return out, nil
}

// visible returns the listing if the public may know about it (live or taken down), else not found.
func (s *Service) visible(ctx context.Context, slug string) (*Listing, error) {
	l, err := s.Repo.ListingBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if l == nil || l.Hidden || l.Status == ListingPendingReview || l.Status == ListingRejected {
		return nil, apperr.NotFound("listing")
	}
	return l, nil
}

// NearbyProperties returns live listings around the listing, the same mode first. The page of a closed
// listing shows them too.
func (s *Service) NearbyProperties(ctx context.Context, slug string, limit int) ([]NearbyPropertyDTO, error) {
	l, err := s.visible(ctx, slug)
	if err != nil {
		return nil, err
	}
	mode := l.mode(ModeBuy)
	near, err := s.Repo.NearbyListings(ctx, l, mode, s.cfg.NearbyRadiusM, limit)
	if err != nil {
		return nil, err
	}
	ls := make([]Listing, len(near))
	for i := range near {
		ls[i] = near[i].Listing
	}
	cards, _, err := s.cards(ctx, ls, mode)
	if err != nil {
		return nil, err
	}
	out := make([]NearbyPropertyDTO, len(cards))
	for i := range cards {
		out[i] = NearbyPropertyDTO{PropertyDTO: cards[i], Distance: metres(near[i].DistanceM)}
	}
	return out, nil
}

// cards builds the listing cards and returns the posters it looked up. want picks the price of a
// listing that is for sale and for rent.
func (s *Service) cards(ctx context.Context, ls []Listing, want ListingMode) ([]PropertyDTO, map[uuid.UUID]identity.Poster, error) {
	if len(ls) == 0 {
		return []PropertyDTO{}, nil, nil
	}
	var listingIDs, posterIDs, projectIDs []uuid.UUID
	for i := range ls {
		listingIDs = append(listingIDs, ls[i].ID)
		posterIDs = append(posterIDs, ls[i].PosterID)
		if ls[i].ProjectID != nil {
			projectIDs = append(projectIDs, *ls[i].ProjectID)
		}
	}
	photos, err := s.Repo.Photos(ctx, listingIDs)
	if err != nil {
		return nil, nil, err
	}
	walks, err := s.Repo.ListingStations(ctx, listingIDs)
	if err != nil {
		return nil, nil, err
	}
	posters, err := s.People.Posters(ctx, posterIDs)
	if err != nil {
		return nil, nil, err
	}
	var names map[uuid.UUID]string
	if len(projectIDs) > 0 {
		if names, err = s.Repo.ProjectNames(ctx, projectIDs); err != nil {
			return nil, nil, err
		}
	}
	gallery := map[uuid.UUID][]ImageDTO{}
	for _, p := range photos {
		gallery[p.ListingID] = append(gallery[p.ListingID], s.image(p.ObjectKey, p.Alt))
	}
	closest := map[uuid.UUID]StationWalk{}
	for _, w := range walks { // closest first
		if _, ok := closest[w.ListingID]; !ok {
			closest[w.ListingID] = w
		}
	}

	out := make([]PropertyDTO, len(ls))
	for i := range ls {
		l := &ls[i]
		mode := l.mode(want)
		d := PropertyDTO{
			ID: l.ID, Slug: l.Slug, Title: l.Title, ProjectName: l.ProjectName, Mode: mode, Type: l.Type,
			Price: money.Baht(l.price(mode)), Area: l.Area, LandSize: l.LandSize, Bedrooms: l.Bedrooms, Bathrooms: l.Bathrooms,
			Floor: l.Floor, District: l.District, Point: publicPoint(l), Gallery: list(gallery[l.ID]),
			ViewCount: l.ViewCount, IsVerified: l.IsVerified, Highlight: l.Highlight,
			Agent: CardAgentDTO{Name: posters[l.PosterID].Name, Kind: publicKind(l.PosterKind)},
		}
		if l.ProjectID != nil {
			if n, ok := names[*l.ProjectID]; ok {
				d.ProjectName = &n
			}
		}
		if l.LocationID != nil {
			d.LocationID = *l.LocationID
		}
		if l.PublishedAt != nil {
			d.PostedAt = l.PublishedAt.UTC()
		}
		if len(d.Gallery) > 0 {
			d.Image = d.Gallery[0]
		}
		if w, ok := closest[l.ID]; ok {
			st := w.dto()
			d.Station, d.StationDistance = &st, &w.DistanceM
		}
		out[i] = d
	}
	return out, posters, nil
}

func (s *Service) location(ctx context.Context, address string, p geo.Point, walks []StationWalk) (LocationDTO, error) {
	near, err := s.Repo.PlacesNear(ctx, p, s.cfg.PlacesRadiusM, s.cfg.PlacesMax)
	if err != nil {
		return LocationDTO{}, err
	}
	out := LocationDTO{Address: address, Point: p, Stations: stationDTOs(walks), Places: make([]NearbyPlaceDTO, len(near))}
	for i, n := range near {
		out.Places[i] = NearbyPlaceDTO{Name: n.Name, Category: n.Category, Distance: n.DistanceM}
	}
	return out, nil
}

func (s *Service) poster(p identity.Poster, kind PosterKind, active int) PosterDTO {
	out := PosterDTO{
		ID: p.ID, Name: p.Name, Kind: kind, Phone: p.Phone, LineID: p.LineID, MemberSince: p.MemberSince.UTC(),
		ActiveListings: active, PhoneVerified: p.PhoneVerified, IDVerified: p.IDVerified,
		ResponseMinutes: s.cfg.DefaultResponseMinutes, Languages: s.cfg.DefaultLanguages,
	}
	// An agent selling their own home posts as an owner: no company or link to the agent page.
	if a := p.Agent; a != nil && kind == PosterAgent {
		out.Company, out.ProfileSlug, out.ResponseMinutes = a.Company, a.Slug, a.ResponseMinutes
		out.Languages = list(a.Languages)
	}
	return out
}

var thaiPhone = regexp.MustCompile(`^0\d{8,9}$`)

// Enquire sends the enquiry form to the lister. userID is nil for guests; ip limits the rate.
func (s *Service) Enquire(ctx context.Context, slug, ip string, userID *uuid.UUID, req EnquiryRequest) (*CreatedDTO, error) {
	name, message := strings.TrimSpace(req.Name), strings.TrimSpace(req.Message)
	phone := digits(req.Phone)
	fields := map[string]string{}
	if name == "" {
		fields["name"] = "กรุณากรอกข้อมูล"
	}
	if message == "" {
		fields["message"] = "กรุณากรอกข้อมูล"
	}
	if !thaiPhone.MatchString(phone) {
		fields["phone"] = "กรอกเบอร์โทร 9–10 หลัก เช่น 0812345678"
	}
	if len(fields) > 0 {
		return nil, apperr.Validation(fields)
	}
	l, err := s.visible(ctx, slug)
	if err != nil {
		return nil, err
	}
	if reason, _ := l.closure(s.Clock.Now()); reason != "" {
		return nil, apperr.NotFound("listing")
	}
	res, err := s.Limits.Allow(ctx, s.cfg.EnquiryLimit, ip)
	if err != nil {
		return nil, err
	}
	if !res.Allowed {
		return nil, apperr.RateLimited()
	}
	e := viewing.Enquiry{ListingID: l.ID, ListerID: l.PosterID, BuyerID: userID, Name: name, Phone: phone, Message: message}
	if userID != nil {
		us, err := s.People.Posters(ctx, []uuid.UUID{*userID})
		if err != nil {
			return nil, err
		}
		u := us[*userID]
		e.PhoneVerified = u.PhoneVerified && digits(u.Phone) == phone
	}
	lead, err := s.Leads.AddEnquiry(ctx, e)
	if err != nil {
		return nil, err
	}
	return &CreatedDTO{ID: lead.ID, CreatedAt: lead.CreatedAt.UTC()}, nil
}

// Projects returns one page of projects and the counts per status (which ignore the status filter).
func (s *Service) Projects(ctx context.Context, f ProjectFilter) ([]ProjectDTO, map[string]int, error) {
	byStatus, err := s.Repo.ProjectStatusCounts(ctx, f, s.pageWalk(1))
	if err != nil {
		return nil, nil, err
	}
	counts := map[string]int{"all": 0}
	for _, st := range []ProjectStatus{ProjectPreSale, ProjectUnderConstruction, ProjectReady} {
		counts[string(st)] = byStatus[st]
		counts["all"] += byStatus[st]
	}
	rows, err := s.Repo.ListProjects(ctx, f, s.pageWalk(1))
	if err != nil {
		return nil, nil, err
	}
	out := make([]ProjectDTO, len(rows))
	for i := range rows {
		out[i] = s.projectCard(&rows[i])
	}
	return out, counts, nil
}

// Project returns the project page.
func (s *Service) Project(ctx context.Context, slug string) (*ProjectDetailDTO, error) {
	p, err := s.project(ctx, slug)
	if err != nil {
		return nil, err
	}
	parts, err := s.Repo.ProjectParts(ctx, &p.Project)
	if err != nil {
		return nil, err
	}
	counts, err := s.Repo.ProjectListingCounts(ctx, []uuid.UUID{p.ID})
	if err != nil {
		return nil, err
	}
	walks, err := s.Repo.StationsNear(ctx, p.Point, s.pageWalk(s.cfg.StationMax))
	if err != nil {
		return nil, err
	}
	loc, err := s.location(ctx, p.Address, p.Point, walks)
	if err != nil {
		return nil, err
	}
	out := &ProjectDetailDTO{
		ProjectDTO: s.projectCard(p), Gallery: []ImageDTO{}, Description: p.Description, Address: p.Address,
		DeveloperProjects: int(parts.DeveloperProjects), Buildings: p.Buildings, Floors: p.Floors,
		UnitTypes: []UnitTypeDTO{}, Milestones: []MilestoneDTO{}, ProgressUpdatedAt: p.UpdatedAt.UTC(),
		Facilities: list(p.Facilities), SalesPhone: p.SalesPhone, Location: loc, ListingCount: counts[p.ID],
	}
	if p.ProgressUpdatedAt != nil {
		out.ProgressUpdatedAt = p.ProgressUpdatedAt.UTC()
	}
	if p.LandSize != nil {
		out.LandSize = *p.LandSize
	}
	if p.ParkingRatio != nil {
		out.ParkingRatio = *p.ParkingRatio
	}
	if p.ReservationFee != nil {
		out.ReservationFee = money.Baht(*p.ReservationFee)
	}
	if p.PromotionTitle != nil && p.PromotionDetail != nil {
		out.Promotion = &PromotionDTO{Title: *p.PromotionTitle, Detail: *p.PromotionDetail}
	}
	for _, ph := range parts.Photos {
		out.Gallery = append(out.Gallery, s.image(ph.ObjectKey, ph.Alt))
	}
	for _, u := range parts.Units {
		out.UnitTypes = append(out.UnitTypes, UnitTypeDTO{u.ID, u.Name, u.Bedrooms, u.Area, money.Baht(u.Price), u.UnitsLeft})
	}
	for _, m := range parts.Milestones {
		out.Milestones = append(out.Milestones, MilestoneDTO{m.Title, m.Detail, m.DateLabel, m.State})
	}
	return out, nil
}

// NearbyProjects returns other projects around the project, closest first.
func (s *Service) NearbyProjects(ctx context.Context, slug string, limit int) ([]NearbyProjectDTO, error) {
	p, err := s.project(ctx, slug)
	if err != nil {
		return nil, err
	}
	rows, err := s.Repo.NearbyProjects(ctx, p, s.pageWalk(1), s.cfg.NearbyRadiusM, limit)
	if err != nil {
		return nil, err
	}
	out := make([]NearbyProjectDTO, len(rows))
	for i := range rows {
		out[i] = NearbyProjectDTO{ProjectDTO: s.projectCard(&rows[i]), Distance: metres(rows[i].DistanceM)}
	}
	return out, nil
}

func (s *Service) project(ctx context.Context, slug string) (*ProjectRow, error) {
	p, err := s.Repo.ProjectBySlug(ctx, slug, s.pageWalk(1))
	if err == nil && p == nil {
		err = apperr.NotFound("project")
	}
	return p, err
}

func (s *Service) projectCard(p *ProjectRow) ProjectDTO {
	out := ProjectDTO{
		ID: p.ID, Slug: p.Slug, Name: p.Name, Developer: p.DeveloperName, Type: p.Type,
		District: p.District + ", " + shortProvince(p.Province), StartingPrice: money.Baht(p.StartingPrice), Status: p.Status,
		Progress: p.Progress, CompletionYear: p.CompletionYear, Units: p.Units, UnitsLeft: p.UnitsLeft,
		Image: s.image(p.CoverKey, p.CoverAlt), Summary: p.Summary, StationDistance: p.StationWalkM,
		SizeRange: SizeRangeDTO{p.SizeMin, p.SizeMax, p.SizeUnit}, LaunchedAt: p.LaunchedAt.Format(time.DateOnly), IsFeatured: p.IsFeatured,
	}
	if p.StationCode != nil && p.StationLine != nil && p.StationName != nil {
		out.Station = &StationDTO{Line: *p.StationLine, Code: *p.StationCode, Name: *p.StationName}
	}
	return out
}

// ProjectPlaces finds projects by name, to fill in a listing's address.
func (s *Service) ProjectPlaces(ctx context.Context, q string) ([]ProjectPlaceDTO, error) {
	out := []ProjectPlaceDTO{}
	if q = strings.TrimSpace(q); q == "" {
		return out, nil
	}
	ps, err := s.Repo.SearchProjects(ctx, q, maxPlaceProjects)
	if err != nil || len(ps) == 0 {
		return out, err
	}
	projectIDs := make([]uuid.UUID, len(ps))
	for i := range ps {
		projectIDs[i] = ps[i].ID
	}
	counts, err := s.Repo.ProjectListingCounts(ctx, projectIDs)
	if err != nil {
		return nil, err
	}
	for i := range ps {
		p := &ps[i]
		d := ProjectPlaceDTO{Name: p.Name, District: p.District, Province: p.Province, Road: p.Road, Point: p.Point, ListingCount: counts[p.ID]}
		if p.Subdistrict != nil {
			d.Subdistrict = *p.Subdistrict
		}
		if p.Type == TypeCondo {
			d.TotalFloors = &p.Floors
		}
		out = append(out, d)
	}
	return out, nil
}

// Agent returns the public agent page.
func (s *Service) Agent(ctx context.Context, slug string) (*AgentDTO, error) {
	p, err := s.People.AgentBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, apperr.NotFound("agent")
	}
	counts, err := s.Repo.AgentCounts(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	areas, err := s.Repo.StationCounts(ctx, &p.ID, maxAgentAreas)
	if err != nil {
		return nil, err
	}
	a := p.Agent
	out := &AgentDTO{
		Slug: a.Slug, Name: p.Name, Company: a.Company, TeamSize: a.TeamSize, About: a.About, YearsExperience: a.YearsExperience,
		MemberSince: p.MemberSince.UTC(), ResponseMinutes: a.ResponseMinutes, Languages: list(a.Languages), Phone: p.Phone, LineID: p.LineID,
		PhoneVerified: p.PhoneVerified, IDVerified: p.IDVerified, WorkingHours: a.WorkingHours, Areas: make([]AgentAreaDTO, len(areas)), Counts: counts,
	}
	for i, x := range areas {
		out.Areas[i] = AgentAreaDTO{Station: StationDTO{Line: x.LineID, Code: x.Code, Name: x.Name}, ListingCount: x.N}
	}
	return out, nil
}

// TransitLines returns every line with its stations and their live listings.
func (s *Service) TransitLines(ctx context.Context) ([]TransitLineDTO, error) {
	lines, err := s.Repo.Lines(ctx)
	if err != nil {
		return nil, err
	}
	stations, err := s.Repo.Stations(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.Repo.StationCounts(ctx, nil, 0)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int, len(rows))
	for _, r := range rows {
		counts[r.Code] = r.N
	}
	byLine := map[string][]AreaDTO{}
	for i := range stations {
		st := &stations[i]
		a := AreaDTO{
			ID: st.AreaID, Name: st.Name, NameEn: st.NameEn, StationCode: st.Code, Point: st.Point,
			Image: s.image(st.ImageKey, st.ImageAlt), ListingCount: counts[st.Code], Description: st.Description,
		}
		if st.MedianPricePerSqm != nil {
			a.MedianPricePerSqm = money.Baht(*st.MedianPricePerSqm)
		}
		byLine[st.LineID] = append(byLine[st.LineID], a)
	}
	out := make([]TransitLineDTO, len(lines))
	for i, l := range lines {
		out[i] = TransitLineDTO{ID: l.ID, Name: l.Name, ShortName: l.ShortName, Stations: list(byLine[l.ID])}
	}
	return out, nil
}

// StationsNear returns the stations within walking distance of p, closest first.
func (s *Service) StationsNear(ctx context.Context, p geo.Point) ([]NearbyStationDTO, error) {
	ws, err := s.Repo.StationsNear(ctx, p, Walk{Factor: s.cfg.WalkFactor, MaxM: s.cfg.StationSearchM, Limit: s.cfg.StationMax})
	return stationDTOs(ws), err
}

// Categories returns the property types with their live listings.
func (s *Service) Categories(ctx context.Context) ([]CategoryDTO, error) {
	cs, err := s.Repo.Categories(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.Repo.TypeCounts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CategoryDTO, len(cs))
	for i, c := range cs {
		out[i] = CategoryDTO{Type: c.Type, Label: c.Label, Description: c.Description, ListingCount: counts[c.Type]}
	}
	return out, nil
}

// pageWalk is the walk shown on listing and project pages.
func (s *Service) pageWalk(limit int) Walk {
	return Walk{Factor: s.cfg.WalkFactor, MaxM: s.cfg.StationPageM, Limit: limit}
}

// image turns an object key into a URL. Sample data stores full URLs; they are used as they are.
func (s *Service) image(key, alt string) ImageDTO {
	if !strings.HasPrefix(key, "https://") {
		key = s.Files.PublicObjectURL(s.cfg.PhotoBucket, key)
	}
	return ImageDTO{Src: key, Alt: alt}
}

func (w StationWalk) dto() StationDTO { return StationDTO{Line: w.LineID, Code: w.Code, Name: w.Name} }

func stationDTOs(ws []StationWalk) []NearbyStationDTO {
	out := make([]NearbyStationDTO, len(ws))
	for i, w := range ws {
		out[i] = NearbyStationDTO{Station: w.dto(), Distance: w.DistanceM}
	}
	return out
}

// publicPoint is where the map shows the listing: about 100 m off when the lister hid the exact spot.
func publicPoint(l *Listing) geo.Point {
	if l.ExactLocation {
		return l.Point
	}
	return l.Point.Rounded()
}

// publicKind is the kind the FE knows: a developer's sales team shows as an agent.
func publicKind(k PosterKind) PosterKind {
	if k == PosterOwner {
		return PosterOwner
	}
	return PosterAgent
}

func shortProvince(p string) string {
	if p == "กรุงเทพมหานคร" {
		return "กรุงเทพฯ"
	}
	return p
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}

func bahtPtr(satang *int64) *float64 {
	if satang == nil {
		return nil
	}
	b := money.Baht(*satang)
	return &b
}

func metres(m float64) int { return int(m + 0.5) }

// list is xs, never nil: the FE expects [] and not null.
func list[S ~[]T, T any](xs S) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}
