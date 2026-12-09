package middleware

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CORSOptions configures CORS. Origins come from env (web and admin sites).
type CORSOptions struct {
	// AllowedOrigins are exact origins such as "http://localhost:3000"; "*" is not allowed (cookies need exact origins).
	AllowedOrigins []string
	// MaxAge is how long browsers may cache a preflight answer.
	MaxAge time.Duration
}

const (
	corsMethods = "GET, POST, PUT, PATCH, DELETE"
	// X-CSRF-Token is the header BE-10's CSRF check reads.
	corsAllowHeaders  = "Content-Type, Accept, X-Request-Id, X-CSRF-Token"
	corsExposeHeaders = "X-Request-Id, X-Mock, X-CSRF-Token"
)

// CORS allows credentialed requests from the configured origins only. Other origins get no CORS headers,
// so the browser blocks them. Preflights are answered here with 204.
func CORS(opts CORSOptions) (func(http.Handler) http.Handler, error) {
	if len(opts.AllowedOrigins) == 0 {
		return nil, errors.New("cors: no allowed origins")
	}
	allowed := make(map[string]bool, len(opts.AllowedOrigins))
	for _, o := range opts.AllowedOrigins {
		if err := validOrigin(o); err != nil {
			return nil, err
		}
		allowed[o] = true
	}
	maxAge := strconv.Itoa(int(opts.MaxAge.Seconds()))

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			h := w.Header()
			h.Add("Vary", "Origin")
			if !allowed[origin] {
				if preflight {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			if !preflight {
				h.Set("Access-Control-Expose-Headers", corsExposeHeaders)
				next.ServeHTTP(w, r)
				return
			}
			h.Add("Vary", "Access-Control-Request-Method")
			h.Add("Vary", "Access-Control-Request-Headers")
			h.Set("Access-Control-Allow-Methods", corsMethods)
			h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
			h.Set("Access-Control-Max-Age", maxAge)
			w.WriteHeader(http.StatusNoContent)
		})
	}, nil
}

// validOrigin accepts "scheme://host[:port]" only.
func validOrigin(o string) error {
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || strings.Contains(o, "*") {
		return fmt.Errorf("cors: invalid origin %q, want scheme://host[:port]", o)
	}
	return nil
}
