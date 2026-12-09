package integrations

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"strings"
)

// Mode says whether a provider uses its mock or its live adapter.
type Mode string

// Adapter modes, the values of INTEGRATION_<NAME>.
const (
	ModeMock Mode = "mock"
	ModeLive Mode = "live"
)

// Provider is a third party we connect to (API_SPEC.md §3).
type Provider string

// Every third party. Adapters live in internal/integrations/<provider>/{port.go,mock,live}.
const (
	Google        Provider = "google"         // Google Sign-In
	LINELogin     Provider = "line_login"     // LINE Login
	Payment       Provider = "payment"        // payment gateway
	SMS           Provider = "sms"            // OTP SMS
	LINEMessaging Provider = "line_messaging" // LINE Official Account messages
	Geocoding     Provider = "geocoding"      // address search, reverse geocoding
	KYC           Provider = "kyc"            // ID OCR + face match
	Vision        Provider = "vision"         // text/watermark detection on photos
	Calendar      Provider = "calendar"       // Google Calendar
	Captcha       Provider = "captcha"        // bot check on register and reports
)

// Providers lists every provider in API_SPEC.md §3 order.
func Providers() []Provider {
	return []Provider{Google, LINELogin, Payment, SMS, LINEMessaging, Geocoding, KYC, Vision, Calendar, Captcha}
}

// EnvName is the env var that sets the provider's mode, e.g. INTEGRATION_PAYMENT.
func (p Provider) EnvName() string { return "INTEGRATION_" + strings.ToUpper(string(p)) }

// liveAdapters lists providers that have a live adapter. Empty until one is built.
var liveAdapters = map[Provider]bool{}

// Modes is the configured mode per provider.
type Modes map[Provider]Mode

// Validate checks every provider has a known mode that can run here: production refuses mocks
// (NFR-09) and live needs a live adapter.
func (m Modes) Validate(production bool) error {
	var errs []error
	for _, p := range Providers() {
		switch mode, ok := m[p]; {
		case !ok:
			errs = append(errs, fmt.Errorf("%s is not set", p.EnvName()))
		case mode == ModeMock && production:
			errs = append(errs, fmt.Errorf("%s=mock is not allowed in production", p.EnvName()))
		case mode == ModeLive && !liveAdapters[p]:
			errs = append(errs, fmt.Errorf("%s=live: no live adapter yet", p.EnvName()))
		case mode != ModeMock && mode != ModeLive:
			errs = append(errs, fmt.Errorf("%s %q: want mock or live", p.EnvName(), mode))
		}
	}
	return errors.Join(errs...)
}

// Log writes the mode table at startup: one line with every provider and the mock count.
func (m Modes) Log(log *slog.Logger) {
	attrs := make([]any, 0, 2*len(m)+2)
	mocks := 0
	for _, p := range Providers() {
		attrs = append(attrs, string(p), string(m[p]))
		if m[p] == ModeMock {
			mocks++
		}
	}
	attrs = append(attrs, "mock", mocks)
	log.Info("integrations", attrs...)
}

// LoadFixture reads fixtures/<name>.json from a mock adapter's embedded files into T. Unknown fields
// fail, so a fixture can't drift from the provider response struct it stands for.
func LoadFixture[T any](fsys fs.FS, name string) (T, error) {
	var v T
	p := path.Join("fixtures", name+".json")
	if !fs.ValidPath(p) || !strings.HasPrefix(p, "fixtures/") {
		return v, fmt.Errorf("fixture %q: invalid name", name)
	}
	b, err := fs.ReadFile(fsys, p)
	if err != nil {
		return v, fmt.Errorf("fixture %q: %w", name, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, fmt.Errorf("fixture %q: %w", name, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return v, fmt.Errorf("fixture %q: more than one JSON value", name)
	}
	return v, nil
}
