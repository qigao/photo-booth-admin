package api

import (
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
)

func alertRuleTenantID(c *gin.Context) string {
	if c.GetString("user_role") == "super_admin" {
		return strings.TrimSpace(c.Query("tenant_id"))
	}
	return strings.TrimSpace(GetTenantID(c))
}

func ListAlertRules(c *gin.Context) {
	tenantID := alertRuleTenantID(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择运营商"})
		return
	}
	var items []models.AlertRule
	if err := database.DB.Where("tenant_id = ?", tenantID).Order("created_at ASC").Find(&items).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取告警规则失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items), "tenant_id": tenantID})
}

type alertRuleInput struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Enabled *bool  `json:"enabled"`
}

func SaveAlertRule(c *gin.Context) {
	tenantID := alertRuleTenantID(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择运营商"})
		return
	}
	var input alertRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "告警规则格式无效"})
		return
	}
	input.Name, input.Content = strings.TrimSpace(input.Name), strings.TrimSpace(input.Content)
	if input.Name == "" || len(input.Name) > 120 || input.Content == "" || len(input.Content) > 32768 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "规则名称或内容长度无效"})
		return
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	rule := models.AlertRule{TenantID: tenantID, Name: input.Name, Content: input.Content, Enabled: enabled, UpdatedBy: c.GetString("user_id")}
	if err := database.DB.Create(&rule).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建告警规则失败"})
		return
	}
	c.JSON(http.StatusCreated, rule)
}

func UpdateAlertRule(c *gin.Context) {
	tenantID := alertRuleTenantID(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择运营商"})
		return
	}
	var input alertRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "告警规则格式无效"})
		return
	}
	input.Name, input.Content = strings.TrimSpace(input.Name), strings.TrimSpace(input.Content)
	if input.Name == "" || len(input.Name) > 120 || input.Content == "" || len(input.Content) > 32768 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "规则名称或内容长度无效"})
		return
	}
	var rule models.AlertRule
	if err := database.DB.Where("id = ? AND tenant_id = ?", c.Param("id"), tenantID).First(&rule).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "告警规则不存在"})
		return
	}
	rule.Name, rule.Content, rule.UpdatedBy = input.Name, input.Content, c.GetString("user_id")
	rule.Version++
	if input.Enabled != nil {
		rule.Enabled = *input.Enabled
	}
	if err := database.DB.Save(&rule).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新告警规则失败"})
		return
	}
	c.JSON(http.StatusOK, rule)
}

func DeleteAlertRule(c *gin.Context) {
	tenantID := alertRuleTenantID(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择运营商"})
		return
	}
	result := database.DB.Where("id = ? AND tenant_id = ?", c.Param("id"), tenantID).Delete(&models.AlertRule{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除告警规则失败"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "告警规则不存在"})
		return
	}
	c.Status(http.StatusNoContent)
}
