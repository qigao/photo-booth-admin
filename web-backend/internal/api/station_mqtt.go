package api

import (
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
)

func stationCameraCommandTopic(tenantID, stationID string) string {
	scope, err := resourcescope.LoadForTenant(database.DB, tenantID)
	if err != nil {
		return ""
	}
	var station models.Station
	if err := database.DB.Select("id").Where("id = ? AND tenant_id = ?", strings.TrimSpace(stationID), strings.TrimSpace(tenantID)).First(&station).Error; err != nil {
		return ""
	}
	clientID, err := mqttsync.ClientIDForOwner(database.DB, models.MQTTPrincipalOwnerStation, station.ID)
	if err != nil {
		return ""
	}
	return mqttprotocol.DeviceCameraCommandTopic(scope.GroupID, clientID)
}
