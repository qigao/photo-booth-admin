package mqttprotocol

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
)

const (
	// MQTT topic contract shared with:
	// - C++ Retro apps: shared/common/include/picimpact/mqtt_topics.h
	// - TypeScript frontend: frontend/src/types/mqtt.ts
	SuffixCameraEvent    = "camera/event"
	SuffixCameraCommand  = "camera/command"
	SuffixTridentEvent   = "trident/event"
	SuffixTridentCommand = "trident/command"
)

type DeviceTopic struct {
	DomainID   string
	GroupID    string
	DeviceName string
	Suffix     string
}

type ServiceEventTopic struct {
	DomainID string
	ClientID string
	Suffix   string
}

func DomainID() string {
	return strings.TrimSpace(flowieconfig.CurrentBusinessDomain())
}

func DeviceTopicName(groupID, deviceName, suffix string) string {
	if strings.ContainsAny(deviceName, "+#") {
		return ""
	}
	return DeviceTopicNameInDomain(DomainID(), groupID, deviceName, suffix)
}

func DeviceTopicNameInDomain(domainID, groupID, deviceName, suffix string) string {
	if !IsCommandSuffix(suffix) {
		return ""
	}
	segments := []string{domainID, groupID}
	for index := range segments {
		segments[index] = strings.TrimSpace(segments[index])
		if !topicSegmentValid(segments[index]) {
			return ""
		}
	}
	deviceName = strings.TrimSpace(deviceName)
	if deviceName != "+" && !topicSegmentValid(deviceName) {
		return ""
	}
	suffixParts, ok := topicSuffixParts(suffix)
	if !ok {
		return ""
	}
	return strings.Join(append([]string{segments[0], "groups", segments[1], "devices", deviceName}, suffixParts...), "/")
}

func ServiceEventTopicNameInDomain(domainID, clientID, suffix string) string {
	domainID = strings.TrimSpace(domainID)
	clientID = strings.TrimSpace(clientID)
	if !topicSegmentValid(domainID) || !topicSegmentValid(clientID) || strings.ContainsAny(clientID, "+#") || !IsEventSuffix(suffix) {
		return ""
	}
	return strings.Join([]string{domainID, "service", clientID, suffix}, "/")
}

func ServiceEventTopicName(clientID, suffix string) string {
	return ServiceEventTopicNameInDomain(DomainID(), clientID, suffix)
}

func ServiceCameraEventTopic(clientID string) string {
	return ServiceEventTopicName(clientID, SuffixCameraEvent)
}

func ServiceTridentEventTopic(clientID string) string {
	return ServiceEventTopicName(clientID, SuffixTridentEvent)
}

func ParseServiceEventTopic(topic string) (ServiceEventTopic, bool) {
	parts := strings.Split(strings.TrimSpace(topic), "/")
	if len(parts) != 5 || parts[1] != "service" {
		return ServiceEventTopic{}, false
	}
	for _, index := range []int{0, 2, 3, 4} {
		if !topicSegmentValid(parts[index]) || strings.ContainsAny(parts[index], "+#") {
			return ServiceEventTopic{}, false
		}
	}
	suffix := parts[3] + "/" + parts[4]
	if !IsEventSuffix(suffix) {
		return ServiceEventTopic{}, false
	}
	return ServiceEventTopic{DomainID: parts[0], ClientID: parts[2], Suffix: suffix}, true
}

// ValidateTopicFilter validates MQTT 3.1.1/5.0 wildcard placement. Empty topic
// levels are legal; '+' and '#' must each occupy a complete level and '#'
// must be the final level.
func ValidateTopicFilter(filter string) error {
	if filter == "" {
		return errors.New("mqtt topic filter is empty")
	}
	if len(filter) > 65535 {
		return errors.New("mqtt topic filter exceeds 65,535 encoded bytes")
	}
	if !utf8.ValidString(filter) || strings.ContainsRune(filter, '\x00') {
		return errors.New("mqtt topic filter is not valid UTF-8")
	}
	parts := strings.Split(filter, "/")
	for index, part := range parts {
		if strings.Contains(part, "#") && (part != "#" || index != len(parts)-1) {
			return fmt.Errorf("mqtt multi-level wildcard must occupy the final complete level")
		}
		if strings.Contains(part, "+") && part != "+" {
			return fmt.Errorf("mqtt single-level wildcard must occupy a complete level")
		}
	}
	return nil
}

func DeviceCameraCommandTopic(groupID, deviceName string) string {
	return DeviceTopicName(groupID, deviceName, SuffixCameraCommand)
}

func DeviceTridentCommandTopic(groupID, deviceName string) string {
	return DeviceTopicName(groupID, deviceName, SuffixTridentCommand)
}

func GroupDeviceTopicFilter(groupID, suffix string) string {
	return GroupDeviceTopicFilterInDomain(DomainID(), groupID, suffix)
}

func GroupDeviceTopicFilterInDomain(domainID, groupID, suffix string) string {
	return DeviceTopicNameInDomain(domainID, groupID, "+", suffix)
}

func ParseDeviceTopic(topic string) (DeviceTopic, bool) {
	parts := strings.Split(strings.TrimSpace(topic), "/")
	if len(parts) != 7 || parts[1] != "groups" || parts[3] != "devices" {
		return DeviceTopic{}, false
	}
	for _, index := range []int{0, 2, 4, 5, 6} {
		if !topicSegmentValid(parts[index]) {
			return DeviceTopic{}, false
		}
	}
	if strings.ContainsAny(parts[4], "+#") {
		return DeviceTopic{}, false
	}
	suffix := parts[5] + "/" + parts[6]
	if !IsCommandSuffix(suffix) {
		return DeviceTopic{}, false
	}
	return DeviceTopic{
		DomainID:   parts[0],
		GroupID:    parts[2],
		DeviceName: parts[4],
		Suffix:     suffix,
	}, true
}

func GroupDeviceCommandTopicFilters(groupID string) []string {
	return compactStrings([]string{
		GroupDeviceTopicFilter(groupID, SuffixCameraCommand),
		GroupDeviceTopicFilter(groupID, SuffixTridentCommand),
	})
}

func KnownSuffix(suffix string) bool {
	switch strings.TrimSpace(suffix) {
	case SuffixCameraEvent, SuffixCameraCommand, SuffixTridentEvent, SuffixTridentCommand:
		return true
	default:
		return false
	}
}

func IsEventSuffix(suffix string) bool {
	return suffix == SuffixCameraEvent || suffix == SuffixTridentEvent
}

func IsCommandSuffix(suffix string) bool {
	return suffix == SuffixCameraCommand || suffix == SuffixTridentCommand
}

func topicSuffixParts(suffix string) ([]string, bool) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(suffix), "/"), "/")
	if len(parts) != 2 || !KnownSuffix(strings.Join(parts, "/")) {
		return nil, false
	}
	return parts, true
}

func topicSegmentValid(value string) bool {
	if value == "" || len(value) > 255 || value == "groups" || value == "devices" {
		return false
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || strings.ContainsRune("_.:@~-", rune(character)) {
			continue
		}
		return false
	}
	return true
}

func compactStrings(values []string) []string {
	compacted := values[:0]
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			compacted = append(compacted, value)
		}
	}
	return compacted
}
