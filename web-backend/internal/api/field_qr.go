package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
)

// Field QR payloads deliberately carry the operator (tenant) id on every
// device/printer code. The miniapps can route the scan locally while the
// server remains the authority for tenant ownership.
func operatorQR(tenantID string) string {
	return "frame://operator?operator_id=" + url.QueryEscape(strings.TrimSpace(tenantID))
}

func deviceQR(tenantID, deviceID string) string {
	return "frame://device?operator_id=" + url.QueryEscape(strings.TrimSpace(tenantID)) + "&device_id=" + url.QueryEscape(strings.TrimSpace(deviceID))
}

func printerQR(tenantID, printerID string) string {
	return "frame://printer?operator_id=" + url.QueryEscape(strings.TrimSpace(tenantID)) + "&printer_id=" + url.QueryEscape(strings.TrimSpace(printerID))
}

func resolveQRTargetTenant(c *gin.Context) string {
	if c.GetString("user_role") == "super_admin" {
		return strings.TrimSpace(c.Query("tenant_id"))
	}
	return GetTenantID(c)
}

func GetOperatorFieldQR(c *gin.Context) {
	tenantID := resolveQRTargetTenant(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "operator_id is required"})
		return
	}
	var tenant models.Tenant
	if err := database.DB.Where("id = ? AND deleted_at IS NULL", tenantID).First(&tenant).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "运营商不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"kind": "operator", "operator_id": tenant.ID, "operator_name": tenant.Name, "qr": operatorQR(tenant.ID)})
}

func GetStationFieldQR(c *gin.Context) {
	var station models.Station
	query := database.DB.Where("id = ? AND deleted_at IS NULL", c.Param("id"))
	if tenantID := resolveQRTargetTenant(c); tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "设备不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"kind": "device", "operator_id": station.TenantID, "device_id": station.ID, "name": station.Name, "qr": deviceQR(station.TenantID, station.ID)})
}

func GetPrinterFieldQR(c *gin.Context) {
	var printer models.PrinterDevice
	query := database.DB.Where("id = ? AND deleted_at IS NULL", c.Param("id"))
	if tenantID := resolveQRTargetTenant(c); tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.First(&printer).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "打印机不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"kind": "printer", "operator_id": printer.TenantID, "printer_id": printer.ID, "name": printer.Name, "qr": printerQR(printer.TenantID, printer.ID)})
}
