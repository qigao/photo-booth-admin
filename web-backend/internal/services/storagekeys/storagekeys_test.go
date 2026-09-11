package storagekeys

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOriginalPhotoBuildsGroupScopedKey(t *testing.T) {
	key, err := OriginalPhoto("beijing", "great-wall", "user-a", "image-a", "capture.JPG", time.Date(2026, 4, 19, 12, 0, 0, 0, time.UTC))

	require.NoError(t, err)
	assert.Equal(t, "beijing/great-wall/users/user-a/photos/2026/04/19/image-a.jpg", key)
}

func TestOriginalPhotoRejectsUnsafeSegments(t *testing.T) {
	_, err := OriginalPhoto("beijing", "great-wall", "../user", "image-a", "capture.jpg", time.Time{})

	require.Error(t, err)
}

func TestGroupPackageBundleBuildsGroupScopedKeys(t *testing.T) {
	tests := []struct {
		name     string
		category string
		id       string
		want     string
	}{
		{name: "package", category: PackageCategoryPackage, id: "pkg-a", want: "beijing/great-wall/package/pkg-a.zip"},
		{name: "screensaver", category: PackageCategoryScreensaver, id: "screen-a", want: "beijing/great-wall/screensaver/screen-a.zip"},
		{name: "background", category: PackageCategoryBackground, id: "background-a", want: "beijing/great-wall/background/background-a.zip"},
		{name: "photo", category: PackageCategoryPhoto, id: "template-a", want: "beijing/great-wall/photo/template-a.zip"},
		{name: "config", category: PackageCategoryConfig, id: "config-a", want: "beijing/great-wall/config/config-a.zip"},
		{name: "setup", category: PackageCategorySetup, id: "setup-a", want: "beijing/great-wall/setup-package/setup-a.zip"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, err := GroupPackageBundle("beijing", "great-wall", tt.category, tt.id)

			require.NoError(t, err)
			assert.Equal(t, tt.want, key)
		})
	}
}

func TestGroupPackageBundleRejectsUnknownCategory(t *testing.T) {
	key, err := GroupPackageBundle("beijing", "great-wall", "misc", "pkg-a")

	require.Error(t, err)
	assert.Empty(t, key)
}

func TestStationOriginalPhotoBuildsGroupScopedDeviceKey(t *testing.T) {
	key, err := StationOriginalPhoto("beijing", "great-wall", "station-a", "image-a", "capture.png", time.Date(2026, 4, 19, 12, 0, 0, 0, time.UTC))

	require.NoError(t, err)
	assert.Equal(t, "beijing/great-wall/station-a/photos/2026/04/19/image-a.png", key)
}
