package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLinkServiceTicketRequiresMatchingServiceContextAndIsIdempotent(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Station{}, &models.OperationTicket{}, &models.DeviceOwnershipHistory{}, &models.ServiceWarranty{}, &models.ServiceRequest{}, &models.ServiceTicketLink{}, &models.AuditLog{}))
	now := time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.Station{ID: "device-a", TenantID: "tenant-a", Name: "Booth A", Type: "booth", Location: "location-a", Status: "active", LastSeen: &now}).Error)
	require.NoError(t, db.Create(&models.DeviceOwnershipHistory{ID: "custody-a", StationID: "device-a", TenantID: "tenant-a", Location: "location-a", StartedAt: now.Add(-time.Hour), ActorID: "operator-a", Reason: "delivery"}).Error)
	require.NoError(t, db.Create(&models.OperationTicket{ID: "ticket-a", TenantID: "tenant-a", LocationID: "location-a", DeviceID: "device-a", Source: "device", Title: "Printer fault", Description: "Paper jam", Status: "open", CreatedByID: "operator-a", CreatedAt: now}).Error)
	var ticketCheck models.OperationTicket
	require.NoError(t, db.First(&ticketCheck, "id = ?", "ticket-a").Error)
	belongs, belongsErr := ticketInServiceCustody("tenant-a", "device-a", "custody-a", ticketCheck.CreatedAt)
	require.NoError(t, belongsErr)
	require.True(t, belongs, "ticket=%s custody_start=%s", ticketCheck.CreatedAt, now.Add(-time.Hour))

	call := func(source string) *httptest.ResponseRecorder {
		gin.SetMode(gin.TestMode)
		body := bytes.NewBufferString(`{"device_id":"device-a","ticket_id":"ticket-a","source":"` + source + `","expected_custody_id":"custody-a","expected_revision":0,"reason":"关联打印故障"}`)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/operator/service/tickets", body)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		c.Set("user_id", "operator-a")
		if source == "device" {
			var queryTicket models.OperationTicket
			require.NoError(t, operationTenantQuery(c, db.Model(&models.OperationTicket{})).Where("id = ? AND location_id = ? AND source = ?", "ticket-a", "location-a", source).Where("device_id = ?", "device-a").First(&queryTicket).Error)
		}
		LinkServiceTicket(c)
		return recorder
	}

	first := call("device")
	require.Equalf(t, http.StatusCreated, first.Code, "response: %s", first.Body.String())
	require.Equal(t, http.StatusOK, call("device").Code)
	var links []models.ServiceTicketLink
	require.NoError(t, db.Find(&links).Error)
	require.Len(t, links, 1)
	require.Equal(t, "device-a", links[0].TargetID)
	require.Equal(t, http.StatusBadRequest, call("simulation").Code)
}

func TestLinkServiceTicketRejectsStaleDeviceCustody(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Station{}, &models.OperationTicket{}, &models.DeviceOwnershipHistory{}, &models.ServiceWarranty{}, &models.ServiceTicketLink{}, &models.AuditLog{}))
	now := time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.Station{ID: "device-custody", TenantID: "tenant-custody", Name: "Booth", Type: "booth", Location: "location-custody", Status: "active", LastSeen: &now}).Error)
	require.NoError(t, db.Create(&models.DeviceOwnershipHistory{ID: "custody-current", StationID: "device-custody", TenantID: "tenant-custody", Location: "location-custody", StartedAt: now.Add(-time.Hour), ActorID: "operator", Reason: "delivery"}).Error)
	require.NoError(t, db.Create(&models.OperationTicket{ID: "ticket-custody", TenantID: "tenant-custody", LocationID: "location-custody", DeviceID: "device-custody", Source: "device", Title: "Printer fault", Description: "Paper jam", Status: "open", CreatedByID: "operator", CreatedAt: now}).Error)

	call := func(custody string) *httptest.ResponseRecorder {
		body := bytes.NewBufferString(`{"device_id":"device-custody","ticket_id":"ticket-custody","source":"device","expected_custody_id":"` + custody + `","expected_revision":0,"reason":"绑定当前保管期"}`)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/operator/service/tickets", body)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-custody")
		c.Set("user_id", "operator")
		LinkServiceTicket(c)
		return recorder
	}

	require.Equal(t, http.StatusConflict, call("custody-stale").Code)
	current := call("custody-current")
	require.Equalf(t, http.StatusCreated, current.Code, "response: %s", current.Body.String())
	var link models.ServiceTicketLink
	require.NoError(t, db.First(&link).Error)
	require.Equal(t, "custody-current", link.CustodyID)
}
