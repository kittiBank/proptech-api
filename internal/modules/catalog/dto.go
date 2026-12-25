package catalog

import (
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/platform/geo"
)

// The response shapes are the FE's (proptech-web src/types/property.ts, api.ts). Money is baht.

// ImageDTO is the FE PropertyImage.
type ImageDTO struct {
	Src string `json:"src"`
	Alt string `json:"alt"`
}

// StationDTO is the FE TransitStation.
type StationDTO struct {
	Line string `json:"line"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// NearbyStationDTO is a station and the walk to it in metres.
type NearbyStationDTO struct {
	Station  StationDTO `json:"station"`
	Distance int        `json:"distance"`
}

// NearbyPlaceDTO is a point of interest and its distance in metres.
type NearbyPlaceDTO struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Distance int    `json:"distance"`
}

// LocationDTO is where a listing or project is and what is around it.
type LocationDTO struct {
	Address  string             `json:"address"`
	Point    geo.Point          `json:"point"`
	Stations []NearbyStationDTO `json:"stations"`
	Places   []NearbyPlaceDTO   `json:"places"`
}

// CardAgentDTO is who posted a listing, on its card.
type CardAgentDTO struct {
	Name string     `json:"name"`
	Kind PosterKind `json:"kind"`
}

// PropertyDTO is a listing card.
type PropertyDTO struct {
	ID              uuid.UUID    `json:"id"`
	Slug            string       `json:"slug"`
	Title           string       `json:"title"`
	ProjectName     *string      `json:"projectName,omitempty"`
	Mode            ListingMode  `json:"mode"`
	Type            PropertyType `json:"type"`
	Price           float64      `json:"price"`
	Area            float64      `json:"area"`
	LandSize        *float64     `json:"landSize,omitempty"`
	Bedrooms        int          `json:"bedrooms"`
	Bathrooms       int          `json:"bathrooms"`
	Floor           *int         `json:"floor,omitempty"`
	District        string       `json:"district"`
	LocationID      string       `json:"locationId"`
	Station         *StationDTO  `json:"station,omitempty"`
	StationDistance *int         `json:"stationDistance,omitempty"`
	Point           geo.Point    `json:"point"`
	Image           ImageDTO     `json:"image"`
	Gallery         []ImageDTO   `json:"gallery"`
	PostedAt        time.Time    `json:"postedAt"`
	ViewCount       int64        `json:"viewCount"`
	IsVerified      bool         `json:"isVerified"`
	Agent           CardAgentDTO `json:"agent"`
	Highlight       *string      `json:"highlight,omitempty"`
}

// NearbyPropertyDTO is a card with the straight-line distance in metres.
type NearbyPropertyDTO struct {
	PropertyDTO
	Distance int `json:"distance"`
}

// PosterDTO is the owner or agent on the listing page.
type PosterDTO struct {
	ID              uuid.UUID  `json:"id"`
	Name            string     `json:"name"`
	Kind            PosterKind `json:"kind"`
	Company         *string    `json:"company,omitempty"`
	Phone           string     `json:"phone"`
	LineID          string     `json:"lineId,omitempty"`
	MemberSince     time.Time  `json:"memberSince"`
	ActiveListings  int        `json:"activeListings"`
	ResponseMinutes int        `json:"responseMinutes"`
	PhoneVerified   bool       `json:"phoneVerified"`
	IDVerified      bool       `json:"idVerified"`
	Languages       []string   `json:"languages"`
	ProfileSlug     string     `json:"profileSlug,omitempty"`
}

// ClosureDTO is why and when a listing stopped being live.
type ClosureDTO struct {
	Reason   ClosedReason `json:"reason"`
	ClosedAt time.Time    `json:"closedAt"`
}

// PropertyDetailDTO is the listing page.
type PropertyDetailDTO struct {
	PropertyDTO
	Code              string      `json:"code"`
	Description       string      `json:"description"`
	UpdatedAt         time.Time   `json:"updatedAt"`
	TotalFloors       *int        `json:"totalFloors,omitempty"`
	Parking           int         `json:"parking"`
	Furnishing        *string     `json:"furnishing,omitempty"`
	Facing            *string     `json:"facing,omitempty"`
	YearBuilt         *int        `json:"yearBuilt,omitempty"`
	CommonFee         *float64    `json:"commonFee,omitempty"`
	DepositMonths     *int        `json:"depositMonths,omitempty"`
	AdvanceMonths     *int        `json:"advanceMonths,omitempty"`
	MinContractMonths *int        `json:"minContractMonths,omitempty"`
	Features          []string    `json:"features"`
	Facilities        []string    `json:"facilities"`
	Highlights        []string    `json:"highlights"`
	Location          LocationDTO `json:"location"`
	Poster            PosterDTO   `json:"poster"`
	Closed            *ClosureDTO `json:"closed,omitempty"`
}

// EnquiryRequest is POST /properties/:slug/enquiries.
type EnquiryRequest struct {
	Name    string `json:"name" validate:"required,max=80"`
	Phone   string `json:"phone" validate:"required,max=20"`
	Message string `json:"message" validate:"required,max=1000"`
}

// CreatedDTO is the 201 body of an enquiry.
type CreatedDTO struct {
	ID        uuid.UUID `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
}

// SizeRangeDTO is a project's unit sizes.
type SizeRangeDTO struct {
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
	Unit string  `json:"unit"`
}

// ProjectDTO is a project card (FE NewProject).
type ProjectDTO struct {
	ID              uuid.UUID     `json:"id"`
	Slug            string        `json:"slug"`
	Name            string        `json:"name"`
	Developer       string        `json:"developer"`
	Type            PropertyType  `json:"type"`
	District        string        `json:"district"`
	StartingPrice   float64       `json:"startingPrice"`
	Status          ProjectStatus `json:"status"`
	Progress        *int          `json:"progress,omitempty"`
	CompletionYear  int           `json:"completionYear"`
	Units           int           `json:"units"`
	UnitsLeft       int           `json:"unitsLeft"`
	Image           ImageDTO      `json:"image"`
	Summary         string        `json:"summary"`
	Station         *StationDTO   `json:"station,omitempty"`
	StationDistance *int          `json:"stationDistance,omitempty"`
	SizeRange       SizeRangeDTO  `json:"sizeRange"`
	LaunchedAt      string        `json:"launchedAt"`
	IsFeatured      bool          `json:"isFeatured"`
}

// NearbyProjectDTO is a project card with the straight-line distance in metres.
type NearbyProjectDTO struct {
	ProjectDTO
	Distance int `json:"distance"`
}

// PromotionDTO is the developer's offer.
type PromotionDTO struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// UnitTypeDTO is one floor plan.
type UnitTypeDTO struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Bedrooms  int       `json:"bedrooms"`
	Area      float64   `json:"area"`
	Price     float64   `json:"price"`
	UnitsLeft int       `json:"unitsLeft"`
}

// MilestoneDTO is one step of the construction timeline.
type MilestoneDTO struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Date   string `json:"date"`
	State  string `json:"state"`
}

// ProjectDetailDTO is the project page.
type ProjectDetailDTO struct {
	ProjectDTO
	Gallery           []ImageDTO     `json:"gallery"`
	Description       string         `json:"description"`
	Address           string         `json:"address"`
	DeveloperProjects int            `json:"developerProjects"`
	Buildings         int            `json:"buildings"`
	Floors            int            `json:"floors"`
	LandSize          float64        `json:"landSize"`
	ParkingRatio      int            `json:"parkingRatio"`
	ReservationFee    float64        `json:"reservationFee"`
	Promotion         *PromotionDTO  `json:"promotion,omitempty"`
	UnitTypes         []UnitTypeDTO  `json:"unitTypes"`
	Milestones        []MilestoneDTO `json:"milestones"`
	ProgressUpdatedAt time.Time      `json:"progressUpdatedAt"`
	Facilities        []string       `json:"facilities"`
	SalesPhone        string         `json:"salesPhone"`
	Location          LocationDTO    `json:"location"`
	ListingCount      int            `json:"listingCount"`
}

// ProjectPlaceDTO is a project to fill an address from.
type ProjectPlaceDTO struct {
	Name         string    `json:"name"`
	Subdistrict  string    `json:"subdistrict"`
	District     string    `json:"district"`
	Province     string    `json:"province"`
	Road         *string   `json:"road,omitempty"`
	Point        geo.Point `json:"point"`
	TotalFloors  *int      `json:"totalFloors,omitempty"`
	ListingCount int       `json:"listingCount"`
}

// AgentAreaDTO is a station the agent has listings near.
type AgentAreaDTO struct {
	Station      StationDTO `json:"station"`
	ListingCount int        `json:"listingCount"`
}

// AgentCountsDTO counts the agent's live listings.
type AgentCountsDTO struct {
	All  int `json:"all"`
	Buy  int `json:"buy"`
	Rent int `json:"rent"`
}

// AgentDTO is the public agent page.
type AgentDTO struct {
	Slug            string         `json:"slug"`
	Name            string         `json:"name"`
	Company         *string        `json:"company,omitempty"`
	TeamSize        *int           `json:"teamSize,omitempty"`
	About           string         `json:"about"`
	YearsExperience int            `json:"yearsExperience"`
	MemberSince     time.Time      `json:"memberSince"`
	ResponseMinutes int            `json:"responseMinutes"`
	Languages       []string       `json:"languages"`
	Phone           string         `json:"phone"`
	LineID          string         `json:"lineId,omitempty"`
	PhoneVerified   bool           `json:"phoneVerified"`
	IDVerified      bool           `json:"idVerified"`
	WorkingHours    string         `json:"workingHours"`
	Areas           []AgentAreaDTO `json:"areas"`
	Counts          AgentCountsDTO `json:"counts"`
}

// AreaDTO is a station with its area page (FE LocationArea).
type AreaDTO struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	NameEn            string    `json:"nameEn"`
	StationCode       string    `json:"stationCode"`
	Point             geo.Point `json:"point"`
	Image             ImageDTO  `json:"image"`
	ListingCount      int       `json:"listingCount"`
	MedianPricePerSqm float64   `json:"medianPricePerSqm"`
	Description       string    `json:"description"`
}

// TransitLineDTO is a line with its stations.
type TransitLineDTO struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ShortName string    `json:"shortName"`
	Stations  []AreaDTO `json:"stations"`
}

// CategoryDTO is a property type with its live listings.
type CategoryDTO struct {
	Type         PropertyType `json:"type"`
	Label        string       `json:"label"`
	Description  string       `json:"description"`
	ListingCount int          `json:"listingCount"`
}
