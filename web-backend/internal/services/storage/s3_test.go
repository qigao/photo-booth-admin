package storage

import (
	"context"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestS3SignsOrderBucketAndDefaultBucket(t *testing.T) {
	storage, err := NewS3Storage(S3Config{"https://photos.example", "booth", "reader", "private-token", "gallery", time.Second, time.Minute, time.Minute})
	require.NoError(t, err)
	for _, tc := range []struct{ key, path string }{{"images/a.jpg", "/gallery/images/a.jpg"}, {"s3://ord-session/client/原图.jpg", "/ord-session/client/原图.jpg"}} {
		link, err := storage.GeneratePresignedGetURL(context.Background(), tc.key)
		require.NoError(t, err)
		parsed, err := url.Parse(link)
		require.NoError(t, err)
		require.Equal(t, tc.path, parsed.Path)
		require.Contains(t, parsed.Query().Get("X-Amz-Credential"), "/booth/s3/aws4_request")
		require.Equal(t, "60", parsed.Query().Get("X-Amz-Expires"))
		require.NotEmpty(t, parsed.Query().Get("X-Amz-Signature"))
		require.NotContains(t, link, "private-token")
	}
	for _, key := range []string{"", "../private", "a/../b", "s3://bad", "s3://UPPER/a", "s3://ord-session//a"} {
		_, err = storage.GeneratePresignedGetURL(context.Background(), key)
		require.Error(t, err)
	}
}

func TestS3ObjectOperations(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		require.Equal(t, "/ord-session/client/photo.jpg", r.URL.Path)
		require.Contains(t, r.Header.Get("Authorization"), "AWS4-HMAC-SHA256")
		switch r.Method {
		case http.MethodPut:
			data, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.Equal(t, "picture", string(data))
		case http.MethodGet:
			_, _ = w.Write([]byte("picture"))
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	storage, err := NewS3Storage(S3Config{server.URL, "booth", "reader", "private-token", "gallery", time.Second, time.Minute, time.Minute})
	require.NoError(t, err)
	const key = "s3://ord-session/client/photo.jpg"
	_, err = storage.Upload(context.Background(), key, strings.NewReader("picture"), 7, "image/jpeg")
	require.NoError(t, err)
	reader, err := storage.Get(context.Background(), key)
	require.NoError(t, err)
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	require.Equal(t, "picture", string(data))
	require.NoError(t, storage.Delete(context.Background(), key))
	require.Equal(t, []string{"PUT", "GET", "DELETE"}, methods)
}

func TestS3OrderPreparationAndObjectVerification(t *testing.T) {
	created := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/ord-session" {
			if created {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte("<Error><Code>BucketAlreadyOwnedByYou</Code></Error>"))
				return
			}
			created = true
			return
		}
		if r.Method == http.MethodHead && r.URL.Path == "/ord-session/client/thumbnail.jpg" {
			w.Header().Set("Content-Length", "100")
			w.Header().Set("Content-Type", "image/jpeg")
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	store, err := NewS3Storage(S3Config{server.URL, "booth", "backend", "secret", "gallery", time.Second, time.Minute, time.Minute})
	require.NoError(t, err)
	require.NoError(t, store.EnsureOrderBucket(context.Background(), "ord-session"))
	require.NoError(t, store.EnsureOrderBucket(context.Background(), "ord-session"))
	require.Error(t, store.EnsureOrderBucket(context.Background(), "gallery"))
	require.NoError(t, store.VerifyPhotoObject(context.Background(), "s3://ord-session/client/thumbnail.jpg", 100))
	require.Error(t, store.VerifyPhotoObject(context.Background(), "s3://ord-session/client/thumbnail.jpg", 99))
	require.Error(t, store.VerifyPhotoObject(context.Background(), "s3://ord-session/client/missing.jpg", 100))
}
