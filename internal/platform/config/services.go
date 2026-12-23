package config

import (
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/kittiBank/proptech-api/internal/integrations"
)

// Storage holds the S3-compatible object storage (MinIO locally).
type Storage struct {
	// Endpoint is host:port the process reaches (Compose sets minio:9000 for containers).
	Endpoint string `env:"ENDPOINT,required,notEmpty"`
	UseSSL   bool   `env:"USE_SSL" envDefault:"false"`
	// PublicURL is what browsers reach; presigned URLs are signed for its host.
	PublicURL string `env:"PUBLIC_URL,required,notEmpty"`
	// AccessKey and SecretKey are never logged.
	AccessKey string `env:"ACCESS_KEY,required,notEmpty"`
	SecretKey string `env:"SECRET_KEY,required,notEmpty"`
	Region    string `env:"REGION" envDefault:"us-east-1"`
	// UploadURLTTL is how long a presigned upload URL works.
	UploadURLTTL time.Duration `env:"UPLOAD_URL_TTL" envDefault:"15m"`
	// DownloadURLTTL is how long a private download URL works (KYC files: at most 5 min).
	DownloadURLTTL time.Duration `env:"DOWNLOAD_URL_TTL" envDefault:"5m"`
	Buckets        Buckets       `envPrefix:"BUCKET_"`
}

// Buckets are the bucket names; Compose creates them from the same variables.
type Buckets struct {
	ListingPhotos string `env:"LISTING_PHOTOS,required,notEmpty"`
	KYC           string `env:"KYC,required,notEmpty"`
	Invoices      string `env:"INVOICES,required,notEmpty"`
	Exports       string `env:"EXPORTS,required,notEmpty"`
	Chat          string `env:"CHAT,required,notEmpty"`
}

// Encryption holds the AES-256-GCM keyring for sensitive fields (chat, TOTP, ID numbers).
type Encryption struct {
	// Keys is "id:base64key,id2:base64key2" (32-byte keys). Old keys stay listed until their data is re-encrypted.
	Keys string `env:"KEYS,required,notEmpty"`
	// ActiveKey is the key id new data is encrypted with.
	ActiveKey string `env:"ACTIVE_KEY,required,notEmpty"`
}

// SMTP holds the mail server (Mailpit locally).
type SMTP struct {
	Host string `env:"HOST,required,notEmpty"`
	Port int    `env:"PORT,required,notEmpty"`
	// Username and Password are optional (Mailpit needs none); the password is never logged.
	Username string        `env:"USERNAME"`
	Password string        `env:"PASSWORD"`
	From     string        `env:"FROM,required,notEmpty"`
	TLS      string        `env:"TLS" envDefault:"starttls"`
	Timeout  time.Duration `env:"TIMEOUT" envDefault:"10s"`
}

// Dev holds the /v1/dev/* helpers for mocked third parties (local and staging only).
type Dev struct {
	EndpointsEnabled bool `env:"ENDPOINTS_ENABLED" envDefault:"false"`
	// OutboxMax and OutboxTTL bound what GET /v1/dev/outbox keeps (messages the SMS/LINE mocks sent).
	OutboxMax int           `env:"OUTBOX_MAX" envDefault:"200"`
	OutboxTTL time.Duration `env:"OUTBOX_TTL" envDefault:"168h"`
	// OAuthCodeTTL is how long a code from the fake consent page works.
	OAuthCodeTTL time.Duration `env:"OAUTH_CODE_TTL" envDefault:"5m"`
}

// Integrations is the mode of every third-party adapter: INTEGRATION_<NAME>=mock|live.
type Integrations struct {
	Google        integrations.Mode `env:"GOOGLE" envDefault:"mock"`
	LINELogin     integrations.Mode `env:"LINE_LOGIN" envDefault:"mock"`
	Payment       integrations.Mode `env:"PAYMENT" envDefault:"mock"`
	SMS           integrations.Mode `env:"SMS" envDefault:"mock"`
	LINEMessaging integrations.Mode `env:"LINE_MESSAGING" envDefault:"mock"`
	Geocoding     integrations.Mode `env:"GEOCODING" envDefault:"mock"`
	KYC           integrations.Mode `env:"KYC" envDefault:"mock"`
	Vision        integrations.Mode `env:"VISION" envDefault:"mock"`
	Calendar      integrations.Mode `env:"CALENDAR" envDefault:"mock"`
	Captcha       integrations.Mode `env:"CAPTCHA" envDefault:"mock"`
}

// Modes returns the modes keyed by provider.
func (i Integrations) Modes() integrations.Modes {
	return integrations.Modes{
		integrations.Google: i.Google, integrations.LINELogin: i.LINELogin, integrations.Payment: i.Payment,
		integrations.SMS: i.SMS, integrations.LINEMessaging: i.LINEMessaging, integrations.Geocoding: i.Geocoding,
		integrations.KYC: i.KYC, integrations.Vision: i.Vision, integrations.Calendar: i.Calendar,
		integrations.Captcha: i.Captcha,
	}
}

func (r Redis) validate() error {
	// Only the scheme is reported: the URL holds the password.
	if u, err := url.Parse(r.URL); err != nil || (u.Scheme != "redis" && u.Scheme != "rediss") {
		return errors.New("REDIS_URL must be a redis:// URL")
	}
	return nil
}

// validate checks the TTLs; storage.New checks the endpoint, URL and buckets at startup.
func (s Storage) validate() error {
	var errs []error
	for name, d := range map[string]time.Duration{
		"STORAGE_UPLOAD_URL_TTL":   s.UploadURLTTL,
		"STORAGE_DOWNLOAD_URL_TTL": s.DownloadURLTTL,
	} {
		if d <= 0 || d > 7*24*time.Hour {
			errs = append(errs, fmt.Errorf("%s must be between 1s and 168h", name))
		}
	}
	return errors.Join(errs...)
}

func (d Dev) validate(e Env) error {
	var errs []error
	if d.EndpointsEnabled && e == EnvProduction {
		errs = append(errs, errors.New("DEV_ENDPOINTS_ENABLED must be false in production"))
	}
	if d.OutboxMax < 1 || d.OutboxMax > 10000 {
		errs = append(errs, errors.New("DEV_OUTBOX_MAX must be between 1 and 10000"))
	}
	if d.OutboxTTL <= 0 {
		errs = append(errs, errors.New("DEV_OUTBOX_TTL must be > 0"))
	}
	if d.OAuthCodeTTL <= 0 {
		errs = append(errs, errors.New("DEV_OAUTH_CODE_TTL must be > 0"))
	}
	return errors.Join(errs...)
}
