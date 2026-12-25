package catalog

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/geo"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/money"
	"github.com/kittiBank/proptech-api/internal/platform/seed"
)

type fxStation struct {
	Station  StationDTO `json:"station"`
	Distance int        `json:"distance"`
}

type fxLine struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ShortName string `json:"shortName"`
	Stations  []struct {
		ID, Name, NameEn, StationCode, Description string
		Point                                      geo.Point
		Image                                      ImageDTO
		MedianPricePerSqm                          float64
	} `json:"stations"`
}

type fxPlace struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Distance int    `json:"distance"`
}

type fxProject struct {
	ProjectDetailDTO
	// These hold FE ids and dates, not uuids and timestamps.
	ID                string `json:"id"`
	ProgressUpdatedAt string `json:"progressUpdatedAt"`
	UnitTypes         []struct {
		Name      string  `json:"name"`
		Bedrooms  int     `json:"bedrooms"`
		Area      float64 `json:"area"`
		Price     float64 `json:"price"`
		UnitsLeft int     `json:"unitsLeft"`
	} `json:"unitTypes"`
}

type fxListing struct {
	ID                string       `json:"id"`
	Code              string       `json:"code"`
	Slug              string       `json:"slug"`
	Title             string       `json:"title"`
	Description       string       `json:"description"`
	ProjectName       *string      `json:"projectName"`
	Mode              ListingMode  `json:"mode"`
	Type              PropertyType `json:"type"`
	Price             float64      `json:"price"`
	Area              float64      `json:"area"`
	LandSize          *float64     `json:"landSize"`
	Bedrooms          int          `json:"bedrooms"`
	Bathrooms         int          `json:"bathrooms"`
	Floor             *int         `json:"floor"`
	TotalFloors       *int         `json:"totalFloors"`
	Parking           *int         `json:"parking"`
	Furnishing        *string      `json:"furnishing"`
	Facing            *string      `json:"facing"`
	YearBuilt         *int         `json:"yearBuilt"`
	CommonFee         *float64     `json:"commonFee"`
	DepositMonths     *int         `json:"depositMonths"`
	AdvanceMonths     *int         `json:"advanceMonths"`
	MinContractMonths *int         `json:"minContractMonths"`
	Highlight         *string      `json:"highlight"`
	Highlights        []string     `json:"highlights"`
	Features          []string     `json:"features"`
	Facilities        []string     `json:"facilities"`
	District          string       `json:"district"`
	LocationID        string       `json:"locationId"`
	Gallery           []ImageDTO   `json:"gallery"`
	IsVerified        bool         `json:"isVerified"`
	ViewCount         int64        `json:"viewCount"`
	PostedAt          string       `json:"postedAt"`
	UpdatedAt         string       `json:"updatedAt"`
	Location          struct {
		Address  string      `json:"address"`
		Point    geo.Point   `json:"point"`
		Stations []fxStation `json:"stations"`
	} `json:"location"`
	Poster struct {
		ID   string     `json:"id"`
		Kind PosterKind `json:"kind"`
	} `json:"poster"`
	Closed *struct {
		Reason   ClosedReason `json:"reason"`
		ClosedAt string       `json:"closedAt"`
	} `json:"closed"`
}

// Seeder loads the FE's sample catalog. Run identity's seeder first: it creates the posters.
func Seeder(g *gorm.DB) seed.Seeder {
	return seed.Seeder{Name: "catalog", Run: func(ctx context.Context, fx seed.Fixtures) error {
		g := db.Conn(ctx, g)
		areas, err := seedTransit(g, fx)
		if err != nil {
			return err
		}
		if err := seedPlaces(g, fx, areas); err != nil {
			return err
		}
		if err := seedCategories(g, fx); err != nil {
			return err
		}
		projects, err := seedProjects(g, fx)
		if err != nil {
			return err
		}
		return seedListings(g, fx, projects)
	}}
}

// stationWithoutArea (กรุงธนบุรี) is on one sample listing, but the FE has no point or area page for it.
const stationWithoutArea = "S7"

func stationID(code string) uuid.UUID { return ids.Seed("station", code) }

// seedTransit returns the point of every area id.
func seedTransit(g *gorm.DB, fx seed.Fixtures) (map[string]geo.Point, error) {
	var in []fxLine
	if err := fx.Load("stations", &in); err != nil {
		return nil, err
	}
	areas := map[string]geo.Point{}
	var lines []TransitLine
	var stations []Station
	for i, l := range in {
		lines = append(lines, TransitLine{ID: l.ID, Name: l.Name, ShortName: l.ShortName, Position: i})
		for j, s := range l.Stations {
			median := money.Satang(s.MedianPricePerSqm)
			areas[s.ID] = s.Point
			stations = append(stations, Station{
				ID: stationID(s.StationCode), Code: s.StationCode, LineID: l.ID, AreaID: s.ID, Name: s.Name, NameEn: s.NameEn,
				Description: s.Description, ImageKey: s.Image.Src, ImageAlt: s.Image.Alt, Point: s.Point, MedianPricePerSqm: &median, Position: j,
			})
		}
	}
	return areas, firstErr("transit", seed.Upsert(g, lines), seed.Upsert(g, stations))
}

// seedPlaces puts each landmark at its distance from its area's station: the FE has no coordinates.
// A landmark near several stations is placed from the first area by id.
func seedPlaces(g *gorm.DB, fx seed.Fixtures, areas map[string]geo.Point) error {
	var in map[string][]fxPlace
	if err := fx.Load("places", &in); err != nil {
		return err
	}
	areaIDs := make([]string, 0, len(in))
	for id := range in {
		areaIDs = append(areaIDs, id)
	}
	slices.Sort(areaIDs)
	seen := map[string]bool{}
	var rows []Place
	for _, area := range areaIDs {
		at, ok := areas[area]
		if !ok {
			return fmt.Errorf("seed places: unknown area %q", area)
		}
		for i, p := range in[area] {
			if seen[p.Name] {
				continue
			}
			seen[p.Name] = true
			bearing := float64(i) * 360 / float64(len(in[area]))
			rows = append(rows, Place{
				ID: ids.Seed("place", p.Name), Name: p.Name, Category: p.Category, Point: at.Offset(float64(p.Distance), bearing),
			})
		}
	}
	return firstErr("places", seed.Upsert(g, rows))
}

func seedCategories(g *gorm.DB, fx seed.Fixtures) error {
	var in []CategoryDTO
	if err := fx.Load("categories", &in); err != nil {
		return err
	}
	rows := make([]Category, len(in))
	for i, c := range in {
		rows[i] = Category{ID: ids.Seed("category", string(c.Type)), Type: c.Type, Label: c.Label, Description: c.Description, Position: i}
	}
	return firstErr("categories", seed.Upsert(g, rows))
}

// seedProjects returns the project id of every project name.
func seedProjects(g *gorm.DB, fx seed.Fixtures) (map[string]uuid.UUID, error) {
	var in []fxProject
	if err := fx.Load("projects", &in); err != nil {
		return nil, err
	}
	byName := map[string]uuid.UUID{}
	devs := map[string]Developer{}
	var projects []Project
	var photos []ProjectPhoto
	var units []ProjectUnitType
	var milestones []ProjectMilestone
	for _, p := range in {
		id, devID := ids.Seed("project", p.ID), ids.Seed("developer", p.Developer)
		byName[p.Name] = id
		phone := digits(p.SalesPhone)
		if _, ok := devs[p.Developer]; !ok {
			devs[p.Developer] = Developer{ID: devID, Name: p.Developer, Slug: "dev-" + devID.String()[:8], SalesPhone: &phone}
		}
		launched, err := day(p.LaunchedAt)
		if err != nil {
			return nil, err
		}
		progressAt, err := day(p.ProgressUpdatedAt)
		if err != nil {
			return nil, err
		}
		district, province, _ := strings.Cut(p.District, ", ")
		fee := money.Satang(p.ReservationFee)
		row := Project{
			ID: id, Slug: p.Slug, Name: p.Name, DeveloperID: devID, Type: p.Type, Status: p.Status, Progress: p.Progress,
			ProgressUpdatedAt: &progressAt, CompletionYear: p.CompletionYear, LaunchedAt: launched, StartingPrice: money.Satang(p.StartingPrice),
			ReservationFee: &fee, Units: p.Units, UnitsLeft: p.UnitsLeft, Buildings: p.Buildings, Floors: p.Floors, LandSize: &p.LandSize,
			ParkingRatio: &p.ParkingRatio, SizeMin: p.SizeRange.Min, SizeMax: p.SizeRange.Max, SizeUnit: p.SizeRange.Unit, Summary: p.Summary,
			Description: p.Description, Facilities: p.Facilities, SalesPhone: p.SalesPhone, District: district, Province: fullProvince(province),
			Address: p.Address, Point: p.Location.Point, CoverKey: p.Image.Src, CoverAlt: p.Image.Alt, IsFeatured: p.IsFeatured,
			CreatedAt: launched, UpdatedAt: progressAt,
		}
		if p.Promotion != nil {
			row.PromotionTitle, row.PromotionDetail = &p.Promotion.Title, &p.Promotion.Detail
		}
		projects = append(projects, row)
		for i, im := range p.Gallery {
			photos = append(photos, ProjectPhoto{ID: child("project_photo", p.ID, i), ProjectID: id, Position: i, ObjectKey: im.Src, Alt: im.Alt})
		}
		for i, u := range p.UnitTypes {
			units = append(units, ProjectUnitType{
				ID: child("project_unit", p.ID, i), ProjectID: id, Name: u.Name, Bedrooms: u.Bedrooms, Area: u.Area,
				Price: money.Satang(u.Price), UnitsLeft: u.UnitsLeft, Position: i,
			})
		}
		for i, m := range p.Milestones {
			milestones = append(milestones, ProjectMilestone{
				ID: child("project_milestone", p.ID, i), ProjectID: id, Title: m.Title, Detail: m.Detail, DateLabel: m.Date, State: m.State, Position: i,
			})
		}
	}
	devRows := make([]Developer, 0, len(devs))
	for _, d := range devs {
		devRows = append(devRows, d)
	}
	for _, write := range []func() error{
		func() error { return seed.Upsert(g, devRows) },
		func() error { return seed.Upsert(g, projects) },
		func() error { return seed.Upsert(g, photos) },
		func() error { return seed.Upsert(g, units) },
		func() error { return seed.Upsert(g, milestones) },
	} {
		if err := write(); err != nil {
			return nil, fmt.Errorf("seed projects: %w", err)
		}
	}
	return byName, nil
}

func seedListings(g *gorm.DB, fx seed.Fixtures, projects map[string]uuid.UUID) error {
	var in []fxListing
	if err := fx.Load("listings", &in); err != nil {
		return err
	}
	var rows []Listing
	var photos []ListingPhoto
	var stations []ListingStation
	for i := range in {
		l := &in[i]
		row, err := l.row(projects)
		if err != nil {
			return fmt.Errorf("seed listing %s: %w", l.ID, err)
		}
		rows = append(rows, row)
		for i, im := range l.Gallery {
			photos = append(photos, ListingPhoto{ID: child("listing_photo", l.ID, i), ListingID: row.ID, Position: i, ObjectKey: im.Src, Alt: im.Alt})
		}
		for _, s := range l.Location.Stations {
			if s.Station.Code == stationWithoutArea {
				continue
			}
			stations = append(stations, ListingStation{
				ID: ids.Seed("listing_station", l.ID+"/"+s.Station.Code), ListingID: row.ID, StationID: stationID(s.Station.Code), DistanceM: s.Distance,
			})
		}
	}
	for _, write := range []func() error{
		func() error { return seed.Upsert(g, rows) },
		func() error { return seed.Upsert(g, photos) },
		func() error { return seed.Upsert(g, stations) },
	} {
		if err := write(); err != nil {
			return fmt.Errorf("seed listings: %w", err)
		}
	}
	return nil
}

func (l *fxListing) row(projects map[string]uuid.UUID) (Listing, error) {
	posted, err := day(l.PostedAt)
	if err != nil {
		return Listing{}, err
	}
	updated, err := day(l.UpdatedAt)
	if err != nil {
		return Listing{}, err
	}
	price := money.Satang(l.Price)
	row := Listing{
		ID: ids.Seed("listing", l.ID), Code: l.Code, Slug: l.Slug, PosterID: ids.Seed("user", l.Poster.ID), PosterKind: l.Poster.Kind,
		Status: ListingPublished, Deal: DealSale, SalePrice: &price, DepositMonths: l.DepositMonths, AdvanceMonths: l.AdvanceMonths,
		MinContractMonths: l.MinContractMonths, Type: l.Type, Title: l.Title, Description: l.Description, Highlight: l.Highlight,
		Highlights: l.Highlights, Features: l.Features, Facilities: l.Facilities, Area: l.Area, LandSize: l.LandSize, Bedrooms: l.Bedrooms,
		Bathrooms: l.Bathrooms, Floor: l.Floor, TotalFloors: l.TotalFloors, Parking: l.Parking, Furnishing: l.Furnishing, Facing: l.Facing,
		PetFriendly: slices.Contains(l.Facilities, "pet"), District: l.District, Province: "กรุงเทพมหานคร", Address: l.Location.Address,
		Point: l.Location.Point, ExactLocation: true, IsVerified: l.IsVerified, ViewCount: l.ViewCount,
		SubmittedAt: &posted, PublishedAt: &posted, CreatedAt: posted, UpdatedAt: updated,
	}
	if i := strings.LastIndex(l.Location.Address, ", "); i >= 0 {
		row.Province = l.Location.Address[i+2:]
	}
	if l.Mode == ModeRent {
		row.Deal, row.SalePrice, row.RentPrice = DealRent, nil, &price
	}
	if l.CommonFee != nil {
		fee := money.Satang(*l.CommonFee)
		row.CommonFee = &fee
	}
	if l.YearBuilt != nil {
		y := *l.YearBuilt + buddhistOffset
		row.YearBuilt = &y
	}
	if l.LocationID != "" {
		row.LocationID = &l.LocationID
	}
	if l.ProjectName != nil {
		if id, ok := projects[*l.ProjectName]; ok {
			row.ProjectID = &id
		} else {
			row.ProjectName = l.ProjectName
		}
	}
	if l.Closed != nil {
		at, err := day(l.Closed.ClosedAt)
		if err != nil {
			return Listing{}, err
		}
		row.Status, row.ClosedReason, row.ClosedAt = ListingClosed, &l.Closed.Reason, &at
	}
	return row, nil
}

func child(kind, parent string, i int) uuid.UUID {
	return ids.Seed(kind, fmt.Sprintf("%s/%d", parent, i))
}

// day reads an FE date, with or without a time.
func day(s string) (time.Time, error) {
	if len(s) > len(time.DateOnly) {
		return time.Parse(time.RFC3339, s)
	}
	return time.Parse(time.DateOnly, s)
}

func fullProvince(p string) string {
	if p == "" || p == "กรุงเทพฯ" {
		return "กรุงเทพมหานคร"
	}
	return p
}

func firstErr(what string, errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return fmt.Errorf("seed %s: %w", what, err)
		}
	}
	return nil
}
