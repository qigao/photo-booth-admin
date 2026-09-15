package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/skip2/go-qrcode"
)

const fieldQRContextKey = "frame.field.qr_required"

// ValidateFieldDeviceQR verifies that a mutation came from a physical device
// QR code belonging to the authenticated operator. The raw payload is not a
// credential; ownership and device id are always checked server-side.
func ValidateFieldDeviceQR(c *gin.Context, deviceID, raw string) error {
	if !fieldQRRequired(c) {
		return nil
	}
	parsed, err := parseFieldDeviceQR(raw)
	if err != nil || parsed.deviceID != strings.TrimSpace(deviceID) || parsed.operatorID != GetTenantID(c) {
		return fmt.Errorf("请先扫描当前设备二维码并完成绑定")
	}
	var station models.Station
	if err := database.DB.Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", parsed.deviceID, parsed.operatorID).First(&station).Error; err != nil {
		return fmt.Errorf("设备二维码无效或设备已移除")
	}
	return nil
}

func fieldQRRequired(c *gin.Context) bool {
	value, ok := c.Get(fieldQRContextKey)
	return ok && value == true
}

type parsedFieldDeviceQR struct{ operatorID, deviceID string }

func parseFieldDeviceQR(raw string) (parsedFieldDeviceQR, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "frame") || !strings.EqualFold(u.Host, "device") {
		return parsedFieldDeviceQR{}, fmt.Errorf("invalid device qr")
	}
	q := u.Query()
	operatorID, deviceID := strings.TrimSpace(q.Get("operator_id")), strings.TrimSpace(q.Get("device_id"))
	if operatorID == "" || deviceID == "" {
		return parsedFieldDeviceQR{}, fmt.Errorf("missing qr ids")
	}
	return parsedFieldDeviceQR{operatorID: operatorID, deviceID: deviceID}, nil
}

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

func GetStationFieldQRImage(c *gin.Context) {
	var station models.Station
	query := database.DB.Where("id = ? AND deleted_at IS NULL", c.Param("id"))
	if tenantID := resolveQRTargetTenant(c); tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "设备不存在"})
		return
	}
	payload := deviceQR(station.TenantID, station.ID)
	data, err := qrcode.Encode(payload, qrcode.Medium, 360)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "二维码生成失败"})
		return
	}
	c.Data(http.StatusOK, "image/png", data)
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
