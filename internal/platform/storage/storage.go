// Package storage reads and writes files in S3-compatible object storage (MinIO locally).
// Browsers upload and download directly with presigned URLs; the API never proxies file bytes.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/kittiBank/proptech-api/internal/platform/health"
)

// MaxURLTTL is the longest a presigned URL may live (S3 limit).
const MaxURLTTL = 7 * 24 * time.Hour

// ErrNotFound means the object doesn't exist (e.g. a client never finished its upload).
var ErrNotFound = errors.New("storage: object not found")

// Config holds the object storage connection.
type Config struct {
	// Endpoint is host:port the API reaches (minio:9000 inside Compose, localhost:9000 on the host).
	Endpoint string
	// UseSSL connects to Endpoint over HTTPS.
	UseSSL bool
	// PublicURL is the base browsers reach (http://localhost:9000). Presigned URLs are signed for its
	// host, because the signature covers the host header.
	PublicURL string
	// AccessKey and SecretKey are the S3 credentials; never logged.
	AccessKey string
	SecretKey string
	// Region is fixed so presigning never calls the server to look it up.
	Region  string
	Buckets Buckets
}

// Buckets are the bucket names; Compose creates them on first start.
type Buckets struct {
	ListingPhotos string // public-read: shown on public pages
	KYC           string // private: ID cards and selfies, URLs ≤ 5 min
	Invoices      string
	Exports       string // PDPA data exports
	Chat          string // chat attachments
}

func (b Buckets) all() []string {
	return []string{b.ListingPhotos, b.KYC, b.Invoices, b.Exports, b.Chat}
}

// ObjectInfo is what Stat returns about a stored object.
type ObjectInfo struct {
	Size        int64
	ContentType string
	ETag        string
}

// Client talks to object storage. internal does I/O; public only signs URLs for browsers.
type Client struct {
	internal *minio.Client
	public   *minio.Client
	pubBase  *url.URL
	buckets  Buckets
	known    map[string]bool
}

// New checks cfg and builds the client. It makes no network call (use HealthCheck for that).
// Errors never contain the secret key.
func New(cfg Config) (*Client, error) {
	var errs []error
	if cfg.Endpoint == "" || strings.Contains(cfg.Endpoint, "/") {
		errs = append(errs, errors.New("STORAGE_ENDPOINT must be host:port, without a scheme"))
	}
	pub, err := url.Parse(cfg.PublicURL)
	if err != nil || (pub.Scheme != "http" && pub.Scheme != "https") || pub.Host == "" || strings.Trim(pub.Path, "/") != "" {
		errs = append(errs, errors.New("STORAGE_PUBLIC_URL must be an http(s)://host[:port] URL without a path"))
	}
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		errs = append(errs, errors.New("STORAGE_ACCESS_KEY and STORAGE_SECRET_KEY are required"))
	}
	if cfg.Region == "" {
		errs = append(errs, errors.New("STORAGE_REGION is required"))
	}
	known := map[string]bool{}
	for _, b := range cfg.Buckets.all() {
		switch {
		case b == "":
			errs = append(errs, errors.New("every STORAGE_BUCKET_* must be set"))
		case known[b]:
			errs = append(errs, fmt.Errorf("bucket %q is used twice", b))
		}
		known[b] = true
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	creds := credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, "")
	internal, err := minio.New(cfg.Endpoint, &minio.Options{Creds: creds, Secure: cfg.UseSSL, Region: cfg.Region})
	if err != nil {
		return nil, errors.New("storage: invalid endpoint")
	}
	public, err := minio.New(pub.Host, &minio.Options{Creds: creds, Secure: pub.Scheme == "https", Region: cfg.Region})
	if err != nil {
		return nil, errors.New("storage: invalid public url")
	}
	pub.Path = ""
	return &Client{internal: internal, public: public, pubBase: pub, buckets: cfg.Buckets, known: known}, nil
}

// Buckets returns the configured bucket names.
func (c *Client) Buckets() Buckets { return c.buckets }

// PresignPut returns a URL the browser PUTs the file to, valid for ttl. After the upload the client
// calls a confirm endpoint, which checks the object with Stat (size, type) before using it.
func (c *Client) PresignPut(ctx context.Context, bucket, key string, ttl time.Duration) (*url.URL, error) {
	if err := c.check(bucket, key, ttl); err != nil {
		return nil, err
	}
	u, err := c.public.PresignedPutObject(ctx, bucket, key, ttl)
	if err != nil {
		return nil, fmt.Errorf("presign put %s: %w", bucket, err)
	}
	return u, nil
}

// PresignGet returns a download URL valid for ttl (private buckets; KYC files ≤ 5 min).
func (c *Client) PresignGet(ctx context.Context, bucket, key string, ttl time.Duration) (*url.URL, error) {
	if err := c.check(bucket, key, ttl); err != nil {
		return nil, err
	}
	u, err := c.public.PresignedGetObject(ctx, bucket, key, ttl, nil)
	if err != nil {
		return nil, fmt.Errorf("presign get %s: %w", bucket, err)
	}
	return u, nil
}

// PublicObjectURL is the permanent URL of an object in a public-read bucket (listing photos).
func (c *Client) PublicObjectURL(bucket, key string) string {
	u := *c.pubBase
	u.Path = "/" + bucket + "/" + key
	return u.String()
}

// Stat returns the object's size and type, or ErrNotFound.
func (c *Client) Stat(ctx context.Context, bucket, key string) (ObjectInfo, error) {
	if err := c.checkKey(bucket, key); err != nil {
		return ObjectInfo{}, err
	}
	info, err := c.internal.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return ObjectInfo{}, translate(err, "stat", bucket)
	}
	return ObjectInfo{Size: info.Size, ContentType: info.ContentType, ETag: info.ETag}, nil
}

// Put stores size bytes from r (worker output: invoices, exports, processed photos).
func (c *Client) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, contentType string) error {
	if err := c.checkKey(bucket, key); err != nil {
		return err
	}
	_, err := c.internal.PutObject(ctx, bucket, key, r, size, minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return fmt.Errorf("put %s: %w", bucket, err)
	}
	return nil
}

// Get opens the object for reading; the caller closes it. A missing object returns ErrNotFound.
func (c *Client) Get(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	if err := c.checkKey(bucket, key); err != nil {
		return nil, err
	}
	obj, err := c.internal.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, translate(err, "get", bucket)
	}
	// GetObject is lazy: Stat surfaces a missing object now instead of on the first Read.
	if _, err := obj.Stat(); err != nil {
		_ = obj.Close()
		return nil, translate(err, "get", bucket)
	}
	return obj, nil
}

// Remove deletes the object. Removing a missing object is not an error.
func (c *Client) Remove(ctx context.Context, bucket, key string) error {
	if err := c.checkKey(bucket, key); err != nil {
		return err
	}
	if err := c.internal.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("remove %s: %w", bucket, err)
	}
	return nil
}

// HealthCheck returns the /readyz check: storage answers and every bucket exists.
func HealthCheck(c *Client) health.Checker {
	return health.CheckFunc("minio", func(ctx context.Context) error {
		for _, b := range c.buckets.all() {
			ok, err := c.internal.BucketExists(ctx, b)
			if err != nil {
				return fmt.Errorf("bucket %s: %w", b, err)
			}
			if !ok {
				return fmt.Errorf("bucket %s does not exist", b)
			}
		}
		return nil
	})
}

func (c *Client) check(bucket, key string, ttl time.Duration) error {
	if ttl <= 0 || ttl > MaxURLTTL {
		return fmt.Errorf("storage: url ttl must be between 1s and %s", MaxURLTTL)
	}
	return c.checkKey(bucket, key)
}

// checkKey accepts only configured buckets and relative keys without dot segments.
func (c *Client) checkKey(bucket, key string) error {
	if !c.known[bucket] {
		return fmt.Errorf("storage: unknown bucket %q", bucket)
	}
	if key == "" || strings.HasPrefix(key, "/") {
		return errors.New("storage: key must be a non-empty relative path")
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("storage: key has an empty or dot segment")
		}
	}
	return nil
}

func translate(err error, op, bucket string) error {
	if minio.ToErrorResponse(err).Code == minio.NoSuchKey {
		return ErrNotFound
	}
	return fmt.Errorf("%s %s: %w", op, bucket, err)
}
