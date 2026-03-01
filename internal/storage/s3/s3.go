package s3

import (
	"context"
	"fmt"
	"io"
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

// New creates a new S3-compatible object store.
func New(ctx context.Context, cfg Config) (*Store, error) {
	resolver := aws.EndpointResolverWithOptionsFunc(
		func(service, region string, options ...interface{}) (aws.Endpoint, error) {
			if cfg.Endpoint != "" {
				return aws.Endpoint{
					URL:               cfg.Endpoint,
					HostnameImmutable: true,
				}, nil
			}
			return aws.Endpoint{}, &aws.EndpointNotFoundError{}
		},
	)

	region := cfg.Region
	if region == "" {
		region = "auto" // R2 uses "auto"
	}

	awsCfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion(region),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			cfg.AccessKeyID, cfg.SecretAccessKey, "",
		)),
		config.WithEndpointResolverWithOptions(resolver),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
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

// Verify interface compliance at compile time.
var _ storage.ObjectStore = (*Store)(nil)
