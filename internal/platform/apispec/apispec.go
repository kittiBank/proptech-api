// Package apispec loads the embedded OpenAPI contract (api/openapi.yaml) and answers its
// not-yet-built operations with 501, so the FE can see every endpoint exists.
package apispec

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"

	"github.com/kittiBank/proptech-api/api"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
)

// Spec is the parsed, validated contract.
type Spec struct {
	Doc *openapi3.T
}

// Operation is one method + path of the contract.
type Operation struct {
	ID     string
	Method string
	// Path is the full router path, server prefix included, e.g. "/v1/me/drafts/{id}".
	Path string
	// SpecPath is the path as written in the spec, e.g. "/me/drafts/{id}".
	SpecPath string
	Op       *openapi3.Operation
}

// Load parses and validates the embedded api/openapi.yaml.
func Load(ctx context.Context) (*Spec, error) {
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(api.OpenAPI)
	if err != nil {
		return nil, fmt.Errorf("parse openapi.yaml: %w", err)
	}
	if err := doc.Validate(ctx); err != nil {
		return nil, fmt.Errorf("validate openapi.yaml: %w", err)
	}
	return &Spec{Doc: doc}, nil
}

// Operations lists every operation, sorted by path then method.
func (s *Spec) Operations() []Operation {
	base := serverPrefix(s.Doc.Servers)
	var out []Operation
	for specPath, item := range s.Doc.Paths.Map() {
		prefix := base
		if len(item.Servers) > 0 {
			prefix = serverPrefix(item.Servers)
		}
		for method, op := range item.Operations() {
			out = append(out, Operation{
				ID:       op.OperationID,
				Method:   method,
				Path:     prefix + specPath,
				SpecPath: specPath,
				Op:       op,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// RegisterUnimplemented adds a 501 not_implemented handler for every operation r does not route yet.
// Call it after all real routes are registered. It returns how many operations got the 501 handler.
func (s *Spec) RegisterUnimplemented(r chi.Router, log *slog.Logger) int {
	n := 0
	for _, op := range s.Operations() {
		if r.Match(chi.NewRouteContext(), op.Method, op.Path) {
			continue
		}
		r.Method(op.Method, op.Path, http.HandlerFunc(notImplemented))
		n++
	}
	log.Info("api contract loaded", "operations", len(s.Operations()), "not_implemented", n)
	return n
}

func notImplemented(w http.ResponseWriter, r *http.Request) {
	httpx.Error(w, r, apperr.NotImplemented())
}

// serverPrefix turns the first server URL ("/v1", "/") into a path prefix ("/v1", "").
func serverPrefix(servers openapi3.Servers) string {
	if len(servers) == 0 {
		return ""
	}
	return strings.TrimSuffix(servers[0].URL, "/")
}
