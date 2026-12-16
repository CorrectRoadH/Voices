package storage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func s3Config() AudioConfig {
	return AudioConfig{Endpoint: "https://store.example", Bucket: "voices", AccessKey: "test-id", SecretKey: "test-secret"}
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestS3Config(t *testing.T) {
	for _, endpoint := range []string{"https://store.example", "http://localhost:9000", "http://127.0.0.1", "http://[::1]:9000"} {
		c := s3Config()
		c.Endpoint = endpoint
		if _, err := NewS3(c); err != nil {
			t.Errorf("%s: %v", endpoint, err)
		}
	}
	for _, endpoint := range []string{"", "https://", "https://:9000", "http://store.example", "http://localhost.example", "ftp://localhost", "https://test-secret@store.example", "https://store.example?token=test-secret", "https://store.example#test-secret", "https://store.example:65536"} {
		c := s3Config()
		c.Endpoint = endpoint
		if _, err := NewS3(c); err == nil || strings.Contains(err.Error(), "test-secret") {
			t.Errorf("unsafe endpoint result: %v", err)
		}
	}
	for _, bad := range []func(*AudioConfig){
		func(c *AudioConfig) { c.Bucket = "" },
		func(c *AudioConfig) { c.Bucket = "audio/bucket" },
		func(c *AudioConfig) { c.Bucket = "127.0.0.1" },
		func(c *AudioConfig) { c.AccessKey = " " },
		func(c *AudioConfig) { c.SecretKey = "" },
	} {
		c := s3Config()
		bad(&c)
		if _, err := NewS3(c); err == nil {
			t.Fatal("accepted invalid S3 configuration")
		}
	}
}

type s3Transport func(*http.Request) *http.Response

func (f s3Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp := f(r)
	resp.Request = r
	return resp, nil
}

func s3TestObjects(t *testing.T, transport s3Transport) Objects {
	t.Helper()
	objects, err := NewS3(s3Config())
	if err != nil {
		t.Fatal(err)
	}
	objects.(*s3Objects).client.Options().HTTPClient.(*http.Client).Transport = transport
	return objects
}

func s3Response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestS3Objects(t *testing.T) {
	var methods []string
	objects := s3TestObjects(t, func(r *http.Request) *http.Response {
		methods = append(methods, r.Method)
		auth := r.Header.Get("Authorization")
		if r.URL.Host != "store.example" || r.URL.Path != "/voices/audio/key" || !strings.Contains(auth, "Credential=test-id/") || !strings.Contains(auth, "/us-east-1/s3/aws4_request") {
			t.Fatal("unexpected target or signing scope")
		}
		limit := 2 * time.Minute
		if r.Method == "PUT" {
			limit = 15 * time.Minute
		}
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > limit || time.Until(deadline) < limit-time.Minute {
			t.Fatalf("unexpected %s deadline: %v", r.Method, deadline)
		}
		switch r.Method {
		case "PUT":
			data, err := io.ReadAll(r.Body)
			if err != nil || string(data) != "abcde" || r.ContentLength != 5 {
				t.Fatalf("upload: %q %d %v", data, r.ContentLength, err)
			}
			return s3Response(200, "")
		case "GET":
			if r.Header.Get("Range") != "bytes=2-4" {
				t.Fatal("wrong range")
			}
			resp := s3Response(206, "cde")
			resp.Header.Set("Content-Range", "bytes 2-4/5")
			resp.Header.Set("Content-Length", "3")
			return resp
		default:
			return s3Response(204, "")
		}
	})
	ctx := t.Context()
	if err := objects.Put(ctx, "audio/key", strings.NewReader("abcde"), 5); err != nil {
		t.Fatal(err)
	}
	data, err := objects.Range(ctx, "audio/key", 2, 4, 5)
	if err != nil || string(data) != "cde" {
		t.Fatalf("range: %q %v", data, err)
	}
	if err := objects.Delete(ctx, "audio/key"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(methods, ",") != "PUT,GET,DELETE" {
		t.Fatal(methods)
	}
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestS3InvalidRanges(t *testing.T) {
	for _, tc := range []struct {
		status, length     int
		contentRange, body string
	}{
		{200, 3, "bytes 1-3/5", "bcd"},
		{206, 3, "", "bcd"},
		{206, 3, "bytes 0-2/5", "abc"},
		{206, 3, "bytes 1-3/6", "bcd"},
		{206, 2, "bytes 1-3/5", "bcd"},
		{206, 3, "bytes 1-3/5", "bc"},
		{206, 3, "bytes 1-3/5", "bcde"},
	} {
		objects := s3TestObjects(t, func(*http.Request) *http.Response {
			resp := s3Response(tc.status, tc.body)
			resp.ContentLength = int64(tc.length)
			resp.Header.Set("Content-Length", fmt.Sprint(tc.length))
			resp.Header.Set("Content-Range", tc.contentRange)
			return resp
		})
		if data, err := objects.Range(t.Context(), "audio/key", 1, 3, 5); err == nil || data != nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	objects := s3TestObjects(t, func(*http.Request) *http.Response { t.Fatal("invalid range sent"); return nil })
	for _, bounds := range [][2]int64{{-1, 0}, {2, 1}, {0, 5}} {
		if _, err := objects.Range(t.Context(), "audio/key", bounds[0], bounds[1], 5); err == nil {
			t.Errorf("accepted %v", bounds)
		}
	}
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestS3RejectRedirectAndRedact(t *testing.T) {
	for _, status := range []int{307, 403} {
		calls := 0
		objects := s3TestObjects(t, func(*http.Request) *http.Response {
			calls++
			resp := s3Response(status, "<Error><Code>AccessDenied</Code><Message>test-secret</Message></Error>")
			resp.Header.Set("Location", "https://other.example/?token=test-secret")
			return resp
		})
		ctx := t.Context()
		_, readErr := objects.Range(ctx, "audio/private", 0, 0, 1)
		for _, err := range []error{readErr, objects.Put(ctx, "audio/private", strings.NewReader("x"), 1), objects.Delete(ctx, "audio/private")} {
			if err == nil || strings.Contains(err.Error(), "test-") || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "example") {
				t.Errorf("unexpected error: %v", err)
			}
		}
		if calls != 3 {
			t.Fatalf("unexpected requests: %d", calls)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	objects := s3TestObjects(t, func(*http.Request) *http.Response { t.Fatal("canceled request sent"); return nil })
	if err := objects.Delete(ctx, "audio/key"); err != context.Canceled {
		t.Fatal(err)
	}
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestS3EarlierCallerDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	want, _ := ctx.Deadline()
	objects := s3TestObjects(t, func(r *http.Request) *http.Response {
		if got, ok := r.Context().Deadline(); !ok || !got.Equal(want) {
			t.Fatal("caller deadline lost")
		}
		return s3Response(204, "")
	})
	if err := objects.Delete(ctx, "audio/key"); err != nil {
		t.Fatal(err)
	}
}
