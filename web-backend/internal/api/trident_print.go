package api

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"gorm.io/gorm"
)

func paidCameraPrintImages(tx *gorm.DB, orderID string) ([]string, error) {
	var items []models.PrintOrderItem
	if err := tx.Where("print_order_id=?", orderID).Order("id ASC").Limit(cameraMaxSelectedPhotos + 1).Find(&items).Error; err != nil {
		return nil, err
	}
	cameraSelection := false
	for _, item := range items {
		cameraSelection = cameraSelection || strings.HasPrefix(item.ImageID, "camera-")
	}
	if !cameraSelection {
		return nil, nil
	}
	imageIDs := make([]string, 0, len(items))
	for _, item := range items {
		if !strings.HasPrefix(item.ImageID, "camera-") || len(item.ImageID) != len("camera-")+64 || item.Quantity <= 0 || item.Quantity > cameraMaxSelectedPhotos-len(imageIDs) {
			return nil, errors.New("invalid paid Camera photo selection")
		}
		for copy := 0; copy < item.Quantity; copy++ {
			imageIDs = append(imageIDs, item.ImageID)
		}
	}
	return imageIDs, nil
}

// Called inside the winning payment transaction. The immutable selected image
// IDs are resolved against image-mcp's local journal by the originating Trident.
func enqueuePaidStationPrint(tx *gorm.DB, order models.PrintOrder, paymentID string) error {
	if order.DeviceID == "" {
		return nil
	}
	imageIDs, err := paidCameraPrintImages(tx, order.ID)
	if err != nil || len(imageIDs) == 0 {
		return err
	}
	// Operator-initiated first submissions share the paid order's identity.
	var prior int64
	if err := tx.Model(&models.DeviceCommandOutbox{}).Where("tenant_id = ? AND device_id = ? AND kind = ? AND aggregate_id = ? AND generation = ?",
		order.TenantID, order.DeviceID, "print", order.ID, devicecommand.MaintenanceGeneration).Count(&prior).Error; err != nil || prior > 0 {
		return err
	}
	var payment models.Payment
	if err := tx.Where("id=? AND tenant_id=? AND order_id=? AND status=?", paymentID, order.TenantID, order.ID, "success").First(&payment).Error; err != nil {
		return err
	}
	var principal models.MQTTPrincipal
	if err := tx.Where("tenant_id=? AND owner_type=? AND owner_id=? AND enabled=?", order.TenantID, models.MQTTPrincipalOwnerStation, order.DeviceID, true).First(&principal).Error; err != nil {
		return err
	}
	clientID, err := mqttsync.ClientIDForPrincipal(&principal)
	if err != nil {
		return err
	}
	owner, err := resourcescope.ResolveDeviceByClientID(tx, clientID)
	if err != nil {
		return err
	}
	envelope, err := devicecommand.NewEnvelope(order.ID+":print", order.DeviceID, "print", map[string]interface{}{
		"source": "payment", "order_id": order.ID, "image_ids": imageIDs,
	})
	if err != nil {
		return err
	}
	envelope.CorrelationID = order.ID
	envelope.CausationID = "payment:" + paymentID + ":success"
	envelope.AggregateID = order.ID
	payload, err := json.Marshal(envelope)
	if err != nil {
		return err
	}
	_, err = deviceoutbox.Enqueue(tx, deviceoutbox.Message{
		MessageID: envelope.MessageID, OperationID: envelope.OperationID, TenantID: order.TenantID, DeviceID: order.DeviceID,
		Topic: mqttprotocol.DeviceTridentCommandTopic(owner.Scope.GroupID, clientID), Kind: "print", PayloadJSON: payload,
		CorrelationID: order.ID, CausationID: envelope.CausationID, AggregateID: order.ID,
		Generation: envelope.Generation, AggregateSequence: envelope.AggregateSequence,
	})
	return err
}
