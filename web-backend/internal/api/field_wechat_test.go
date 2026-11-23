package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestFieldWechatLoginBindsExistingStaffAccount(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:field-wechat-binding?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.OpenIDAccount{}, &models.FieldWechatBindingRequest{}))
	tenant := models.Tenant{ID: "field-tenant", Name: "Field", Slug: "field"}
	require.NoError(t, db.Create(&tenant).Error)
	require.NoError(t, db.Create(&models.User{ID: "field-user", Email: "worker@my-photo.xyz", TenantID: tenant.ID, Role: "printer_store"}).Error)
	previous := database.DB
	database.DB = db
	defer func() { database.DB = previous }()
	handler := NewFieldWechatHandler(fakeCustomerAuthenticator{})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/v1/tenant/field/wechat-login", handler.Login)
	r.POST("/api/v1/tenant/field/wechat-bindings/:id/approve", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "super_admin")
		handler.Approve(c)
	})
	request := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		r.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/tenant/field/wechat-login", jsonBody(body)))
		return response
	}
	pending := request(`{"code":"wx-1"}`)
	require.Equal(t, http.StatusAccepted, pending.Code)
	var pendingPayload map[string]any
	require.NoError(t, json.Unmarshal(pending.Body.Bytes(), &pendingPayload))
	requestID, ok := pendingPayload["request_id"].(string)
	require.True(t, ok)
	approve := httptest.NewRecorder()
	r.ServeHTTP(approve, httptest.NewRequest(http.MethodPost, "/api/v1/tenant/field/wechat-bindings/"+requestID+"/approve", jsonBody(`{"user_id":"field-user"}`)))
	require.Equal(t, http.StatusOK, approve.Code)
	bound := request(`{"code":"wx-1"}`)
	require.Equal(t, http.StatusOK, bound.Code)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(bound.Body.Bytes(), &payload))
	require.NotEmpty(t, payload["token"])
	require.Equal(t, true, payload["wechat_bound"])
	login := request(`{"code":"wx-1"}`)
	require.Equal(t, http.StatusOK, login.Code)
	var count int64
	require.NoError(t, db.Model(&models.OpenIDAccount{}).Where("subject = ?", "subject-wx-1").Count(&count).Error)
	require.Equal(t, int64(1), count)
}

type fakeFieldAlipayAuthenticator struct{ fakeCustomerAuthenticator }

func (fakeFieldAlipayAuthenticator) Configured(provider string) bool { return provider == "alipay" }

func TestFieldAlipayLoginRequiresApprovedStaffBinding(t *testing.T) {
	setupStationRuntimeTestDB(t)
	require.NoError(t, database.DB.AutoMigrate(&models.OpenIDAccount{}, &models.FieldWechatBindingRequest{}))
	require.NoError(t, database.DB.Create(&models.User{ID: "alipay-staff", Email: "operator@example.test", TenantID: "tenant-a", Role: "operations"}).Error)
	handler := NewFieldWechatHandler(fakeFieldAlipayAuthenticator{})
	router := gin.New()
	router.POST("/login", handler.AlipayLogin)
	router.POST("/approve/:id", func(c *gin.Context) {
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		c.Set("user_id", "admin-a")
		handler.Approve(c)
	})
	request := func(path, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, jsonBody(body)))
		return response
	}
	first := request("/login", `{"code":"alipay-code"}`)
	require.Equal(t, http.StatusAccepted, first.Code, first.Body.String())
	var pending models.FieldWechatBindingRequest
	require.NoError(t, database.DB.Where("issuer = ? AND status = ?", "alipay", models.FieldWechatBindingPending).First(&pending).Error)
	require.Equal(t, http.StatusOK, request("/approve/"+pending.ID, `{"user_id":"alipay-staff"}`).Code)
	bound := request("/login", `{"code":"alipay-code"}`)
	require.Equal(t, http.StatusOK, bound.Code, bound.Body.String())
	var result map[string]interface{}
	require.NoError(t, json.Unmarshal(bound.Body.Bytes(), &result))
	require.NotEmpty(t, result["token"])
}

func TestFieldWechatOperatorQRCreatesPasswordlessOperationsAccount(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:field-wechat-camera-qr?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.OpenIDAccount{}, &models.FieldWechatBindingRequest{}))
	tenant := models.Tenant{ID: "camera-tenant", Name: "Camera", Slug: "camera"}
	require.NoError(t, db.Create(&tenant).Error)
	previous := database.DB
	database.DB = db
	defer func() { database.DB = previous }()
	handler := NewFieldWechatHandler(fakeCustomerAuthenticator{})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/v1/tenant/field/wechat-bind", handler.BindWithOperatorQR)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/tenant/field/wechat-bind", jsonBody(`{"code":"wx-camera","qr":"frame://operator?operator_id=camera-tenant"}`)))
	require.Equal(t, http.StatusOK, response.Code)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
	require.NotEmpty(t, payload["token"])
	userPayload := payload["user"].(map[string]any)
	require.Equal(t, "operations", userPayload["role"])
	var user models.User
	require.NoError(t, db.Where("tenant_id = ? AND role = ?", tenant.ID, "operations").First(&user).Error)
	require.Nil(t, user.PasswordHash)
	var binding models.OpenIDAccount
	require.NoError(t, db.Where("user_id = ?", user.ID).First(&binding).Error)
	require.Equal(t, "subject-wx-camera", binding.Subject)
}
