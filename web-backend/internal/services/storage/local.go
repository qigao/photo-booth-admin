package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type LocalStorage struct {
	basePath string
	baseURL  string
}

func NewLocalStorage(basePath, baseURL string) (*LocalStorage, error) {
	if err := os.MkdirAll(basePath, 0755); err != nil {
		return nil, fmt.Errorf("failed to create storage directory: %w", err)
	}
	return &LocalStorage{
		basePath: basePath,
		baseURL:  baseURL,
	}, nil
}

func (l *LocalStorage) Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) (string, error) {
	safeKey, fullPath, err := l.resolvePath(key)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory: %w", err)
	}

	f, err := os.Create(fullPath)
	if err != nil {
		return "", fmt.Errorf("failed to create file: %w", err)
	}
	defer f.Close()

	if _, err := io.Copy(f, reader); err != nil {
		return "", fmt.Errorf("failed to save file: %w", err)
	}

	return l.GetURL(ctx, safeKey)
}

func (l *LocalStorage) Delete(ctx context.Context, key string) error {
	_, fullPath, err := l.resolvePath(key)
	if err != nil {
		return err
	}
	return os.Remove(fullPath)
}

func (l *LocalStorage) GetURL(ctx context.Context, key string) (string, error) {
	safeKey, _, err := l.resolvePath(key)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s", strings.TrimRight(l.baseURL, "/"), safeKey), nil
}

func (l *LocalStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	_, fullPath, err := l.resolvePath(key)
	if err != nil {
		return nil, err
	}
	return os.Open(fullPath)
}

func (l *LocalStorage) GeneratePresignedPutURL(ctx context.Context, key string, contentType string) (string, error) {
	// For LocalStorage, we could return an error, but it breaks the upload process if they assume presigned urls work everywhere.
	// For now, let's just return a generic error.
	return "", fmt.Errorf("GeneratePresignedPutURL is not supported for LocalStorage")
}

func (l *LocalStorage) GeneratePresignedGetURL(ctx context.Context, key string) (string, error) {
	return "", fmt.Errorf("GeneratePresignedGetURL is not supported for LocalStorage")
}

func (l *LocalStorage) resolvePath(key string) (string, string, error) {
	safeKey, err := sanitizeStorageKey(key)
	if err != nil {
		return "", "", err
	}

	fullPath := filepath.Join(l.basePath, filepath.FromSlash(safeKey))
	baseAbs, err := filepath.Abs(l.basePath)
	if err != nil {
		return "", "", fmt.Errorf("failed to resolve storage base path: %w", err)
	}
	fullAbs, err := filepath.Abs(fullPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to resolve storage path: %w", err)
	}

	prefix := baseAbs + string(os.PathSeparator)
	if fullAbs != baseAbs && !strings.HasPrefix(fullAbs, prefix) {
		return "", "", fmt.Errorf("invalid storage key")
	}

	return safeKey, fullAbs, nil
}

func sanitizeStorageKey(key string) (string, error) {
	normalized := strings.TrimSpace(strings.ReplaceAll(key, "\\", "/"))
	if normalized == "" {
		return "", fmt.Errorf("storage key is required")
	}
	if strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("invalid storage key")
	}

	cleaned := path.Clean(normalized)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", fmt.Errorf("invalid storage key")
	}

	return cleaned, nil
}
