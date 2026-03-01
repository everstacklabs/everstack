package s3

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/everstacklabs/everstack/internal/storage"
)

// Config holds the configuration for an S3-compatible storage backend.
type Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	PathPrefix      string
	ForcePathStyle  bool // true for MinIO
}

// Store implements storage.ObjectStore using AWS SDK v2.
// Compatible with S3, R2, MinIO, and any S3-compatible backend.
type Store struct {
	client     *s3.Client
	presigner  *s3.PresignClient
	bucket     string
	pathPrefix string
}

// debugTransport wraps an http.RoundTripper and logs the request URL.
type debugTransport struct {
	wrapped http.RoundTripper
}

func (d *debugTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	dump, _ := httputil.DumpRequestOut(req, false)
	slog.Info("s3 HTTP request", "method", req.Method, "url", req.URL.String(), "host", req.Host, "dump", string(dump))
	resp, err := d.wrapped.RoundTrip(req)
	if resp != nil {
		slog.Info("s3 HTTP response", "status", resp.StatusCode, "url", req.URL.String())
	}
	if err != nil {
		slog.Error("s3 HTTP error", "url", req.URL.String(), "error", err)
	}
	return resp, err
}

// normalizeBaseEndpoint strips a duplicated trailing bucket segment from the endpoint
// (e.g. https://host/bucket + bucket=bucket), regardless of addressing style.
func normalizeBaseEndpoint(endpoint, bucket string) string {
	if endpoint == "" || bucket == "" {
		return endpoint
	}

	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return endpoint
	}

	trimmedPath := strings.Trim(u.Path, "/")
	if trimmedPath == "" {
		return endpoint
	}

	parts := strings.Split(trimmedPath, "/")
	if parts[len(parts)-1] != bucket {
		return endpoint
	}

	parts = parts[:len(parts)-1]
	if len(parts) == 0 {
		u.Path = ""
	} else {
		u.Path = "/" + strings.Join(parts, "/")
	}
	u.RawPath = ""

	return u.String()
}

// New creates a new S3-compatible object store.
func New(ctx context.Context, cfg Config) (*Store, error) {
	region := cfg.Region
	if region == "" {
		region = "auto" // R2 uses "auto"
	}
	endpoint := normalizeBaseEndpoint(cfg.Endpoint, cfg.Bucket)
	if endpoint != cfg.Endpoint {
		slog.Warn("s3.New: normalized base endpoint that included the bucket for path-style requests",
			"bucket", cfg.Bucket,
			"endpoint", cfg.Endpoint,
			"normalizedEndpoint", endpoint,
		)
	}

	debugClient := &http.Client{
		Transport: &debugTransport{wrapped: http.DefaultTransport},
	}

	awsCfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion(region),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			cfg.AccessKeyID, cfg.SecretAccessKey, "",
		)),
		config.WithHTTPClient(debugClient),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
		if cfg.ForcePathStyle {
			o.UsePathStyle = true
		}
	})

	return &Store{
		client:     client,
		presigner:  s3.NewPresignClient(client),
		bucket:     cfg.Bucket,
		pathPrefix: cfg.PathPrefix,
	}, nil
}

func (s *Store) fullKey(key string) string {
	if s.pathPrefix != "" {
		return s.pathPrefix + "/" + key
	}
	return key
}

func (s *Store) Put(ctx context.Context, bucket, key, contentType string, body io.Reader) error {
	b := bucket
	if b == "" {
		b = s.bucket
	}

	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(b),
		Key:         aws.String(s.fullKey(key)),
		ContentType: aws.String(contentType),
		Body:        body,
	})
	if err != nil {
		return fmt.Errorf("failed to upload object: %w", err)
	}
	return nil
}

func (s *Store) PutPresignedURL(ctx context.Context, bucket, key, contentType string, sizeBytes int64, expiry time.Duration) (string, map[string]string, error) {
	b := bucket
	if b == "" {
		b = s.bucket
	}

	input := &s3.PutObjectInput{
		Bucket:      aws.String(b),
		Key:         aws.String(s.fullKey(key)),
		ContentType: aws.String(contentType),
	}
	if sizeBytes > 0 {
		input.ContentLength = aws.Int64(sizeBytes)
	}

	result, err := s.presigner.PresignPutObject(ctx, input, s3.WithPresignExpires(expiry))
	if err != nil {
		return "", nil, fmt.Errorf("failed to create presigned upload URL: %w", err)
	}

	headers := make(map[string]string)
	for k, v := range result.SignedHeader {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}

	return result.URL, headers, nil
}

func (s *Store) GetPresignedURL(ctx context.Context, bucket, key string, expiry time.Duration) (string, error) {
	b := bucket
	if b == "" {
		b = s.bucket
	}

	result, err := s.presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b),
		Key:    aws.String(s.fullKey(key)),
	}, s3.WithPresignExpires(expiry))
	if err != nil {
		return "", fmt.Errorf("failed to create presigned download URL: %w", err)
	}

	return result.URL, nil
}

func (s *Store) Put(ctx context.Context, bucket, key, contentType string, body io.Reader) (string, error) {
	b := bucket
	if b == "" {
		b = s.bucket
	}

	result, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(b),
		Key:         aws.String(s.fullKey(key)),
		ContentType: aws.String(contentType),
		Body:        body,
	})
	if err != nil {
		return "", fmt.Errorf("failed to put object: %w", err)
	}

	etag := ""
	if result.ETag != nil {
		etag = strings.Trim(*result.ETag, "\"")
	}
	return etag, nil
}

func (s *Store) Delete(ctx context.Context, bucket, key string) error {
	b := bucket
	if b == "" {
		b = s.bucket
	}

	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b),
		Key:    aws.String(s.fullKey(key)),
	})
	if err != nil {
		return fmt.Errorf("failed to delete object: %w", err)
	}
	return nil
}

func (s *Store) Head(ctx context.Context, bucket, key string) (int64, string, error) {
	b := bucket
	if b == "" {
		b = s.bucket
	}

	result, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b),
		Key:    aws.String(s.fullKey(key)),
	})
	if err != nil {
		return 0, "", fmt.Errorf("failed to head object: %w", err)
	}

	ct := ""
	if result.ContentType != nil {
		ct = *result.ContentType
	}

	var size int64
	if result.ContentLength != nil {
		size = *result.ContentLength
	}

	return size, ct, nil
}

func (s *Store) List(ctx context.Context, bucket, prefix string) ([]storage.BucketObject, error) {
	b := bucket
	if b == "" {
		b = s.bucket
	}

	fullPrefix := s.fullKey(prefix)

	slog.Info("s3.List: calling ListObjectsV2",
		"bucket", b,
		"prefix", fullPrefix,
		"storeBucket", s.bucket,
		"pathPrefix", s.pathPrefix,
	)

	// First try HeadBucket to verify access
	_, headErr := s.client.HeadBucket(ctx, &s3.HeadBucketInput{
		Bucket: aws.String(b),
	})
	if headErr != nil {
		slog.Error("s3.List: HeadBucket failed", "bucket", b, "error", headErr)
	} else {
		slog.Info("s3.List: HeadBucket succeeded", "bucket", b)
	}

	var objects []storage.BucketObject
	var continuationToken *string

	for {
		input := &s3.ListObjectsV2Input{
			Bucket: aws.String(b),
		}
		if fullPrefix != "" {
			input.Prefix = aws.String(fullPrefix)
		}
		if continuationToken != nil {
			input.ContinuationToken = continuationToken
		}

		result, err := s.client.ListObjectsV2(ctx, input)
		if err != nil {
			return nil, fmt.Errorf("failed to list objects: %w", err)
		}

		for _, obj := range result.Contents {
			key := ""
			if obj.Key != nil {
				key = *obj.Key
				// Strip the pathPrefix back out so keys are consistent
				if s.pathPrefix != "" && strings.HasPrefix(key, s.pathPrefix+"/") {
					key = key[len(s.pathPrefix)+1:]
				}
			}
			var size int64
			if obj.Size != nil {
				size = *obj.Size
			}
			var lastMod time.Time
			if obj.LastModified != nil {
				lastMod = *obj.LastModified
			}
			objects = append(objects, storage.BucketObject{
				Key:          key,
				SizeBytes:    size,
				LastModified: lastMod,
			})
		}

		if result.IsTruncated == nil || !*result.IsTruncated {
			break
		}
		continuationToken = result.NextContinuationToken
	}

	return objects, nil
}

// Verify interface compliance at compile time.
var _ storage.ObjectStore = (*Store)(nil)
