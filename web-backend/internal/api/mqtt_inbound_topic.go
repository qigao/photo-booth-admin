package api

import (
	"fmt"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
)

func resolveInboundDeviceEvent(topic string) (mqttprotocol.DeviceTopic, resourcescope.DeviceOwner, bool, error) {
	topic = strings.TrimSpace(topic)
	if serviceTopic, ok := mqttprotocol.ParseServiceEventTopic(topic); ok {
		owner, err := resourcescope.ResolveDeviceByClientID(database.DB, serviceTopic.ClientID)
		if err != nil {
			return mqttprotocol.DeviceTopic{}, resourcescope.DeviceOwner{}, true, fmt.Errorf("resolve service topic owner: %w", err)
		}
		return mqttprotocol.DeviceTopic{
			DomainID: serviceTopic.DomainID, GroupID: owner.Scope.GroupID,
			DeviceName: serviceTopic.ClientID, Suffix: serviceTopic.Suffix,
		}, owner, true, nil
	}
	return mqttprotocol.DeviceTopic{}, resourcescope.DeviceOwner{}, false, nil
}
