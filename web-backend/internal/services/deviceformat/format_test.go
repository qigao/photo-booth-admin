package deviceformat

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStorageDevicePrefixUsesDeviceScope(t *testing.T) {
	prefix, err := StorageDevicePrefix("beijing", "great-wall", "device-a")

	require.NoError(t, err)
	assert.Equal(t, "beijing/great-wall/device-a/", prefix)
}

func TestParseStorageDevicePath(t *testing.T) {
	parsed, ok := ParseStorageDevicePath("beijing/great-wall/device-a/photos/2026/04/19/image.jpg")

	require.True(t, ok)
	assert.Equal(t, "beijing", parsed.RegionID)
	assert.Equal(t, "great-wall", parsed.GroupID)
	assert.Equal(t, "device-a", parsed.DeviceName)
	assert.Equal(t, []string{"photos", "2026", "04", "19", "image.jpg"}, parsed.Rest)
}

func TestStorageDevicePrefixRejectsUnsafeSegments(t *testing.T) {
	_, err := StorageDevicePrefix("beijing", "great-wall", "../device")

	require.Error(t, err)
}
