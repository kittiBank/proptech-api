package apispec

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
)

// Contract checks real responses against the spec (CODE_RULES §16, contract tests).
type Contract struct {
	router chi.Router
	ops    map[string]Operation // method + " " + full path pattern
}

// NewContract indexes every operation for lookups by request path.
func (s *Spec) NewContract() *Contract {
	c := &Contract{router: chi.NewRouter(), ops: map[string]Operation{}}
	for _, op := range s.Operations() {
		c.router.Method(op.Method, op.Path, http.NotFoundHandler())
		c.ops[op.Method+" "+op.Path] = op
	}
	return c
}

// ValidateResponse checks that status is documented for method + path and that body matches its
// JSON schema. path is a real request path ("/v1/auth/me").
func (c *Contract) ValidateResponse(method, path string, status int, body []byte) error {
	rctx := chi.NewRouteContext()
	if !c.router.Match(rctx, method, path) {
		return fmt.Errorf("%s %s is not in the contract", method, path)
	}
	op, ok := c.ops[method+" "+rctx.RoutePattern()]
	if !ok {
		return fmt.Errorf("%s %s: no operation for pattern %s", method, path, rctx.RoutePattern())
	}
	resp := op.Op.Responses.Status(status)
	if resp == nil || resp.Value == nil {
		return fmt.Errorf("%s %s (%s): status %d is not documented", method, path, op.ID, status)
	}
	media := resp.Value.Content.Get("application/json")
	if media == nil || media.Schema == nil {
		return nil // plain or empty body
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("%s %s: body is not JSON: %w", method, path, err)
	}
	if err := media.Schema.Value.VisitJSON(v, openapi3.MultiErrors()); err != nil {
		return fmt.Errorf("%s %s (%s) %s: %w", method, path, op.ID, strconv.Itoa(status), err)
	}
	return nil
}
