// Package devapi serves the /v1/dev/* helpers for mocked third parties: read what the SMS and LINE
// mocks sent, and later the fake OAuth consent page (BE-11) and payment webhooks (BE-22).
// Enabled by DEV_ENDPOINTS_ENABLED on local and staging only; disabled, every /v1/dev/* route is 404.
package devapi

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
)

// Prefix is where the dev routes live.
const Prefix = "/v1/dev"

// Outbox lists what the SMS and LINE mocks sent.
type Outbox interface {
	List(ctx context.Context) ([]devoutbox.Entry, error)
}

// Register adds the dev routes to r, or 404 for all of them when disabled (so the contract's 501
// handler never answers there). Unbuilt dev routes still answer 501 when enabled.
func Register(r chi.Router, enabled bool, ob Outbox) {
	if !enabled {
		r.HandleFunc(Prefix+"/*", httpx.NotFound)
		return
	}
	r.Get(Prefix+"/outbox", listOutbox(ob))
}

// listOutbox handles GET /v1/dev/outbox: newest first, always meta.mock = true.
func listOutbox(ob Outbox) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		integrations.MarkMock(r.Context())
		entries, err := ob.List(r.Context())
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		if entries == nil {
			entries = []devoutbox.Entry{}
		}
		httpx.OK(w, r, entries)
	}
}
