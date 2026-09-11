package deviceformat

import (
	"errors"
	"fmt"
	"strings"
)

type StorageDevicePath struct {
	RegionID   string
	GroupID    string
	DeviceName string
	Rest       []string
}

func StorageDevicePrefix(regionID, groupID, deviceName string) (string, error) {
	devicePrefix, err := DevicePathPrefix(regionID, groupID, deviceName)
	if err != nil {
		return "", err
	}
	return devicePrefix, nil
}

func DevicePathPrefix(regionID, groupID, deviceName string) (string, error) {
	region, err := cleanSegment(regionID)
	if err != nil {
		return "", err
	}
	group, err := cleanSegment(groupID)
	if err != nil {
		return "", err
	}
	device, err := cleanSegment(deviceName)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/%s/", region, group, device), nil
}

func StorageGroupPrefix(regionID, groupID string) (string, error) {
	region, err := cleanSegment(regionID)
	if err != nil {
		return "", err
	}
	group, err := cleanSegment(groupID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/", region, group), nil
}

func ParseStorageDevicePath(key string) (StorageDevicePath, bool) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(key), "/"), "/")
	if len(parts) < 3 {
		return StorageDevicePath{}, false
	}
	parsed := StorageDevicePath{
		RegionID:   strings.TrimSpace(parts[0]),
		GroupID:    strings.TrimSpace(parts[1]),
		DeviceName: strings.TrimSpace(parts[2]),
		Rest:       append([]string(nil), parts[3:]...),
	}
	if _, err := cleanSegment(parsed.RegionID); err != nil {
		return StorageDevicePath{}, false
	}
	if _, err := cleanSegment(parsed.GroupID); err != nil {
		return StorageDevicePath{}, false
	}
	if _, err := cleanSegment(parsed.DeviceName); err != nil {
		return StorageDevicePath{}, false
	}
	return parsed, true
}

func cleanSegment(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", errors.New("device path segment is required")
	}
	if strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") || strings.ContainsAny(trimmed, "+#") ||
		trimmed == "." || trimmed == ".." || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("invalid device path segment: %q", value)
	}
	return trimmed, nil
}
