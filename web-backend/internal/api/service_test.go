package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestServiceRequestTransitionsFollowLegacyWorkflow(t *testing.T) {
	valid := [][3]string{{"submitted", "confirm", "confirmed"}, {"confirmed", "ship", "shipped"}, {"shipped", "receive", "received"}}
	for _, transition := range valid {
		next, ok := serviceRequestStatus(transition[0], transition[1])
		if !ok || next != transition[2] {
			t.Fatalf("expected %s --%s--> %s", transition[0], transition[1], transition[2])
		}
	}
	if _, ok := serviceRequestStatus("received", "receive"); ok {
		t.Fatal("received requests must not receive twice")
	}
}

func TestListServiceRecordsHonorsPlatformTenantSelection(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	previous := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previous })
	require.NoError(t, db.AutoMigrate(&models.Station{}, &models.DeviceOwnershipHistory{}, &models.ServiceWarranty{}, &models.ServiceRequest{}, &models.ServiceRequestEvent{}, &models.OperationTicket{}, &models.ServiceTicketLink{}))
	require.NoError(t, db.Create(&models.Station{ID: "service-device-a", TenantID: "service-tenant-a", Name: "A", Type: "booth", Location: "location-a"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "service-device-b", TenantID: "service-tenant-b", Name: "B", Type: "booth", Location: "location-b"}).Error)

	call := func(tenantID string) *httptest.ResponseRecorder {
		gin.SetMode(gin.TestMode)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/operator/service?source=device&tenant_id="+tenantID, nil)
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "service-tenant-a")
		c.Set("user_id", "platform-service")
		require.NoError(t, listServiceRecords(c, false))
		return recorder
	}

	var response struct {
		Devices []struct {
			ID string `json:"device_id"`
		} `json:"devices"`
	}
	selected := call("service-tenant-b")
	require.Equal(t, http.StatusOK, selected.Code)
	require.NoError(t, json.Unmarshal(selected.Body.Bytes(), &response))
	require.Len(t, response.Devices, 1)
	require.Equal(t, "service-device-b", response.Devices[0].ID)
}
