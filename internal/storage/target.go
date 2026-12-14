// Package storage keeps files in S3-compatible object storage: a main
// store and, optionally, a separate backup store that holds a second copy of
// the files of organizations that turn replication on. Reads fall back to
// the backup store when the main store fails.
package storage

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/abnormisdictum/odrerir/internal/tlsconf"
)

// MaxObjectSize caps what one call reads into memory. Audio is stored as
// ~64 KB encrypted chunks (see the delivery design), so objects are small.
const MaxObjectSize = 64 << 20

// ErrNotFound is returned when an object or bucket does not exist.
var ErrNotFound = errors.New("storage: not found")

// TargetConfig describes one S3 endpoint.
type TargetConfig struct {
	Endpoint  string // https://host:port
	Region    string
	AccessKey string
	SecretKey string
	TrustFile string // pinned certificate or CA (see tlsconf.Client)
	TrustPEM  []byte // the same as text, used when TrustFile is empty
}

// Target is one S3 endpoint.
type Target struct {
	Endpoint string
	c        *s3.Client
}

// NewTarget connects to an S3 endpoint over TLS 1.3 with the post-quantum
// key exchange only, trusting only TrustFile.
func NewTarget(cfg TargetConfig) (*Target, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("storage: endpoint must be https://host:port, got %q", cfg.Endpoint)
	}
	var tc *tls.Config
	if cfg.TrustFile != "" {
		tc, err = tlsconf.Client(cfg.TrustFile, u.Hostname())
	} else {
		tc, err = tlsconf.ClientPEM(cfg.TrustPEM, u.Hostname())
	}
	if err != nil {
		return nil, err
	}
	hc := &http.Client{Transport: &http.Transport{
		TLSClientConfig:       tc,
		ForceAttemptHTTP2:     true,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}}
	region := cfg.Region
	if region == "" {
		region = "us-east-1"
	}
	c := s3.New(s3.Options{
		Region:       region,
		BaseEndpoint: aws.String(cfg.Endpoint),
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
		HTTPClient:   hc,
		// Self-hosted stores may not support the newest AWS checksum headers.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return &Target{Endpoint: cfg.Endpoint, c: c}, nil
}

// Ping checks that the store answers and accepts our credentials.
func (t *Target) Ping(ctx context.Context) error {
	_, err := t.c.ListBuckets(ctx, &s3.ListBucketsInput{})
	return err
}

// EnsureBucket creates bucket if it does not exist.
func (t *Target) EnsureBucket(ctx context.Context, bucket string) error {
	if _, err := t.c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &bucket}); err == nil {
		return nil
	}
	_, err := t.c.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &bucket})
	var owned *types.BucketAlreadyOwnedByYou
	if errors.As(err, &owned) {
		return nil
	}
	return err
}

// Put stores data under key.
func (t *Target) Put(ctx context.Context, bucket, key string, data []byte) error {
	_, err := t.c.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &bucket, Key: &key, Body: bytes.NewReader(data), ContentLength: aws.Int64(int64(len(data))),
	})
	return err
}

// Get reads the object at key.
func (t *Target) Get(ctx context.Context, bucket, key string) ([]byte, error) {
	out, err := t.c.GetObject(ctx, &s3.GetObjectInput{Bucket: &bucket, Key: &key})
	if err != nil {
		var nk *types.NoSuchKey
		if errors.As(err, &nk) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer out.Body.Close()
	data, err := io.ReadAll(io.LimitReader(out.Body, MaxObjectSize+1))
	if err == nil && len(data) > MaxObjectSize {
		err = errors.New("storage: object too large")
	}
	return data, err
}

// Delete removes the object at key; deleting a missing object is not an error.
func (t *Target) Delete(ctx context.Context, bucket, key string) error {
	_, err := t.c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &bucket, Key: &key})
	return err
}

// List calls fn for every key in bucket that starts with prefix.
func (t *Target) List(ctx context.Context, bucket, prefix string, fn func(key string) error) error {
	in := &s3.ListObjectsV2Input{Bucket: &bucket}
	if prefix != "" {
		in.Prefix = &prefix
	}
	p := s3.NewListObjectsV2Paginator(t.c, in)
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			if err := fn(aws.ToString(o.Key)); err != nil {
				return err
			}
		}
	}
	return nil
}
