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
	require.NoError(t, db.AutoMigrate(&models.Station{}, &models.OperationTicket{}, &models.ServiceWarranty{}, &models.ServiceRequest{}, &models.ServiceTicketLink{}, &models.AuditLog{}))
	now := time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.Station{ID: "device-a", TenantID: "tenant-a", Name: "Booth A", Type: "booth", Location: "location-a", Status: "active", LastSeen: &now}).Error)
	require.NoError(t, db.Create(&models.OperationTicket{ID: "ticket-a", TenantID: "tenant-a", LocationID: "location-a", DeviceID: "device-a", Source: "device", Title: "Printer fault", Description: "Paper jam", Status: "open", CreatedByID: "operator-a"}).Error)

	call := func(source string) *httptest.ResponseRecorder {
		gin.SetMode(gin.TestMode)
		body := bytes.NewBufferString(`{"device_id":"device-a","ticket_id":"ticket-a","source":"` + source + `","expected_revision":0,"reason":"关联打印故障"}`)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/operator/service/tickets", body)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		c.Set("user_id", "operator-a")
		LinkServiceTicket(c)
		return recorder
	}

	require.Equal(t, http.StatusCreated, call("device").Code)
	require.Equal(t, http.StatusOK, call("device").Code)
	var links []models.ServiceTicketLink
	require.NoError(t, db.Find(&links).Error)
	require.Len(t, links, 1)
	require.Equal(t, "device-a", links[0].TargetID)
	require.Equal(t, http.StatusBadRequest, call("simulation").Code)
}
