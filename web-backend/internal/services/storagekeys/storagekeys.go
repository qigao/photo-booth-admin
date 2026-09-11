package storagekeys

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/services/deviceformat"
)

func cleanSegment(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", errors.New("storage key segment is required")
	}
	if strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") || trimmed == "." || trimmed == ".." || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("invalid storage key segment: %q", value)
	}
	return trimmed, nil
}

func cleanExt(ext string) string {
	trimmed := strings.ToLower(strings.TrimSpace(ext))
	trimmed = strings.TrimPrefix(trimmed, ".")
	if trimmed == "" {
		return "jpg"
	}
	if strings.ContainsAny(trimmed, `/\.`) {
		return "bin"
	}
	return trimmed
}

func OriginalPhoto(regionID, groupID, ownerID, imageID, filename string, ts time.Time) (string, error) {
	groupPrefix, err := GroupPrefix(regionID, groupID)
	if err != nil {
		return "", err
	}
	owner, err := cleanSegment(ownerID)
	if err != nil {
		return "", err
	}
	image, err := cleanSegment(imageID)
	if err != nil {
		return "", err
	}

	ext := cleanExt(filepath.Ext(filename))
	if ts.IsZero() {
		ts = time.Now()
	}

	return fmt.Sprintf(
		"%susers/%s/photos/%04d/%02d/%02d/%s.%s",
		groupPrefix,
		owner,
		ts.Year(),
		ts.Month(),
		ts.Day(),
		image,
		ext,
	), nil
}

func StationOriginalPhoto(regionID, groupID, deviceName, imageID, filename string, ts time.Time) (string, error) {
	prefix, err := DevicePrefix(regionID, groupID, deviceName)
	if err != nil {
		return "", err
	}
	image, err := cleanSegment(imageID)
	if err != nil {
		return "", err
	}

	ext := cleanExt(filepath.Ext(filename))
	if ts.IsZero() {
		ts = time.Now()
	}

	return fmt.Sprintf(
		"%sphotos/%04d/%02d/%02d/%s.%s",
		prefix,
		ts.Year(),
		ts.Month(),
		ts.Day(),
		image,
		ext,
	), nil
}

func DevicePrefix(regionID, groupID, deviceName string) (string, error) {
	return deviceformat.StorageDevicePrefix(regionID, groupID, deviceName)
}

func GroupPrefix(regionID, groupID string) (string, error) {
	return deviceformat.StorageGroupPrefix(regionID, groupID)
}

func ParseDevicePath(key string) (deviceformat.StorageDevicePath, bool) {
	return deviceformat.ParseStorageDevicePath(key)
}

const (
	PackageCategoryPackage     = "package"
	PackageCategoryScreensaver = "screensaver"
	PackageCategoryPhoto       = "photo"
	PackageCategoryBackground  = "background"
	PackageCategoryConfig      = "config"
	PackageCategorySetup       = "setup-package"
)

func GroupPackageBundle(regionID, groupID, category, packageID string) (string, error) {
	prefix, err := GroupPrefix(regionID, groupID)
	if err != nil {
		return "", err
	}
	cleanCategory, err := cleanSegment(category)
	if err != nil {
		return "", err
	}
	if !isPackageCategory(cleanCategory) {
		return "", fmt.Errorf("invalid package storage category: %q", cleanCategory)
	}
	pkg, err := cleanSegment(packageID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%s/%s.zip", prefix, cleanCategory, pkg), nil
}

func isPackageCategory(category string) bool {
	switch category {
	case PackageCategoryPackage, PackageCategoryScreensaver, PackageCategoryPhoto, PackageCategoryBackground, PackageCategoryConfig, PackageCategorySetup:
		return true
	default:
		return false
	}
}
