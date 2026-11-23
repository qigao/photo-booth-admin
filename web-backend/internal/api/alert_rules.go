package api

import (
	"math"
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func alertRuleQuery(c *gin.Context) *gorm.DB {
	query := database.DB.WithContext(c.Request.Context()).Model(&models.AlertRule{})
	if tenantID := strings.TrimSpace(c.Query("tenant_id")); tenantID != "" {
		query = query.Where("alert_rules.tenant_id = ?", tenantID)
	}
	return query
}

func ListAlertRules(c *gin.Context) {
	type row struct {
		models.AlertRule
		TenantName string `json:"tenant_name,omitempty"`
	}
	page, size := boundedPageQuery(c, 20, 100)
	if page > math.MaxInt/size {
		c.JSON(http.StatusBadRequest, gin.H{"error": "告警规则页码超出范围"})
		return
	}
	query := alertRuleQuery(c)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取告警规则失败"})
		return
	}
	items := make([]row, 0)
	if err := query.Select("alert_rules.*, COALESCE(tenants.name, '') AS tenant_name").
		Joins("LEFT JOIN tenants ON tenants.id = alert_rules.tenant_id AND tenants.deleted_at IS NULL").
		Order("alert_rules.created_at DESC, alert_rules.id DESC").Offset((page - 1) * size).Limit(size).Find(&items).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取告警规则失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": page, "page_size": size})
}

type alertRuleInput struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Enabled *bool  `json:"enabled"`
	Version *int   `json:"version" binding:"omitempty,gte=1"`
}

func readAlertRuleInput(c *gin.Context) (alertRuleInput, bool) {
	var input alertRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "告警规则格式无效"})
		return input, false
	}
	input.Name, input.Content = strings.TrimSpace(input.Name), strings.TrimSpace(input.Content)
	if input.Name == "" || len(input.Name) > 120 || input.Content == "" || len(input.Content) > 32768 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "规则名称或内容长度无效"})
		return input, false
	}
	return input, true
}

func SaveAlertRule(c *gin.Context) {
	input, ok := readAlertRuleInput(c)
	if !ok {
		return
	}
	rule := models.AlertRule{TenantID: strings.TrimSpace(c.Query("tenant_id")), Name: input.Name,
		Content: input.Content, Enabled: input.Enabled == nil || *input.Enabled, UpdatedBy: c.GetString("user_id")}
	if err := database.DB.WithContext(c.Request.Context()).Create(&rule).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建告警规则失败"})
		return
	}
	c.JSON(http.StatusCreated, rule)
}

func UpdateAlertRule(c *gin.Context) {
	input, ok := readAlertRuleInput(c)
	if !ok {
		return
	}
	updates := map[string]interface{}{
		"name": input.Name, "content": input.Content, "updated_by": c.GetString("user_id"),
		"version": gorm.Expr("version + 1"),
	}
	if input.Enabled != nil {
		updates["enabled"] = *input.Enabled
	}
	var rule models.AlertRule
	query := alertRuleQuery(c).Model(&rule).Where("id = ?", c.Param("id"))
	if input.Version != nil {
		query = query.Where("version = ?", *input.Version)
	}
	result := query.Clauses(clause.Returning{}).Updates(updates)
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新告警规则失败"})
		return
	}
	if result.RowsAffected == 0 {
		if input.Version != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "告警规则已变更，请刷新后重新编辑"})
		} else {
			c.JSON(http.StatusNotFound, gin.H{"error": "告警规则不存在"})
		}
		return
	}
	c.JSON(http.StatusOK, rule)
}

func DeleteAlertRule(c *gin.Context) {
	result := alertRuleQuery(c).Where("id = ?", c.Param("id")).Delete(&models.AlertRule{})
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
