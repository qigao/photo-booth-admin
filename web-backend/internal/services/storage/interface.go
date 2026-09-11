package storage

import (
	"context"
	"io"
)

// Storage defines the interface for image storage
type Storage interface {
	Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) (string, error)
	Delete(ctx context.Context, key string) error
	GetURL(ctx context.Context, key string) (string, error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	GeneratePresignedPutURL(ctx context.Context, key string, contentType string) (string, error)
	GeneratePresignedGetURL(ctx context.Context, key string) (string, error)
}
