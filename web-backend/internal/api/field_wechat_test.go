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
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func TestFieldWechatLoginBindsExistingStaffAccount(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:field-wechat-binding?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.OpenIDAccount{}))
	tenant := models.Tenant{ID: "field-tenant", Name: "Field", Slug: "field"}
	require.NoError(t, db.Create(&tenant).Error)
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	require.NoError(t, err)
	password := string(hash)
	require.NoError(t, db.Create(&models.User{ID: "field-user", Email: "worker@my-photo.xyz", TenantID: tenant.ID, Role: "printer_store", PasswordHash: &password}).Error)
	previous := database.DB
	database.DB = db
	defer func() { database.DB = previous }()
	handler := NewFieldWechatHandler(fakeCustomerAuthenticator{})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/v1/tenant/field/wechat-login", handler.Login)
	request := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		r.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/tenant/field/wechat-login", jsonBody(body)))
		return response
	}
	require.Equal(t, http.StatusConflict, request(`{"code":"wx-1"}`).Code)
	bound := request(`{"code":"wx-1","username":"worker","password":"secret","operator_slug":"field"}`)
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
