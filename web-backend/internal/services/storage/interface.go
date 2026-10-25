package storage

import (
	"context"
)

// Storage defines the interface for image storage
type Storage interface {
	Delete(ctx context.Context, key string) error
	GetURL(ctx context.Context, key string) (string, error)
	GeneratePresignedPutURL(ctx context.Context, key string, contentType string) (string, error)
	GeneratePresignedGetURL(ctx context.Context, key string) (string, error)
}

type ObjectInspector interface {
	Stat(ctx context.Context, key string) (ObjectInfo, error)
}
