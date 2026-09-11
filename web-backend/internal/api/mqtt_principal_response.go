package api

import (
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
)

type mqttCredentialResponse struct {
	Username string `json:"username"`
	Token    string `json:"token"`
	ClientID string `json:"client_id"`
}

func newMQTTCredentialResponse(principal *models.MQTTPrincipal) (mqttCredentialResponse, error) {
	clientID, err := mqttsync.ClientIDForPrincipal(principal)
	if err != nil {
		return mqttCredentialResponse{}, err
	}
	return mqttCredentialResponse{
		Username: principal.Username,
		Token:    principal.Password,
		ClientID: clientID,
	}, nil
}

func sanitizeMQTTPrincipal(principal *models.MQTTPrincipal) *models.MQTTPrincipal {
	if principal == nil {
		return nil
	}

	sanitized := *principal
	sanitized.Username = ""
	sanitized.Password = ""
	return &sanitized
}

func sanitizeStationMQTT(station *models.Station) {
	if station == nil {
		return
	}
	station.MQTT = sanitizeMQTTPrincipal(station.MQTT)
}

func sanitizeStationsMQTT(stations []models.Station) {
	for i := range stations {
		sanitizeStationMQTT(&stations[i])
	}
}

func sanitizePrinterDeviceMQTT(device *models.PrinterDevice) {
	if device == nil {
		return
	}
	device.MQTT = sanitizeMQTTPrincipal(device.MQTT)
}

func sanitizePrinterDevicesMQTT(devices []models.PrinterDevice) {
	for i := range devices {
		sanitizePrinterDeviceMQTT(&devices[i])
	}
}

func sanitizeUserMQTT(user *models.User) {
	if user == nil {
		return
	}
	user.MQTT = sanitizeMQTTPrincipal(user.MQTT)
}

func sanitizeUsersMQTT(users []models.User) {
	for i := range users {
		sanitizeUserMQTT(&users[i])
	}
}
