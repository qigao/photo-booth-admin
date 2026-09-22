package storage

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	attachmentURL, err := storage.GeneratePresignedAttachmentGetURL(context.Background(), "operators/tenant-a/attachment.pdf")
	require.NoError(t, err)
	parsedAttachment, err := url.Parse(attachmentURL)
	require.NoError(t, err)
	require.Equal(t, "attachment", parsedAttachment.Query().Get("response-content-disposition"))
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
	info, err := store.Stat(context.Background(), "s3://ord-session/client/thumbnail.jpg")
	require.NoError(t, err)
	require.EqualValues(t, 100, info.Size)
	require.Equal(t, "image/jpeg", info.ContentType)
	require.Error(t, store.VerifyPhotoObject(context.Background(), "s3://ord-session/client/thumbnail.jpg", 99))
	require.Error(t, store.VerifyPhotoObject(context.Background(), "s3://ord-session/client/missing.jpg", 100))
}

func TestEnsureDefaultBucket(t *testing.T) {
	for _, tc := range []struct {
		name       string
		headStatus int
		putStatus  int
		wantPuts   int
		wantError  bool
	}{
		{name: "already exists", headStatus: http.StatusOK},
		{name: "missing", headStatus: http.StatusNotFound, wantPuts: 1},
		{name: "head forbidden", headStatus: http.StatusForbidden, wantError: true},
		{name: "create forbidden", headStatus: http.StatusNotFound, putStatus: http.StatusForbidden, wantPuts: 1, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			puts := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/gallery", r.URL.Path)
				require.Contains(t, r.Header.Get("Authorization"), "AWS4-HMAC-SHA256")
				switch r.Method {
				case http.MethodHead:
					w.WriteHeader(tc.headStatus)
				case http.MethodPut:
					puts++
					if tc.putStatus != 0 {
						w.WriteHeader(tc.putStatus)
					}
				default:
					t.Errorf("unexpected request: %s", r.Method)
				}
			}))
			defer server.Close()
			store, err := NewS3Storage(S3Config{server.URL, "booth", "manager", "secret", "gallery", time.Second, time.Minute, time.Minute})
			require.NoError(t, err)
			err = store.EnsureDefaultBucket(context.Background())
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.wantPuts, puts)
		})
	}
}
