package catalog

import "github.com/go-chi/chi/v5"

// Routes adds the public catalog endpoints. Full paths (no sub-router) so the contract's 501 handler
// can still fill the other /v1/properties and /v1/projects routes.
func Routes(r chi.Router, c *Controller) {
	r.Get("/v1/properties/{slug}", c.Property)
	r.Get("/v1/properties/{slug}/nearby", c.NearbyProperties)
	r.Post("/v1/properties/{slug}/enquiries", c.Enquire)
	r.Get("/v1/projects", c.Projects)
	r.Get("/v1/projects/{slug}", c.Project)
	r.Get("/v1/projects/{slug}/nearby", c.NearbyProjects)
	r.Get("/v1/agents/{slug}", c.Agent)
	r.Get("/v1/stations", c.Stations)
	r.Get("/v1/stations/nearby", c.NearbyStations)
	r.Get("/v1/places/projects", c.ProjectPlaces)
	r.Get("/v1/categories", c.Categories)
}
