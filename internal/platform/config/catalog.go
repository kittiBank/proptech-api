package config

import (
	"errors"
	"time"

	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
)

// Catalog holds the rules of the public listing and project pages.
type Catalog struct {
	// NearbyRadiusM is how far "nearby" listings and projects may be, in a straight line.
	NearbyRadiusM int `env:"NEARBY_RADIUS_M" envDefault:"5000"`
	// Walking distance = straight line × WalkFactor; routes are longer than the line on the map.
	WalkFactor float64 `env:"WALK_FACTOR" envDefault:"1.25"`
	// StationPageM and StationSearchM are the longest walks shown on a project page and by GET /stations/nearby.
	StationPageM   int `env:"STATION_PAGE_M" envDefault:"2500"`
	StationSearchM int `env:"STATION_SEARCH_M" envDefault:"1500"`
	StationMax     int `env:"STATION_MAX" envDefault:"3"`
	PlacesRadiusM  int `env:"PLACES_RADIUS_M" envDefault:"3000"`
	PlacesMax      int `env:"PLACES_MAX" envDefault:"4"`
	// EnquiryLimit enquiry forms per IP per EnquiryWindow.
	EnquiryLimit  int           `env:"ENQUIRY_LIMIT" envDefault:"5"`
	EnquiryWindow time.Duration `env:"ENQUIRY_WINDOW" envDefault:"10m"`
	// Shown for posters without an agent profile (owners).
	DefaultResponseMinutes int      `env:"DEFAULT_RESPONSE_MINUTES" envDefault:"60"`
	DefaultLanguages       []string `env:"DEFAULT_LANGUAGES" envDefault:"ไทย"`
}

// EnquiryRule limits the enquiry form.
func (c Catalog) EnquiryRule() ratelimit.Rule {
	return ratelimit.Rule{Name: "enquiry", Limit: c.EnquiryLimit, Window: c.EnquiryWindow}
}

func (c Catalog) validate() error {
	var errs []error
	if min(c.NearbyRadiusM, c.StationPageM, c.StationSearchM, c.StationMax, c.PlacesRadiusM, c.PlacesMax) < 1 {
		errs = append(errs, errors.New("CATALOG_*_M and CATALOG_*_MAX must be >= 1"))
	}
	if c.WalkFactor < 1 {
		errs = append(errs, errors.New("CATALOG_WALK_FACTOR must be >= 1"))
	}
	if c.EnquiryLimit < 1 || c.EnquiryWindow < time.Second {
		errs = append(errs, errors.New("CATALOG_ENQUIRY_LIMIT must be >= 1 and CATALOG_ENQUIRY_WINDOW >= 1s"))
	}
	if c.DefaultResponseMinutes < 1 || len(c.DefaultLanguages) == 0 {
		errs = append(errs, errors.New("CATALOG_DEFAULT_RESPONSE_MINUTES must be >= 1 and CATALOG_DEFAULT_LANGUAGES not empty"))
	}
	return errors.Join(errs...)
}
