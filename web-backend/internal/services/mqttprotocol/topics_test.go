package mqttprotocol

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
	"github.com/stretchr/testify/require"
)

func TestDeviceCommandsAndServiceEventsUseSeparateTrees(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "root-a")
	require.Equal(t, "root-a/groups/great-wall/devices/device-a/camera/command", DeviceCameraCommandTopic("great-wall", "device-a"))
	require.Equal(t, "root-a/groups/great-wall/devices/device-a/trident/command", DeviceTridentCommandTopic("great-wall", "device-a"))
	require.Equal(t, "root-a/service/device-a/camera/event", ServiceCameraEventTopic("device-a"))
	require.Equal(t, "root-a/service/device-a/trident/event", ServiceTridentEventTopic("device-a"))
	require.Empty(t, DeviceTopicNameInDomain("root-a", "great-wall", "device-a", SuffixCameraEvent))
}

func TestDeviceTopicsRejectMissingDomain(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "")
	require.Empty(t, DeviceCameraCommandTopic("great-wall", "device-a"))
	require.Empty(t, DeviceTridentCommandTopic("great-wall", "device-a"))
	require.Empty(t, ServiceCameraEventTopic("device-a"))
}

func TestDeviceTopicsRejectInvalidDeviceSegmentsButAllowFilterWildcard(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "root-a")
	require.Empty(t, ServiceCameraEventTopic("+"))
	require.Empty(t, ServiceCameraEventTopic("device/a"))
	require.Empty(t, ServiceCameraEventTopic("devices"))
	require.Empty(t, ServiceCameraEventTopic(strings.Repeat("a", 256)))
	require.Equal(t,
		"root-a/groups/great-wall/devices/+/camera/command",
		GroupDeviceTopicFilter("great-wall", SuffixCameraCommand))
}

func TestParseDeviceTopicUsesSingleGroupAndTypedTwoSegmentSuffix(t *testing.T) {
	parsed, ok := ParseDeviceTopic("root-a/groups/great-wall/devices/4fc55867-cdb8-4458-9ba7-afca8e4e2867/trident/command")
	require.True(t, ok)
	require.Equal(t, "root-a", parsed.DomainID)
	require.Equal(t, "great-wall", parsed.GroupID)
	require.Equal(t, "4fc55867-cdb8-4458-9ba7-afca8e4e2867", parsed.DeviceName)
	require.Equal(t, SuffixTridentCommand, parsed.Suffix)

	_, ok = ParseDeviceTopic("root-a/groups/great-wall/devices/device-a/event")
	require.False(t, ok)
	_, ok = ParseDeviceTopic("root-a/groups/great-wall/devices/device-a/host/event")
	require.False(t, ok)
	_, ok = ParseDeviceTopic("root-a/groups/beijing/great-wall/devices/device-a/trident/event")
	require.False(t, ok)
	_, ok = ParseDeviceTopic("root-a/service/device-a/trident/event")
	require.False(t, ok)
}

func TestServiceEventTopicCarriesOnlyDomainAndBaseClientID(t *testing.T) {
	topic := ServiceEventTopicNameInDomain("root-a", "client-a", SuffixCameraEvent)
	require.Equal(t, "root-a/service/client-a/camera/event", topic)

	parsed, ok := ParseServiceEventTopic(topic)
	require.True(t, ok)
	require.Equal(t, "root-a", parsed.DomainID)
	require.Equal(t, "client-a", parsed.ClientID)
	require.Equal(t, SuffixCameraEvent, parsed.Suffix)

	_, ok = ParseServiceEventTopic("root-a/service/+/camera/event")
	require.False(t, ok)
	_, ok = ParseServiceEventTopic("root-a/service/client-a/camera/command")
	require.False(t, ok)
}

func TestValidateTopicFilterFollowsMQTTWildcardGrammar(t *testing.T) {
	for _, filter := range []string{
		"root-a/service/+/camera/event",
		"root-a/groups/+/devices/+/trident/command",
		"root-a/groups/#",
	} {
		require.NoError(t, ValidateTopicFilter(filter), filter)
	}
	for _, filter := range []string{
		"root-a/groups/#/devices",
		"root-a/groups/device+",
		"root-a/groups/#suffix",
	} {
		require.Error(t, ValidateTopicFilter(filter), filter)
	}
	require.Error(t, ValidateTopicFilter(strings.Repeat("a", 65536)))
}

func TestDeviceTopicsUseSavedRemoteDomainWithoutRestart(t *testing.T) {
	previousConfigDB := database.ConfigDB
	t.Cleanup(func() { database.ConfigDB = previousConfigDB })

	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	database.ConfigDB = db
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("PICIMPACT_DOMAIN", "environment-domain")
	_, err = flowieconfig.Save(db, flowieconfig.Update{
		BusinessDomain:      "saved-domain",
		ManagementPrincipal: "saved-domain-admin",
		ManagementPassword:  "saved-domain-password",
	})
	require.NoError(t, err)
	config, err := flowieconfig.Load(db)
	require.NoError(t, err)
	require.NoError(t, flowieconfig.ApplyRuntime(config))
	t.Cleanup(flowieconfig.UseEnvironmentDefaults)

	require.Equal(t, "saved-domain/service/device-a/camera/event", ServiceCameraEventTopic("device-a"))
}
