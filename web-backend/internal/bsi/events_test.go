package bsi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func TestBSIFactsCommitToOrdersPaymentsAndRefunds(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}, &models.BSIBusinessReceipt{}))
	for _, id := range []string{"operator-a", "operator-b"} {
		require.NoError(t, db.Create(&models.Tenant{ID: id, Name: id, Slug: id}).Error)
	}
	require.NoError(t, db.Create(&models.PrintOrder{ID: "foreign-order", TenantID: "operator-b"}).Error)
	config := Config{TenantID: "operator-a", GroupID: "store-a", Token: strings.Repeat("T", 43), EventSource: "service:retro-facts", EventToken: strings.Repeat("R", 43)}
	handler, err := Mount(config, db, http.NotFoundHandler())
	require.NoError(t, err)
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)

	request := func(method, path, token, rev, body string, status int) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("BSI-Version", version)
		req.Header.Set("BSI-Revision", rev)
		req.Header.Set("X-Request-ID", "event-fixture-01")
		req.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { response.Body.Close() })
		require.Equal(t, status, response.StatusCode, body)
		return response
	}
	res := request("GET", "/api/v1/service/descriptor", config.Token, "", "", 200)
	var descriptor struct {
		Revision     string
		Capabilities []string
		Events       []struct{ Type, Direction, SchemaVersion string }
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&descriptor))
	require.Equal(t, eventRevision, descriptor.Revision)
	require.Equal(t, []string{"query", "eventReceive"}, descriptor.Capabilities)
	require.Len(t, descriptor.Events, 3)
	for _, event := range descriptor.Events {
		require.Equal(t, "receive", event.Direction)
		require.Equal(t, revision, event.SchemaVersion)
	}
	event := func(id, kind, when, data string) string {
		return `{"eventId":"` + id + `","source":"service:retro-facts","type":"` + kind +
			`","schemaVersion":"1.0.0","tenantId":"operator-a","occurredAt":"2026-11-27T` + when +
			`Z","subject":{"groupIds":["store-a"]},"dataContentType":"application/json","data":` + data + `}`
	}
	order := event("e-order", "orders.recorded", "08:00:00", `{"orderId":"order-a","terminalId":"terminal-x","locationId":"shop-3","amountMinor":"1200","currency":"CNY"}`)
	payment := event("e-payment", "payments.confirmed", "08:01:00", `{"paymentId":"payment-a","orderId":"order-a","amountMinor":"1200","currency":"CNY","provider":"wechat","environment":"production","paymentVersion":"2","transactionId":"tx-a"}`)
	refund := event("e-refund", "refunds.processed", "08:02:00", `{"refundId":"refund-a","paymentId":"payment-a","amountMinor":"300","currency":"CNY"}`)
	post := func(body string, status int) {
		t.Helper()
		response := request("POST", "/api/v1/events", config.EventToken, eventRevision, body, status)
		require.Equal(t, "event-fixture-01", response.Header.Get("X-Request-ID"))
		if status == 503 {
			require.Equal(t, "1", response.Header.Get("Retry-After"))
		}
		response.Body.Close()
	}

	request("POST", "/api/v1/events", config.Token, eventRevision, order, 401)
	request("GET", "/api/v1/service/descriptor", config.EventToken, "", "", 401)
	request("POST", "/api/v1/events", config.EventToken, revision, order, 412)
	post(strings.Replace(order, "retro-facts", "untrusted", 1), 403)
	post(strings.Replace(order, "store-a", "store-b", 1), 403)
	post(strings.Replace(order, "order-a", "foreign-order", 1), 409)
	post(strings.Replace(order, "orders.recorded", "device.status", 1), 422)
	post(order+strings.Repeat(" ", maxPayloadBytes), 413)
	post(payment, 503)
	post(refund, 503)
	post(order, 204)
	post(order, 204)
	post(strings.Replace(order, "1200", "1210", 1), 409)
	post(payment, 204)
	post(refund, 204)
	post(strings.Replace(refund, "e-refund", "new-event-same-refund", 1), 204)
	post(strings.ReplaceAll(strings.Replace(refund, "300", "901", 1), "refund", "otherrefund"), 422)
	overRefund := event("e-over", "refunds.processed", "08:03:00", `{"refundId":"refund-b","paymentId":"payment-a","amountMinor":"901","currency":"CNY"}`)
	post(overRefund, 409)
	post(strings.Replace(overRefund, "901", "900", 1), 204)

	var savedOrder models.PrintOrder
	require.NoError(t, db.First(&savedOrder, "id = ?", "order-a").Error)
	require.Equal(t, "paid", savedOrder.Status)
	require.Equal(t, "shop-3", savedOrder.BusinessLocation)
	require.Equal(t, "terminal-x", savedOrder.DeviceID)
	require.Equal(t, "payment-a", savedOrder.PaymentID)
	var savedPayment models.Payment
	require.NoError(t, db.First(&savedPayment, "id = ?", "payment-a").Error)
	require.Equal(t, "refunded", savedPayment.Status)
	require.Equal(t, 12.0, savedPayment.Amount)
	require.Equal(t, "tx-a", savedPayment.ExternalID)
	var count int64
	require.NoError(t, db.Model(&models.PaymentRefundRequest{}).Count(&count).Error)
	require.EqualValues(t, 2, count)
	require.NoError(t, db.Model(&models.BSIBusinessReceipt{}).Count(&count).Error)
	require.EqualValues(t, 5, count)

	query := request("POST", "/api/v1/query", config.Token, eventRevision,
		`{"queryId":"orders.daily.query","parameters":{"groupIds":["store-a"],"start":"2026-11-27T00:00:00Z","end":"2026-11-28T00:00:00Z"},"page":{"limit":31}}`, 200)
	var report struct{ Rows []map[string]string }
	require.NoError(t, json.NewDecoder(query.Body).Decode(&report))
	require.Equal(t, []map[string]string{{"day": "2026-11-27", "groupId": "store-a", "orderCount": "1"}}, report.Rows)
}
