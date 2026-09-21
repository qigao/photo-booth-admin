package api

import (
	"encoding/json"
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeviceModelCatalog(t *testing.T) {
	previous := database.ConfigDB
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	database.ConfigDB = db
	t.Cleanup(func() { database.ConfigDB = previous; sqlDB, _ := db.DB(); _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user_role", c.GetHeader("X-Role")); c.Next() })
	r.GET("/models", ListDeviceModels)
	r.PUT("/models/:code", SaveDeviceModel)
	request := func(method, path, role, payload string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Role", role)
		r.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 403, request("GET", "/models", "user", "").Code)
	require.Equal(t, 403, request("PUT", "/models/mini", "admin", `{"code":"mini","name":"Mini","enabled":false}`).Code)
	require.Equal(t, 400, request("PUT", "/models/mini", "super_admin", `{"code":"pro","name":"Mini","enabled":true}`).Code)
	require.Equal(t, 200, request("PUT", "/models/mini", "super_admin", `{"code":"mini","name":"小型机","description":"compact","enabled":false}`).Code)
	require.Equal(t, 200, request("PUT", "/models/new", "super_admin", `{"code":"new","name":"新机型","enabled":true}`).Code)
	response := request("GET", "/models", "admin", "")
	require.Equal(t, 200, response.Code)
	var result struct {
		Items []deviceModelDefinition `json:"items"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.Len(t, result.Items, 4)
	require.Equal(t, "小型机", result.Items[1].Name)
	require.False(t, result.Items[1].Enabled)
	require.NoError(t, db.Create(&models.SystemConfig{Key: deviceModelPrefix + "broken", Value: "invalid"}).Error)
	require.Equal(t, 500, request("GET", "/models", "admin", "").Code)
}
