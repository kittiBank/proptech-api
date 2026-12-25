package catalog

import (
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/geo"
)

// TransitLine is a row of transit_lines.
type TransitLine struct {
	ID        string `gorm:"primaryKey"`
	Name      string
	ShortName string
	Position  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the transit_lines table.
func (TransitLine) TableName() string { return "transit_lines" }

// Station is a row of stations: a station and its area page.
type Station struct {
	ID                uuid.UUID `gorm:"primaryKey"`
	Code              string
	LineID            string
	AreaID            string
	Name              string
	NameEn            string
	Description       string
	ImageKey          string
	ImageAlt          string
	Point             geo.Point
	MedianPricePerSqm *int64
	Position          int
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// TableName is the stations table.
func (Station) TableName() string { return "stations" }

// Place is a row of places: a point of interest.
type Place struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	Name      string
	Category  string
	Point     geo.Point
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the places table.
func (Place) TableName() string { return "places" }

// Category is a row of categories.
type Category struct {
	ID          uuid.UUID `gorm:"primaryKey"`
	Type        PropertyType
	Label       string
	Description string
	Position    int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName is the categories table.
func (Category) TableName() string { return "categories" }

// Developer is a row of developers.
type Developer struct {
	ID         uuid.UUID `gorm:"primaryKey"`
	Name       string
	Slug       string
	SalesPhone *string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// TableName is the developers table.
func (Developer) TableName() string { return "developers" }

// Project is a row of projects. Money is satang.
type Project struct {
	ID                uuid.UUID `gorm:"primaryKey"`
	Slug              string
	Name              string
	DeveloperID       uuid.UUID
	Type              PropertyType
	Status            ProjectStatus
	Progress          *int
	ProgressUpdatedAt *time.Time
	CompletionYear    int
	LaunchedAt        time.Time `gorm:"type:date"`
	StartingPrice     int64
	ReservationFee    *int64
	Units             int
	UnitsLeft         int
	Buildings         int
	Floors            int
	LandSize          *float64
	ParkingRatio      *int
	SizeMin           float64
	SizeMax           float64
	SizeUnit          string
	Summary           string
	Description       string
	Facilities        db.TextArray
	PromotionTitle    *string
	PromotionDetail   *string
	SalesPhone        string
	District          string
	Subdistrict       *string
	Province          string
	Road              *string
	Address           string
	Point             geo.Point
	CoverKey          string
	CoverAlt          string
	IsFeatured        bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// TableName is the projects table.
func (Project) TableName() string { return "projects" }

// ProjectPhoto is a row of project_photos.
type ProjectPhoto struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	ProjectID uuid.UUID
	Position  int
	ObjectKey string
	Alt       string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the project_photos table.
func (ProjectPhoto) TableName() string { return "project_photos" }

// ProjectUnitType is a row of project_unit_types: one floor plan with its price.
type ProjectUnitType struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	ProjectID uuid.UUID
	Name      string
	Bedrooms  int
	Area      float64
	Price     int64
	UnitsLeft int
	Position  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the project_unit_types table.
func (ProjectUnitType) TableName() string { return "project_unit_types" }

// ProjectMilestone is a row of project_milestones.
type ProjectMilestone struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	ProjectID uuid.UUID
	Title     string
	Detail    string
	DateLabel string
	State     string
	Position  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the project_milestones table.
func (ProjectMilestone) TableName() string { return "project_milestones" }

// Listing is a row of listings. Money is satang, YearBuilt Buddhist era.
type Listing struct {
	ID                uuid.UUID `gorm:"primaryKey"`
	Code              string
	Slug              string
	PosterID          uuid.UUID
	PosterKind        PosterKind
	Status            ListingStatus
	Hidden            bool
	Deal              Deal
	SalePrice         *int64
	RentPrice         *int64
	PriceNegotiable   bool
	TransferFee       *string
	CommonFee         *int64
	DepositMonths     *int
	AdvanceMonths     *int
	MinContractMonths *int
	Type              PropertyType
	Title             string
	Description       string
	Highlight         *string
	Highlights        db.TextArray
	Features          db.TextArray
	Facilities        db.TextArray
	Area              float64
	LandSize          *float64
	Bedrooms          int
	Bathrooms         int
	Floor             *int
	TotalFloors       *int
	Parking           *int
	Furnishing        *string
	Facing            *string
	YearBuilt         *int
	PetFriendly       bool
	ProjectID         *uuid.UUID
	ProjectName       *string
	HouseNo           *string
	Soi               *string
	Road              *string
	Subdistrict       *string
	District          string
	Province          string
	LocationID        *string
	Address           string
	Point             geo.Point
	ExactLocation     bool
	VideoURL          *string
	IsVerified        bool
	ViewCount         int64
	SubmittedAt       *time.Time
	PublishedAt       *time.Time
	ExpiresAt         *time.Time
	RejectReason      *string
	ClosedReason      *ClosedReason
	ClosedAt          *time.Time
	SourceDraftID     *uuid.UUID
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// TableName is the listings table.
func (Listing) TableName() string { return "listings" }

// closure is why and when the listing stopped being live, or nil. An expired listing counts as removed.
func (l *Listing) closure(now time.Time) (ClosedReason, *time.Time) {
	switch {
	case l.Status == ListingClosed && l.ClosedReason != nil:
		return *l.ClosedReason, l.ClosedAt
	case l.Status == ListingExpired && l.ExpiresAt == nil:
		return ClosedRemoved, &l.UpdatedAt
	case l.Status == ListingExpired, l.Status == ListingPublished && l.ExpiresAt != nil && !l.ExpiresAt.After(now):
		return ClosedRemoved, l.ExpiresAt
	}
	return "", nil
}

// mode is the deal to show: want when the listing offers both, else the one it has.
func (l *Listing) mode(want ListingMode) ListingMode {
	switch {
	case l.Deal == DealRent, l.Deal == DealBoth && want == ModeRent:
		return ModeRent
	}
	return ModeBuy
}

// price is the asking price in satang for mode.
func (l *Listing) price(m ListingMode) int64 {
	p := l.SalePrice
	if m == ModeRent {
		p = l.RentPrice
	}
	if p == nil {
		return 0
	}
	return *p
}

// ListingPhoto is a row of listing_photos.
type ListingPhoto struct {
	ID          uuid.UUID `gorm:"primaryKey"`
	ListingID   uuid.UUID
	Position    int
	ObjectKey   string
	Alt         string
	IsFloorPlan bool
	Width       *int
	Height      *int
	Phash       *int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName is the listing_photos table.
func (ListingPhoto) TableName() string { return "listing_photos" }

// ListingStation is a row of listing_stations.
type ListingStation struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	ListingID uuid.UUID
	StationID uuid.UUID
	DistanceM int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the listing_stations table.
func (ListingStation) TableName() string { return "listing_stations" }
