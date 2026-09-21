package api

import (
	"context"
	"encoding/json"
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func setupPaidSelection(t *testing.T) models.Payment {
	setupPrintFulfillmentTest(t, "pending")
	require.NoError(t, database.DB.AutoMigrate(&models.PrintOrderItem{}, &models.PaymentLog{}, &models.PaymentRefundRequest{}))
	require.NoError(t, database.DB.Model(&models.PrintOrder{}).Where("id=?", "order-a").Update("status", "created").Error)
	require.NoError(t, database.DB.Create(&models.PrintOrderItem{ID: "selection-1", PrintOrderID: "order-a", ImageID: cameraPhotoImageID("order-a", "swap_1"), Quantity: 2}).Error)
	var payment models.Payment
	require.NoError(t, database.DB.First(&payment, "id=?", "payment-a").Error)
	return payment
}
func TestPaymentSuccessEnqueuesPrintWithoutCameraRequest(t *testing.T) {
	payment := setupPaidSelection(t)
	processed, err := applyPaymentStatusUpdate(&payment, "alipay", "success", "verified", "txn-1", "", "", "notice-1")
	require.NoError(t, err)
	require.True(t, processed)
	_, err = applyPaymentStatusUpdate(&payment, "alipay", "success", "verified", "txn-1", "", "", "notice-1")
	require.NoError(t, err)
	_, err = applyPaymentStatusUpdate(&payment, "alipay", "success", "verified-again", "txn-1", "", "", "notice-2")
	require.NoError(t, err)
	var commands []models.DeviceCommandOutbox
	require.NoError(t, database.DB.Where("kind=?", "print").Find(&commands).Error)
	require.Len(t, commands, 1)
	require.Contains(t, commands[0].Topic, "camera-principal/trident/command")
	require.Equal(t, "payment:payment-a:success", commands[0].CausationID)
	var envelope map[string]interface{}
	require.NoError(t, json.Unmarshal(commands[0].PayloadJSON, &envelope))
	payload := envelope["payload"].(map[string]interface{})
	require.Equal(t, "payment", payload["source"])
	require.Equal(t, []interface{}{cameraPhotoImageID("order-a", "swap_1"), cameraPhotoImageID("order-a", "swap_1")}, payload["image_ids"])
	require.NotContains(t, payload, "photo_paths")
	var order models.PrintOrder
	require.NoError(t, database.DB.First(&order, "id=?", "order-a").Error)
	require.Equal(t, "paid", order.Status)
	// A second provider payment is refunded, never a second print command.
	loser := models.Payment{ID: "payment-b", TenantID: "tenant-a", OrderID: "order-a", Provider: "alipay", Status: "pending", Amount: 12.5}
	require.NoError(t, database.DB.Create(&loser).Error)
	_, err = applyPaymentStatusUpdate(&loser, "alipay", "success", "duplicate-payment", "txn-2", "", "", "notice-3")
	require.NoError(t, err)
	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Where("kind=?", "print").Count(&count).Error)
	require.Equal(t, int64(1), count)
}
func TestPrintOutboxFailureRollsBackPaymentAndAllowsSameNotificationRetry(t *testing.T) {
	payment := setupPaidSelection(t)
	publish := func(context.Context, string, []byte) error { return nil }
	require.NoError(t, deviceoutbox.Configure(database.DB, publish, deviceoutbox.Options{MaxPendingCommands: 1, TTL: time.Hour}))
	_, err := applyPaymentStatusUpdate(&payment, "alipay", "success", "verified", "txn-1", "", "", "notice-1")
	require.Error(t, err)
	require.NoError(t, database.DB.First(&payment, "id=?", "payment-a").Error)
	require.Equal(t, "pending", payment.Status)
	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, database.DB.Model(&models.PaymentLog{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, deviceoutbox.Configure(database.DB, publish, deviceoutbox.Options{MaxPendingCommands: 10, TTL: time.Hour}))
	processed, err := applyPaymentStatusUpdate(&payment, "alipay", "success", "verified", "txn-1", "", "", "notice-1")
	require.NoError(t, err)
	require.True(t, processed)
	require.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Where("kind=?", "print").Count(&count).Error)
	require.Equal(t, int64(1), count)
}
func TestFailedPaymentDoesNotEnqueuePrint(t *testing.T) {
	payment := setupPaidSelection(t)
	_, err := applyPaymentStatusUpdate(&payment, "alipay", "failed", "failed", "txn-1", "", "", "notice-1")
	require.NoError(t, err)
	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Where("kind=?", "print").Count(&count).Error)
	require.Zero(t, count)
}
