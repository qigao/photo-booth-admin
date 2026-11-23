package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

var bucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

type S3Config struct {
	Endpoint, Region, AccessKey, SecretKey, Bucket string
	Timeout, GetTTL, PutTTL                        time.Duration
}

type S3Storage struct {
	client  *s3.Client
	presign *s3.PresignClient
	config  S3Config
}

type ObjectInfo struct {
	Size        int64
	ContentType string
}

func (s *S3Storage) Stat(ctx context.Context, value string) (ObjectInfo, error) {
	bucket, key, err := s.object(value)
	if err != nil {
		return ObjectInfo{}, err
	}
	output, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &bucket, Key: &key})
	if err != nil || output.ContentLength == nil || output.ContentType == nil {
		return ObjectInfo{}, errors.New("S3 object inspection failed")
	}
	return ObjectInfo{Size: *output.ContentLength, ContentType: *output.ContentType}, nil
}

// EnsureOrderBucket is called only after the authenticated station has reserved
// the bucket in the database. Other tenants cannot claim an existing reservation.
func (s *S3Storage) EnsureOrderBucket(ctx context.Context, bucket string) error {
	if !bucketPattern.MatchString(bucket) || !strings.HasPrefix(bucket, "ord-") {
		return errors.New("invalid order bucket")
	}
	_, err := s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &bucket})
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == "BucketAlreadyOwnedByYou" {
		return nil
	}
	if err != nil {
		return errors.New("S3 order bucket creation failed")
	}
	return nil
}

// EnsureDefaultBucket creates the configured default bucket only when HeadBucket
// confirms that it is absent. Authorization and connectivity errors are not
// interpreted as absence.
func (s *S3Storage) EnsureDefaultBucket(ctx context.Context) error {
	bucket := s.config.Bucket
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &bucket})
	if err == nil {
		return nil
	}
	var responseErr *smithyhttp.ResponseError
	if !errors.As(err, &responseErr) || responseErr.HTTPStatusCode() != http.StatusNotFound {
		return errors.New("S3 default bucket inspection failed: " + err.Error())
	}
	_, err = s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &bucket})
	if err == nil {
		return nil
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == "BucketAlreadyOwnedByYou" {
		_, headErr := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &bucket})
		if headErr == nil {
			return nil
		}
		return errors.New("S3 default bucket inspection after concurrent creation failed: " + headErr.Error())
	}
	return errors.New("S3 default bucket creation failed: " + err.Error())
}

func (s *S3Storage) VerifyPhotoObject(ctx context.Context, value string, maxBytes int64) error {
	bucket, key, err := s.object(value)
	if err != nil {
		return err
	}
	output, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &bucket, Key: &key})
	if err != nil {
		return errors.New("S3 photo verification failed")
	}
	if output.ContentLength == nil || *output.ContentLength <= 0 || *output.ContentLength > maxBytes || output.ContentType == nil || !strings.HasPrefix(*output.ContentType, "image/") {
		return errors.New("invalid S3 photo size or content type")
	}
	return nil
}

// NewS3Storage uses the browser-reachable endpoint for both requests and signatures.
// Bare keys address the configured bucket; s3://bucket/key addresses an order bucket.
// Authorization belongs to the caller and must occur before signing or reading.
func NewS3Storage(config S3Config) (*S3Storage, error) {
	endpoint, err := url.Parse(config.Endpoint)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, errors.New("S3 endpoint must be an HTTP(S) origin")
	}
	if config.Region == "" || config.AccessKey == "" || config.SecretKey == "" || !bucketPattern.MatchString(config.Bucket) {
		return nil, errors.New("S3 region, credentials and valid default bucket are required")
	}
	const maxPresignTTL = 7 * 24 * time.Hour
	if config.Timeout <= 0 || config.GetTTL <= 0 || config.GetTTL > maxPresignTTL || config.PutTTL <= 0 || config.PutTTL > maxPresignTTL {
		return nil, errors.New("invalid S3 timeout or presign lifetime")
	}
	client := s3.New(s3.Options{Region: config.Region, BaseEndpoint: aws.String(strings.TrimRight(config.Endpoint, "/")), UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: config.AccessKey, SecretAccessKey: config.SecretKey}, nil
		}),
		HTTPClient: &http.Client{Timeout: config.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	return &S3Storage{client: client, presign: s3.NewPresignClient(client), config: config}, nil
}

func (s *S3Storage) object(value string) (string, string, error) {
	bucket, key := s.config.Bucket, value
	if strings.HasPrefix(value, "s3://") {
		parts := strings.SplitN(strings.TrimPrefix(value, "s3://"), "/", 2)
		if len(parts) != 2 {
			return "", "", errors.New("S3 object requires bucket and key")
		}
		bucket, key = parts[0], parts[1]
	}
	if !bucketPattern.MatchString(bucket) || key == "" || strings.HasPrefix(key, "/") || strings.ContainsAny(key, "\\\x00\r\n") || path.Clean(key) != key || key == "." || key == ".." || strings.HasPrefix(key, "../") {
		return "", "", errors.New("invalid S3 object reference")
	}
	return bucket, key, nil
}

func (s *S3Storage) Delete(ctx context.Context, value string) error {
	bucket, key, err := s.object(value)
	if err != nil {
		return err
	}
	_, err = s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &bucket, Key: &key})
	if err != nil {
		return errors.New("S3 delete failed")
	}
	return nil
}
func (s *S3Storage) GetURL(ctx context.Context, value string) (string, error) {
	return s.GeneratePresignedGetURL(ctx, value)
}
func (s *S3Storage) GeneratePresignedGetURL(ctx context.Context, value string) (string, error) {
	bucket, key, err := s.object(value)
	if err != nil {
		return "", err
	}
	result, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &bucket, Key: &key}, s3.WithPresignExpires(s.config.GetTTL))
	if err != nil {
		return "", errors.New("S3 read signing failed")
	}
	return result.URL, nil
}

func (s *S3Storage) GeneratePresignedAttachmentGetURL(ctx context.Context, value string) (string, error) {
	bucket, key, err := s.object(value)
	if err != nil {
		return "", err
	}
	result, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: &bucket, Key: &key, ResponseContentDisposition: aws.String("attachment"),
	}, s3.WithPresignExpires(s.config.GetTTL))
	if err != nil {
		return "", errors.New("S3 attachment signing failed")
	}
	return result.URL, nil
}
func (s *S3Storage) GeneratePresignedPutURL(ctx context.Context, value, contentType string) (string, error) {
	bucket, key, err := s.object(value)
	if err != nil {
		return "", err
	}
	result, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{Bucket: &bucket, Key: &key, ContentType: &contentType}, s3.WithPresignExpires(s.config.PutTTL))
	if err != nil {
		return "", errors.New("S3 upload signing failed")
	}
	return result.URL, nil
}

// PresignNewZIP keeps a recorded upload's object immutable and binds the size
// before sending the write permission to the browser.
func (s *S3Storage) PresignNewZIP(ctx context.Context, value string, size int64) (string, error) {
	bucket, key, err := s.object(value)
	if err != nil {
		return "", err
	}
	result, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{Bucket: &bucket, Key: &key,
		ContentType: aws.String("application/zip"), ContentLength: aws.Int64(size), IfNoneMatch: aws.String("*")}, s3.WithPresignExpires(s.config.PutTTL))
	if err != nil {
		return "", errors.New("S3 software upload signing failed")
	}
	if result.SignedHeader.Get("If-None-Match") != "*" || result.SignedHeader.Get("Content-Length") == "" {
		return "", errors.New("S3 software upload requires signed write preconditions")
	}
	return result.URL, nil
}

// OpenObject transfers ownership of the S3 response body to the caller.
func (s *S3Storage) OpenObject(ctx context.Context, value string) (io.ReadCloser, error) {
	bucket, key, err := s.object(value)
	if err != nil {
		return nil, err
	}
	result, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &bucket, Key: &key})
	if err != nil {
		return nil, errors.New("S3 object read failed")
	}
	return result.Body, nil
}
