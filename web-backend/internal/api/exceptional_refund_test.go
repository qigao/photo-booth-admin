package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestExceptionalRefundRequiresIndependentAcknowledgementAndQueuesOneCompensation(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	handler.paymentSvc = &stubPaymentService{}
	r.POST("/api/payments/:id/refund-requests", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", c.DefaultQuery("role", "user"))
		c.Set("tenant_id", "tenant-a")
		handler.CreateRefundRequest(c)
	})
	r.POST("/api/payments/refund-requests/:id/review", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.ReviewRefundRequest(c)
	})
	r.POST("/api/payments/refund-requests/:id/compensate", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.CreateCompensationPrint(c)
	})

	require.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall"}).Error)
	require.NoError(t, database.DB.Create(&models.Station{ID: "camera-early", TenantID: "tenant-a", Name: "Early Camera"}).Error)
	require.NoError(t, database.DB.Create(&models.PrinterDevice{ID: "printer-early", TenantID: "tenant-a", StoreID: "store-a", Name: "Early Printer", Identifier: "printer-early"}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-a", models.MQTTPrincipalOwnerStation, "camera-early")
	createTestDeviceMQTTPrincipal(t, "tenant-a", models.MQTTPrincipalOwnerPrinter, "printer-early")
	printerID := "printer-early"
	require.NoError(t, database.DB.Create(&models.PrintOrder{ID: "order-early", UserID: "requester-1", TenantID: "tenant-a", DeviceID: "camera-early", StoreID: "store-a", PrinterDeviceID: &printerID, PaymentID: "payment-early", Status: "paid", PrintCopies: 2}).Error)
	require.NoError(t, database.DB.Create(&models.Payment{ID: "payment-early", OrderID: "order-early", TenantID: "tenant-a", Provider: "dummy", Amount: 20, Status: "success"}).Error)
	require.NoError(t, database.DB.Create(&models.PrintFulfillment{ID: "fulfillment-early", TenantID: "tenant-a", OrderID: "order-early", SourceDeviceID: "camera-early", TargetDeviceID: "printer-early", TargetOwnerType: models.MQTTPrincipalOwnerPrinter, SourceEventID: "source-early", CommandMessageID: "command-early", OperationID: "order-early:print", Generation: printFulfillmentGeneration, AggregateSequence: 1, Status: models.PrintFulfillmentUncertain, Manifest: []byte(`{"schema":"image_mcp.order.v1","order_id":"order-early","photos":[{"stored_name":"photo.png"}]}`)}).Error)

	requestBody := `{"amount":20,"reason":"Customer cannot wait","request_key":"refund-key-early","early_refund":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-early/refund-requests?user_id=requester-1", strings.NewReader(requestBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var created struct {
		RefundRequest models.PaymentRefundRequest `json:"refund_request"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.True(t, created.RefundRequest.EarlyRefund)
	require.Equal(t, "pending", created.RefundRequest.Status)

	req = httptest.NewRequest(http.MethodPost, "/api/payments/refund-requests/"+created.RefundRequest.ID+"/review?user_id=reviewer-1", strings.NewReader(`{"action":"approve","note":"Reviewed"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusConflict, w.Code)

	req = httptest.NewRequest(http.MethodPost, "/api/payments/refund-requests/"+created.RefundRequest.ID+"/review?user_id=reviewer-1", strings.NewReader(`{"action":"approve","note":"Reviewed early risk","accept_early":true}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var payment models.Payment
	require.NoError(t, database.DB.First(&payment, "id = ?", "payment-early").Error)
	require.Equal(t, "refunded", payment.Status)
	var approvedRefund models.PaymentRefundRequest
	require.NoError(t, database.DB.First(&approvedRefund, "id = ?", created.RefundRequest.ID).Error)
	require.True(t, approvedRefund.EarlyAcknowledged)
	require.NoError(t, database.DB.Model(&models.PrintFulfillment{}).Where("id = ?", "fulfillment-early").Updates(map[string]interface{}{"status": models.PrintFulfillmentFailed, "printed_copies": 1, "wasted_copies": 1}).Error)

	compensationBody := `{"request_key":"comp-key-early","reason":"Replace the missing copy"}`
	req = httptest.NewRequest(http.MethodPost, "/api/payments/refund-requests/"+created.RefundRequest.ID+"/compensate?user_id=reviewer-1", strings.NewReader(compensationBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var compensation struct {
		Compensation models.PrintCompensation `json:"compensation"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &compensation))
	require.Equal(t, models.PrintCompensationQueued, compensation.Compensation.Status)
	require.Equal(t, 1, compensation.Compensation.Copies)

	var fulfillments []models.PrintFulfillment
	require.NoError(t, database.DB.Where("order_id = ?", "order-early").Find(&fulfillments).Error)
	require.Len(t, fulfillments, 2)
	compensationID := compensation.Compensation.AttemptID
	require.NoError(t, MarkPrintFulfillmentDispatched(database.DB, compensationID))
	require.NoError(t, reconcilePrintFulfillmentReport(resourcescope.DeviceOwner{TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerPrinter, OwnerID: "printer-early"}, map[string]interface{}{
		"event_type": "print.invoke.accepted", "message_id": "compensation-result", "causation_id": compensationID,
		"order_id": "order-early", "printed_copies": 1, "wasted_copies": 0,
	}))
	var completedCompensation models.PrintCompensation
	require.NoError(t, database.DB.First(&completedCompensation, "id = ?", compensation.Compensation.ID).Error)
	require.Equal(t, models.PrintCompensationSucceeded, completedCompensation.Status)
	req = httptest.NewRequest(http.MethodPost, "/api/payments/refund-requests/"+created.RefundRequest.ID+"/compensate?user_id=reviewer-1", strings.NewReader(compensationBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)
	var replay struct {
		Compensation models.PrintCompensation `json:"compensation"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &replay))
	require.Equal(t, compensationID, replay.Compensation.AttemptID)
}

func TestNormalRefundRemainsBlockedWhilePrintEvidenceIsUnresolved(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	handler.paymentSvc = &stubPaymentService{}
	r.POST("/api/payments/:id/refund-requests", func(c *gin.Context) {
		c.Set("user_id", "requester-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		handler.CreateRefundRequest(c)
	})
	require.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A"}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrder{ID: "order-blocked", UserID: "requester-1", TenantID: "tenant-a", DeviceID: "camera-blocked", PaymentID: "payment-blocked", Status: "paid", PrintCopies: 1}).Error)
	require.NoError(t, database.DB.Create(&models.Payment{ID: "payment-blocked", OrderID: "order-blocked", TenantID: "tenant-a", Provider: "dummy", Amount: 10, Status: "success"}).Error)
	require.NoError(t, database.DB.Create(&models.PrintFulfillment{ID: "fulfillment-blocked", TenantID: "tenant-a", OrderID: "order-blocked", SourceDeviceID: "camera-blocked", TargetDeviceID: "printer-blocked", TargetOwnerType: models.MQTTPrincipalOwnerPrinter, SourceEventID: "source-blocked", CommandMessageID: "command-blocked", OperationID: "order-blocked:print", Generation: printFulfillmentGeneration, AggregateSequence: 1, Status: models.PrintFulfillmentUncertain, Manifest: []byte(`{"schema":"image_mcp.order.v1","order_id":"order-blocked","photos":[{"stored_name":"photo.png"}]}`)}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-blocked/refund-requests", strings.NewReader(`{"amount":10,"reason":"Unresolved"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusConflict, w.Code)
}

func intPtr(value int) *int { return &value }
