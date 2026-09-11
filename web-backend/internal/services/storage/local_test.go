package storage

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLocalStorage_Upload(t *testing.T) {
	// Setup temporary directory
	tmpDir, err := os.MkdirTemp("", "storage-test")
	assert.NoError(t, err)
	defer os.RemoveAll(tmpDir)

	baseURL := "http://localhost:8080/uploads"
	storage, err := NewLocalStorage(tmpDir, baseURL)
	assert.NoError(t, err)

	ctx := context.Background()
	key := "users/test-user/image.jpg"
	content := []byte("fake image content")
	reader := bytes.NewReader(content)

	// Test Upload
	url, err := storage.Upload(ctx, key, reader, int64(len(content)), "image/jpeg")
	assert.NoError(t, err)
	assert.Equal(t, baseURL+"/"+key, url)

	// Verify file exists on disk
	fullPath := filepath.Join(tmpDir, filepath.FromSlash(key))
	savedContent, err := os.ReadFile(fullPath)
	assert.NoError(t, err)
	assert.Equal(t, content, savedContent)
}

func TestLocalStorage_Get(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test")
	assert.NoError(t, err)
	defer os.RemoveAll(tmpDir)

	storage, _ := NewLocalStorage(tmpDir, "")
	key := "test.txt"
	content := []byte("hello world")

	// Manually write file
	fullPath := filepath.Join(tmpDir, key)
	err = os.WriteFile(fullPath, content, 0644)
	assert.NoError(t, err)

	// Test Get
	reader, err := storage.Get(context.Background(), key)
	assert.NoError(t, err)
	defer reader.Close()

	readContent, err := io.ReadAll(reader)
	assert.NoError(t, err)
	assert.Equal(t, content, readContent)
}

func TestLocalStorage_Delete(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage-test")
	assert.NoError(t, err)
	defer os.RemoveAll(tmpDir)

	storage, _ := NewLocalStorage(tmpDir, "")
	key := "delete-me.txt"

	// Create file
	fullPath := filepath.Join(tmpDir, key)
	err = os.WriteFile(fullPath, []byte("data"), 0644)
	assert.NoError(t, err)

	// Test Delete
	err = storage.Delete(context.Background(), key)
	assert.NoError(t, err)

	// Verify file is gone
	_, err = os.Stat(fullPath)
	assert.True(t, os.IsNotExist(err))
}

func TestLocalStorage_GetURL(t *testing.T) {
	baseURL := "http://cdn.example.com"
	storage, _ := NewLocalStorage("/tmp", baseURL)

	url, err := storage.GetURL(context.Background(), "folder/file.jpg")
	assert.NoError(t, err)
	assert.Equal(t, "http://cdn.example.com/folder/file.jpg", url)
}
