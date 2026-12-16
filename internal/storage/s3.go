// @concord-file
// @concord-implements docs/feature/stateless-deployment/architecture/s3-audio.md
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go/logging"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

type s3Objects struct {
	client *s3.Client
	bucket string
}

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func validS3Endpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(endpoint, "?#") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
	}
	return u.Scheme == "https" || u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback())
}

func NewS3(c AudioConfig) (Objects, error) {
	if !validS3Endpoint(c.Endpoint) {
		return nil, errors.New("invalid S3 endpoint")
	}
	if !bucketName.MatchString(c.Bucket) || strings.Contains(c.Bucket, "..") || net.ParseIP(c.Bucket) != nil {
		return nil, errors.New("invalid S3 bucket")
	}
	if strings.TrimSpace(c.AccessKey) == "" || strings.TrimSpace(c.SecretKey) == "" {
		return nil, errors.New("missing S3 credentials")
	}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	client := s3.New(s3.Options{
		Region: c.Region, BaseEndpoint: aws.String(c.Endpoint), UsePathStyle: true,
		Credentials:                credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, ""),
		HTTPClient:                 &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		Logger:                     logging.Nop{},
		Retryer:                    aws.NopRetryer{},
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
	})
	return &s3Objects{client: client, bucket: c.Bucket}, nil
}

// SDK errors can contain the request URL or untrusted server text.
func s3Failure(ctx context.Context, operation string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("S3 %s failed", operation)
}

func (s *s3Objects) Put(ctx context.Context, key string, body io.ReadSeeker, size int64) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: &key, Body: body, ContentLength: &size,
	})
	if err != nil {
		return s3Failure(ctx, "upload")
	}
	return nil
}

func (s *s3Objects) Range(ctx context.Context, key string, start, end, total int64) ([]byte, error) {
	if start < 0 || end < start || end >= total {
		return nil, errors.New("invalid S3 range")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.bucket, Key: &key, Range: aws.String(fmt.Sprintf("bytes=%d-%d", start, end)),
	})
	if err != nil {
		return nil, s3Failure(ctx, "download")
	}
	defer out.Body.Close()
	response, ok := middleware.GetRawResponse(out.ResultMetadata).(*smithyhttp.Response)
	length := end - start + 1
	expected := fmt.Sprintf("bytes %d-%d/%d", start, end, total)
	if !ok || response.StatusCode != http.StatusPartialContent || aws.ToString(out.ContentRange) != expected || aws.ToInt64(out.ContentLength) != length {
		return nil, errors.New("invalid S3 range response")
	}
	data, err := io.ReadAll(io.LimitReader(out.Body, length+1))
	if err != nil || int64(len(data)) != length {
		return nil, s3Failure(ctx, "range read")
	}
	return data, nil
}

func (s *s3Objects) Delete(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return s3Failure(ctx, "delete")
	}
	return nil
}
