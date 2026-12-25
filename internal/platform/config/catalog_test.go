package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_catalog(t *testing.T) {
	clearEnv(t)
	setRequired(t)
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, Catalog{
		NearbyRadiusM: 5000, WalkFactor: 1.25, StationPageM: 2500, StationSearchM: 1500, StationMax: 3, PlacesRadiusM: 3000, PlacesMax: 4,
		EnquiryLimit: 5, EnquiryWindow: 10 * time.Minute, DefaultResponseMinutes: 60, DefaultLanguages: []string{"ไทย"},
	}, cfg.Catalog)

	for key, value := range map[string]string{
		"CATALOG_NEARBY_RADIUS_M": "0", "CATALOG_WALK_FACTOR": "0.5", "CATALOG_ENQUIRY_LIMIT": "0", "CATALOG_DEFAULT_RESPONSE_MINUTES": "0",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			_, err := Load()
			assert.ErrorContains(t, err, "CATALOG_")
		})
	}
}
