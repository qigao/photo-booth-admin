package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/api"
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitializeApplicationDataDoesNotSynchronizeExternalPrincipals(t *testing.T) {
	previousDB := database.DB
	previousConfigDB := database.ConfigDB
	t.Cleanup(func() {
		if database.DB != nil {
			if sqlDB, err := database.DB.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}
		database.DB = previousDB
		database.ConfigDB = previousConfigDB
	})

	db, err := database.NewTestConnection()
	require.NoError(t, err)
	database.DB, database.ConfigDB = db, db
	require.NoError(t, database.Migrate())

	tenant := models.Tenant{ID: "tenant-a", Name: "Tenant A", Slug: "tenant-a", RegionID: "beijing", GroupID: "great-wall"}
	require.NoError(t, database.DB.Create(&tenant).Error)
	require.NoError(t, database.DB.Create(&models.Station{ID: "station-a", Name: "station-a", TenantID: tenant.ID}).Error)
	principal := models.MQTTPrincipal{
		ID: "mqtt-station-a", TenantID: tenant.ID, OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-a", Username: "station-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncPending,
	}
	require.NoError(t, database.DB.Create(&principal).Error)
	t.Setenv("FLOWIE_CONTROL_URL", "")
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "true")
	require.NoError(t, initializeApplicationData())

	var stored models.MQTTPrincipal
	require.NoError(t, database.DB.First(&stored, "id = ?", principal.ID).Error)
	assert.Equal(t, models.MQTTPrincipalSyncPending, stored.SyncStatus)
	assert.Nil(t, stored.LastSyncError)
}

func TestCorsAllowOriginsFromEnv(t *testing.T) {
	t.Setenv("CORS_ALLOW_ORIGINS", "")
	t.Setenv("WEBAUTHN_ORIGIN", "https://admin.my-photo.xyz")
	t.Setenv("PUBLIC_BASE_DOMAIN", "my-photo.xyz")
	t.Setenv("NGINX_ADMIN_SERVER_NAME", "admin.my-photo.xyz")

	origins := corsAllowOriginsFromEnv()

	assert.Contains(t, origins, "https://my-photo.xyz")
	assert.Contains(t, origins, "http://my-photo.xyz")
	assert.Contains(t, origins, "https://admin.my-photo.xyz")
	assert.Contains(t, origins, "http://admin.my-photo.xyz")
	assert.Contains(t, origins, "https://api.my-photo.xyz")
	assert.Contains(t, origins, "http://api.my-photo.xyz")
	assert.Contains(t, origins, "https://msg.my-photo.xyz")
	assert.Contains(t, origins, "https://s3.my-photo.xyz")
}

func TestCorsAllowOriginsFromEnvExpandsLoopbackAliases(t *testing.T) {
	t.Setenv("CORS_ALLOW_ORIGINS", "")
	t.Setenv("WEBAUTHN_ORIGIN", "http://localhost:5173")
	t.Setenv("PUBLIC_BASE_DOMAIN", "")
	t.Setenv("NGINX_ADMIN_SERVER_NAME", "")
	t.Setenv("NGINX_API_SERVER_NAME", "")
	t.Setenv("NGINX_MSG_SERVER_NAME", "")
	t.Setenv("NGINX_S3_SERVER_NAME", "")

	origins := corsAllowOriginsFromEnv()

	assert.ElementsMatch(t, []string{
		"http://localhost:5173",
		"http://127.0.0.1:5173",
		"http://[::1]:5173",
	}, origins)
}

func TestCorsAllowOriginsUsesExplicitList(t *testing.T) {
	t.Setenv("CORS_ALLOW_ORIGINS", "https://admin.example.com, https://mini.example.com")
	t.Setenv("WEBAUTHN_ORIGIN", "https://ignored.example.com")
	t.Setenv("PUBLIC_BASE_DOMAIN", "ignored.example.com")

	assert.Equal(t, []string{"https://admin.example.com", "https://mini.example.com"}, corsAllowOriginsFromEnv())
}

func TestCorsAllowOriginsHasSafeLocalDefault(t *testing.T) {
	t.Setenv("CORS_ALLOW_ORIGINS", "")
	t.Setenv("WEBAUTHN_ORIGIN", "")
	t.Setenv("PUBLIC_BASE_DOMAIN", "")
	t.Setenv("NGINX_ADMIN_SERVER_NAME", "")
	t.Setenv("NGINX_API_SERVER_NAME", "")
	t.Setenv("NGINX_MSG_SERVER_NAME", "")

	assert.ElementsMatch(t, []string{"http://localhost:4173", "http://127.0.0.1:4173"}, corsAllowOriginsFromEnv())
}

func setupRouteMatrixRouter(t *testing.T) *gin.Engine {
	t.Helper()
	t.Setenv("JWT_SECRET", "route-matrix-secret")
	gin.SetMode(gin.TestMode)

	ok := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}

	r := gin.New()
	apiGroup := r.Group("/api")

	auth := apiGroup.Group("/auth")
	auth.POST("/register", ok)
	auth.POST("/login", ok)
	auth.POST("/payment-access", ok)
	auth.GET("/analytics", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	auth.GET("/dealer-overview", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant", "super_admin"), ok)
	auth.GET("/users", api.AuthMiddleware(), api.AdminMiddleware(), ok)
	auth.POST("/users", api.AuthMiddleware(), api.AdminMiddleware(), ok)
	auth.PATCH("/users/:id", api.AuthMiddleware(), api.AdminMiddleware(), ok)
	auth.DELETE("/users/:id", api.AuthMiddleware(), api.AdminMiddleware(), ok)
	auth.POST("/users/:id/sync-principals", api.AuthMiddleware(), api.AdminMiddleware(), ok)
	auth.DELETE("/users/:id/principals", api.AuthMiddleware(), api.AdminMiddleware(), ok)
	auth.PATCH("/users/:id/role", api.AuthMiddleware(), api.AdminMiddleware(), ok)
	auth.POST("/logout", api.AuthMiddleware(), ok)
	auth.GET("/me", api.AuthMiddleware(), ok)
	auth.GET("/mqtt-credentials", api.AuthMiddleware(), ok)
	auth.PATCH("/profile", api.AuthMiddleware(), ok)
	auth.PATCH("/password", api.AuthMiddleware(), ok)
	auth.GET("/all-users", api.AuthMiddleware(), api.SuperAdminMiddleware(), ok)
	oidc := auth.Group("/oidc")
	oidc.GET("/login", ok)
	oidc.GET("/callback", ok)
	oidc.GET("/settings", api.AuthMiddleware(), api.SuperAdminMiddleware(), ok)
	oidc.PATCH("/settings", api.AuthMiddleware(), api.SuperAdminMiddleware(), ok)

	billing := apiGroup.Group("/billing")
	billing.GET("/tenant", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)

	tenant := apiGroup.Group("/tenant")
	tenant.GET("/info/:slug", ok)
	tenant.GET("/gallery/:slug", ok)
	tenant.POST("/gallery/:slug/delivery-address", ok)
	tenant.POST("/gallery/:slug/cancel-payment/:id", ok)
	admin := tenant.Group("")
	admin.Use(api.AuthMiddleware(), api.AdminMiddleware())
	admin.GET("/settings", ok)
	admin.PUT("/settings", ok)
	admin.GET("/stations", ok)
	admin.GET("/stations/:id/mqtt-credentials", ok)
	admin.GET("/stations/:id/print-settings", ok)
	admin.POST("/stations", ok)
	admin.PUT("/stations/:id", ok)
	admin.PUT("/stations/:id/print-settings", ok)
	admin.DELETE("/stations/:id", ok)
	admin.POST("/stations/:id/command", ok)
	admin.POST("/stations/commands/broadcast", ok)
	super := tenant.Group("/distributors")
	super.Use(api.AuthMiddleware(), api.SuperAdminMiddleware())
	super.GET("", ok)
	super.POST("", ok)
	super.PUT("/:id", ok)
	super.PUT("/:id/features", ok)
	super.DELETE("/:id", ok)

	r.GET("/api/media/*key", api.AuthMiddleware(), api.RoleMiddleware("user", "admin"), ok)
	r.GET("/s/:token", ok)

	images := apiGroup.Group("/images")
	images.Use(api.AuthMiddleware())
	images.GET("", api.RoleMiddleware("user", "admin"), ok)
	images.POST("/upload", api.RoleMiddleware("admin"), ok)
	images.POST("/batch-delete", api.RoleMiddleware("admin"), ok)
	images.GET("/:id", api.RoleMiddleware("user", "admin"), ok)
	images.PUT("/:id", api.RoleMiddleware("admin"), ok)
	images.DELETE("/:id", api.RoleMiddleware("admin"), ok)
	images.POST("/:id/restore", api.RoleMiddleware("admin"), ok)
	images.POST("/:id/process", api.RoleMiddleware("admin"), ok)
	images.POST("/:id/publish", api.RoleMiddleware("admin"), ok)
	images.GET("/trash", api.RoleMiddleware("admin"), ok)

	storageUploads := apiGroup.Group("/storage/uploads")
	storageUploads.Use(api.AuthMiddleware())
	storageUploads.POST("", api.RoleMiddleware("admin", "network_node"), ok)
	storageUploads.POST("/register", api.RoleMiddleware("admin", "network_node"), ok)
	storageUploads.POST("/:id/complete", api.RoleMiddleware("admin", "network_node"), ok)

	shareLinks := apiGroup.Group("/share-links")
	shareLinks.Use(api.AuthMiddleware())
	shareLinks.POST("", api.RoleMiddleware("user", "admin"), ok)
	shareLinks.DELETE("/:id", api.RoleMiddleware("user", "admin"), ok)

	tags := apiGroup.Group("/tags")
	tags.Use(api.AuthMiddleware())
	tags.GET("", api.RoleMiddleware("user", "admin"), ok)
	tags.POST("", api.RoleMiddleware("admin"), ok)

	albums := apiGroup.Group("/albums")
	albums.Use(api.AuthMiddleware())
	albums.GET("", api.RoleMiddleware("user", "admin"), ok)
	albums.POST("", api.RoleMiddleware("admin"), ok)
	albums.GET("/:id", api.RoleMiddleware("user", "admin"), ok)
	albums.PUT("/:id", api.RoleMiddleware("admin"), ok)
	albums.DELETE("/:id", api.RoleMiddleware("admin"), ok)
	albums.POST("/:id/images", api.RoleMiddleware("admin"), ok)
	albums.POST("/:id/batch-add", api.RoleMiddleware("admin"), ok)
	albums.DELETE("/:id/images/:imageId", api.RoleMiddleware("admin"), ok)
	albums.POST("/:id/publish", api.RoleMiddleware("admin"), ok)
	apiGroup.GET("/smart-albums", api.AuthMiddleware(), api.RoleMiddleware("user", "admin"), ok)

	mediaPackages := apiGroup.Group("/media-packages")
	mediaPackages.GET("/:id/download", ok)
	mediaPackages.Use(api.AuthMiddleware())
	mediaPackages.GET("", api.RoleMiddleware("admin"), ok)
	mediaPackages.GET("/dispatches", api.RoleMiddleware("admin"), ok)
	mediaPackages.GET("/:id/preview", api.RoleMiddleware("admin"), ok)
	mediaPackages.POST("", api.RoleMiddleware("admin", "network_node"), ok)
	mediaPackages.GET("/:id", api.RoleMiddleware("admin"), ok)
	mediaPackages.PUT("/:id", api.RoleMiddleware("admin"), ok)
	mediaPackages.DELETE("/:id", api.RoleMiddleware("admin"), ok)
	mediaPackages.POST("/:id/publish", api.RoleMiddleware("admin"), ok)

	printerPublic := apiGroup.Group("/printer")
	printerPublic.GET("/jobs/:id/download", ok)

	config := apiGroup.Group("/config")
	config.GET("", api.AuthMiddleware(), ok)
	config.POST("", api.AuthMiddleware(), api.AdminMiddleware(), ok)
	config.GET("/provider", api.AuthMiddleware(), api.SuperAdminMiddleware(), ok)
	config.POST("/provider", api.AuthMiddleware(), api.SuperAdminMiddleware(), ok)
	config.POST("/provider/test", api.AuthMiddleware(), api.SuperAdminMiddleware(), ok)

	security := apiGroup.Group("/security")
	security.Use(api.AuthMiddleware(), api.SuperAdminMiddleware())
	security.GET("/audit", ok)

	mqttTraces := apiGroup.Group("/mqtt/traces")
	mqttTraces.Use(api.AuthMiddleware(), api.TenantAdminMiddleware())
	mqttTraces.GET("", ok)

	orders := apiGroup.Group("/orders")
	orders.Use(api.AuthMiddleware())
	orders.GET("", api.RoleMiddleware("user", "admin", "printer_store"), ok)
	orders.GET("/stores", api.RoleMiddleware("user", "admin", "accountant"), ok)
	orders.PUT("/:id/status", api.RoleMiddleware("admin", "printer_store"), ok)

	printer := apiGroup.Group("/printer")
	printer.Use(api.AuthMiddleware())
	printer.GET("/devices", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.POST("/devices", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.PUT("/devices/:id", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.DELETE("/devices/:id", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.POST("/devices/:id/heartbeat", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.GET("/jobs", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.POST("/jobs/claim", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.PUT("/jobs/:id/status", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.POST("/jobs/:id/release", api.RoleMiddleware("admin", "printer_store"), ok)
	printer.PUT("/jobs/:id/device", api.RoleMiddleware("admin", "printer_store"), ok)

	payments := apiGroup.Group("/payments")
	payments.POST("/auth-login-sessions/:id/start", ok)
	payments.GET("/auth-login-sessions/:id/status", ok)
	payments.GET("/:id/status", api.AuthMiddleware(), ok)
	payments.GET("/auth-login-url", api.AuthMiddleware(), api.RoleMiddleware("admin", "printer_store"), ok)
	payments.GET("/webhook/wechat", ok)
	payments.HEAD("/webhook/wechat", ok)
	payments.POST("/webhook/wechat", ok)
	payments.GET("/webhook/alipay", ok)
	payments.HEAD("/webhook/alipay", ok)
	payments.POST("/webhook/alipay", ok)
	payments.GET("/webhook/paypal", ok)
	payments.HEAD("/webhook/paypal", ok)
	payments.POST("/webhook/paypal", ok)
	payments.POST("/:id/paypal/capture", ok)
	payments.POST("/:id/simulate-success", api.AuthMiddleware(), api.RoleMiddleware("user", "admin", "printer_store"), ok)
	payments.POST("/:id/close", api.AuthMiddleware(), api.RoleMiddleware("user", "admin"), ok)
	payments.POST("/:id/refund", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/:id/refund-status", api.AuthMiddleware(), ok)
	payments.POST("/:id/refund-requests", api.AuthMiddleware(), api.RoleMiddleware("user", "admin"), ok)
	payments.POST("/:id/reconcile", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/refund-requests", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.POST("/refund-requests/:id/review", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.POST("/refund-requests/:id/compensate", api.AuthMiddleware(), api.RoleMiddleware("admin", "super_admin"), ok)
	payments.GET("/bills/download-url", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.POST("/payouts", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/payouts/status", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.POST("/:id/split", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/:id/split-status", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.POST("/:id/split-return", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/:id/split-return-status", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.POST("/:id/split-unfreeze", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/:id/split-unsplit-amount", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.GET("/split-history", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/partners", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.GET("/partners/relations", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.GET("/partners/rate", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.POST("/partners/register", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.POST("/partners/unregister", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/configs", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.PATCH("/configs", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)
	payments.GET("/history", api.AuthMiddleware(), ok)
	payments.GET("/history/tenant", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), ok)
	payments.GET("/operations/tenant", api.AuthMiddleware(), api.RoleMiddleware("admin"), ok)

	return r
}

func TestVersionedAPIAliasReachesLegacyRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/ping", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	r.GET("/api/tenant/ping", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true, "scope": "operator"}) })
	installVersionedAPIAlias(r)

	for _, path := range []string{"/api/ping", "/api/v1/ping", "/api/v1/tenant/ping", "/api/v1/operator/ping"} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			response := httptest.NewRecorder()
			r.ServeHTTP(response, request)
			assert.Equal(t, http.StatusOK, response.Code)
			if strings.Contains(path, "/tenant/") || strings.Contains(path, "/operator/") {
				assert.JSONEq(t, `{"ok":true,"scope":"operator"}`, response.Body.String())
			} else {
				assert.JSONEq(t, `{"ok":true}`, response.Body.String())
			}
		})
	}
}

func TestVersionedAPIAliasMapsOperatorScopeToCompatibilityHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/scope", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"tenant_id": c.Query("tenant_id")})
	})
	r.POST("/api/scope", func(c *gin.Context) {
		var payload map[string]any
		require.NoError(t, c.ShouldBindJSON(&payload))
		c.JSON(http.StatusOK, payload)
	})
	installVersionedAPIAlias(r)

	queryRequest := httptest.NewRequest(http.MethodGet, "/api/v1/scope?operator_id=operator-a", nil)
	queryResponse := httptest.NewRecorder()
	r.ServeHTTP(queryResponse, queryRequest)
	assert.Equal(t, http.StatusOK, queryResponse.Code)
	assert.JSONEq(t, `{"tenant_id":"operator-a"}`, queryResponse.Body.String())

	bodyRequest := httptest.NewRequest(http.MethodPost, "/api/v1/scope", strings.NewReader(`{"operator_id":"operator-a","location_id":"location-a"}`))
	bodyRequest.Header.Set("Content-Type", "application/json")
	bodyResponse := httptest.NewRecorder()
	r.ServeHTTP(bodyResponse, bodyRequest)
	assert.Equal(t, http.StatusOK, bodyResponse.Code)
	assert.JSONEq(t, `{"operator_id":"operator-a","tenant_id":"operator-a","location_id":"location-a"}`, bodyResponse.Body.String())
}

func TestVersionedAPIAliasDoesNotContinueAfterLegacyMiddlewareAborts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/auth/me", middleware.AuthMiddleware(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"unexpected": true})
	})
	installVersionedAPIAlias(r)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)

	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.JSONEq(t, `{"error":"Authorization header or auth cookie required"}`, response.Body.String())
}

func TestReadinessStatusRequiresDatabaseAndStorage(t *testing.T) {
	for _, tc := range []struct {
		name       string
		database   bool
		storage    bool
		wantStatus int
		wantValue  string
	}{
		{name: "ready", database: true, storage: true, wantStatus: http.StatusOK, wantValue: "ready"},
		{name: "database unavailable", database: false, storage: true, wantStatus: http.StatusServiceUnavailable, wantValue: "not_ready"},
		{name: "storage unavailable", database: true, storage: false, wantStatus: http.StatusServiceUnavailable, wantValue: "not_ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := readinessStatus(tc.database, tc.storage)
			assert.Equal(t, tc.wantStatus, status)
			assert.Equal(t, tc.wantValue, body["status"])
			assert.NotContains(t, body, "MQTT_PASSWORD")
		})
	}
}

func TestReadinessStatusReportsIndependentInfrastructureChecks(t *testing.T) {
	status, body := readinessStatus(true, false)
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "ready", body["checks"].(gin.H)["database"].(map[string]string)["status"])
	assert.Equal(t, "unavailable", body["checks"].(gin.H)["storage"].(map[string]string)["status"])
	assert.NotContains(t, body["checks"], "flowie_management")
	assert.NotContains(t, body["checks"], "mqtt")
	assert.NotContains(t, body["checks"], "payment")
}

func TestBusinessRouterRetiresDeviceManagement(t *testing.T) {
	router := newBusinessRouter(nil)
	routes := make(map[string]bool)
	for _, route := range router.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	for _, key := range []string{
		"GET /api/auth/analytics", "GET /api/auth/dealer-overview", "GET /api/tenant/distributors",
		"POST /api/tenant/distributors", "GET /api/orders", "GET /api/payments/history/tenant", "GET /ready",
	} {
		assert.True(t, routes[key], key)
	}
	for _, example := range []struct{ method, path string }{
		{"POST", "/api/tenant/stations"},
		{"GET", "/api/v1/operator/stations"},
		{"POST", "/api/v1/operator/stations/kiosk/command"},
		{"POST", "/api/v1/operator/field/stations/kiosk/maintenance"},
		{"GET", "/api/v1/operator/software-uploads"},
		{"POST", "/api/v1/operator/configuration/drafts/test/publish"},
		{"POST", "/api/v1/mqtt/service-account/sync"},
		{"PATCH", "/api/v1/operator/operations/alerts/alert/silence"},
		{"POST", "/api/v1/printer/devices"},
		{"GET", "/api/ws"},
		{"PUT", "/api/orders/order-a/status"},
		{"POST", "/api/printer/jobs/claim"},
		{"POST", "/api/payments/webhook/wechat"},
		{"POST", "/api/payments/payment-a/refund"},
		{"GET", "/api/payments/payment-a/status"},
		{"POST", "/api/customer/printers/token/print"},
		{"GET", "/api/tenant/field/artifacts/access"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(example.method, example.path, nil))
		assert.Equal(t, http.StatusNotFound, w.Code, example.path)
	}
}

func bearerTokenForRole(t *testing.T, role string) string {
	t.Helper()

	token, err := middleware.GenerateToken(role+"-user", role+"@example.com", "tenant-a", role)
	require.NoError(t, err)

	return "Bearer " + token
}

func TestCriticalRoutesRequireAuthentication(t *testing.T) {
	r := setupRouteMatrixRouter(t)

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{name: "auth all users", method: http.MethodGet, path: "/api/auth/all-users"},
		{name: "auth analytics", method: http.MethodGet, path: "/api/auth/analytics"},
		{name: "auth dealer overview", method: http.MethodGet, path: "/api/auth/dealer-overview"},
		{name: "auth users list", method: http.MethodGet, path: "/api/auth/users"},
		{name: "auth users create", method: http.MethodPost, path: "/api/auth/users"},
		{name: "auth users update", method: http.MethodPatch, path: "/api/auth/users/user-1"},
		{name: "auth users delete", method: http.MethodDelete, path: "/api/auth/users/user-1"},
		{name: "auth users sync principals", method: http.MethodPost, path: "/api/auth/users/user-1/sync-principals"},
		{name: "auth users delete principals", method: http.MethodDelete, path: "/api/auth/users/user-1/principals"},
		{name: "auth users role", method: http.MethodPatch, path: "/api/auth/users/user-1/role"},
		{name: "auth logout", method: http.MethodPost, path: "/api/auth/logout"},
		{name: "auth me", method: http.MethodGet, path: "/api/auth/me"},
		{name: "auth mqtt credentials", method: http.MethodGet, path: "/api/auth/mqtt-credentials"},
		{name: "auth profile", method: http.MethodPatch, path: "/api/auth/profile"},
		{name: "auth password", method: http.MethodPatch, path: "/api/auth/password"},
		{name: "oidc settings", method: http.MethodGet, path: "/api/auth/oidc/settings"},
		{name: "tenant billing", method: http.MethodGet, path: "/api/billing/tenant"},
		{name: "tenant settings get", method: http.MethodGet, path: "/api/tenant/settings"},
		{name: "tenant settings update", method: http.MethodPut, path: "/api/tenant/settings"},
		{name: "tenant stations list", method: http.MethodGet, path: "/api/tenant/stations"},
		{name: "tenant station mqtt credentials", method: http.MethodGet, path: "/api/tenant/stations/st-1/mqtt-credentials"},
		{name: "tenant station print settings get", method: http.MethodGet, path: "/api/tenant/stations/st-1/print-settings"},
		{name: "mqtt traces", method: http.MethodGet, path: "/api/mqtt/traces"},
		{name: "tenant stations create", method: http.MethodPost, path: "/api/tenant/stations"},
		{name: "tenant stations update", method: http.MethodPut, path: "/api/tenant/stations/st-1"},
		{name: "tenant station print settings update", method: http.MethodPut, path: "/api/tenant/stations/st-1/print-settings"},
		{name: "tenant stations delete", method: http.MethodDelete, path: "/api/tenant/stations/st-1"},
		{name: "tenant stations command", method: http.MethodPost, path: "/api/tenant/stations/st-1/command"},
		{name: "tenant stations broadcast", method: http.MethodPost, path: "/api/tenant/stations/commands/broadcast"},
		{name: "tenant distributors list", method: http.MethodGet, path: "/api/tenant/distributors"},
		{name: "tenant distributors create", method: http.MethodPost, path: "/api/tenant/distributors"},
		{name: "tenant distributors update", method: http.MethodPut, path: "/api/tenant/distributors/tenant-a"},
		{name: "tenant distributors features", method: http.MethodPut, path: "/api/tenant/distributors/tenant-a/features"},
		{name: "tenant distributors delete", method: http.MethodDelete, path: "/api/tenant/distributors/tenant-a"},
		{name: "media serve", method: http.MethodGet, path: "/api/media/sample.jpg"},
		{name: "share link create", method: http.MethodPost, path: "/api/share-links"},
		{name: "share link delete", method: http.MethodDelete, path: "/api/share-links/link-1"},
		{name: "images list", method: http.MethodGet, path: "/api/images"},
		{name: "images upload", method: http.MethodPost, path: "/api/images/upload"},
		{name: "images batch delete", method: http.MethodPost, path: "/api/images/batch-delete"},
		{name: "images get", method: http.MethodGet, path: "/api/images/img-1"},
		{name: "images update", method: http.MethodPut, path: "/api/images/img-1"},
		{name: "images delete", method: http.MethodDelete, path: "/api/images/img-1"},
		{name: "images restore", method: http.MethodPost, path: "/api/images/img-1/restore"},
		{name: "images process", method: http.MethodPost, path: "/api/images/img-1/process"},
		{name: "images publish", method: http.MethodPost, path: "/api/images/img-1/publish"},
		{name: "images trash", method: http.MethodGet, path: "/api/images/trash"},
		{name: "storage upload session start", method: http.MethodPost, path: "/api/storage/uploads"},
		{name: "storage upload register", method: http.MethodPost, path: "/api/storage/uploads/register"},
		{name: "storage upload session complete", method: http.MethodPost, path: "/api/storage/uploads/asset-1/complete"},
		{name: "tags list", method: http.MethodGet, path: "/api/tags"},
		{name: "tags create", method: http.MethodPost, path: "/api/tags"},
		{name: "albums list", method: http.MethodGet, path: "/api/albums"},
		{name: "albums create", method: http.MethodPost, path: "/api/albums"},
		{name: "albums get", method: http.MethodGet, path: "/api/albums/alb-1"},
		{name: "albums update", method: http.MethodPut, path: "/api/albums/alb-1"},
		{name: "albums delete", method: http.MethodDelete, path: "/api/albums/alb-1"},
		{name: "albums add image", method: http.MethodPost, path: "/api/albums/alb-1/images"},
		{name: "albums batch add", method: http.MethodPost, path: "/api/albums/alb-1/batch-add"},
		{name: "albums remove image", method: http.MethodDelete, path: "/api/albums/alb-1/images/img-1"},
		{name: "albums publish", method: http.MethodPost, path: "/api/albums/alb-1/publish"},
		{name: "smart albums", method: http.MethodGet, path: "/api/smart-albums"},
		{name: "media packages", method: http.MethodGet, path: "/api/media-packages"},
		{name: "media packages dispatches", method: http.MethodGet, path: "/api/media-packages/dispatches"},
		{name: "media package preview", method: http.MethodGet, path: "/api/media-packages/pkg-1/preview"},
		{name: "media packages create", method: http.MethodPost, path: "/api/media-packages"},
		{name: "media package get", method: http.MethodGet, path: "/api/media-packages/pkg-1"},
		{name: "media package update", method: http.MethodPut, path: "/api/media-packages/pkg-1"},
		{name: "media package delete", method: http.MethodDelete, path: "/api/media-packages/pkg-1"},
		{name: "media package publish", method: http.MethodPost, path: "/api/media-packages/pkg-1/publish"},
		{name: "config get", method: http.MethodGet, path: "/api/config"},
		{name: "config update", method: http.MethodPost, path: "/api/config"},
		{name: "config provider", method: http.MethodGet, path: "/api/config/provider"},
		{name: "config provider test", method: http.MethodPost, path: "/api/config/provider/test"},
		{name: "security audit", method: http.MethodGet, path: "/api/security/audit"},
		{name: "orders list", method: http.MethodGet, path: "/api/orders"},
		{name: "orders stores", method: http.MethodGet, path: "/api/orders/stores"},
		{name: "orders update status", method: http.MethodPut, path: "/api/orders/ord-1/status"},
		{name: "printer devices list", method: http.MethodGet, path: "/api/printer/devices"},
		{name: "printer devices create", method: http.MethodPost, path: "/api/printer/devices"},
		{name: "printer devices update", method: http.MethodPut, path: "/api/printer/devices/dev-1"},
		{name: "printer devices delete", method: http.MethodDelete, path: "/api/printer/devices/dev-1"},
		{name: "printer devices heartbeat", method: http.MethodPost, path: "/api/printer/devices/dev-1/heartbeat"},
		{name: "printer jobs list", method: http.MethodGet, path: "/api/printer/jobs"},
		{name: "printer jobs claim", method: http.MethodPost, path: "/api/printer/jobs/claim"},
		{name: "printer jobs update status", method: http.MethodPut, path: "/api/printer/jobs/job-1/status"},
		{name: "printer jobs release", method: http.MethodPost, path: "/api/printer/jobs/job-1/release"},
		{name: "printer jobs assign device", method: http.MethodPut, path: "/api/printer/jobs/job-1/device"},
		{name: "payment status", method: http.MethodGet, path: "/api/payments/pay-1/status"},
		{name: "payment refund status", method: http.MethodGet, path: "/api/payments/pay-1/refund-status"},
		{name: "payment auth login", method: http.MethodGet, path: "/api/payments/auth-login-url"},
		{name: "payment close", method: http.MethodPost, path: "/api/payments/pay-1/close"},
		{name: "payment direct refund", method: http.MethodPost, path: "/api/payments/pay-1/refund"},
		{name: "payment simulate success", method: http.MethodPost, path: "/api/payments/pay-1/simulate-success"},
		{name: "payment refund request", method: http.MethodPost, path: "/api/payments/pay-1/refund-requests"},
		{name: "payment reconcile", method: http.MethodPost, path: "/api/payments/pay-1/reconcile"},
		{name: "payment refund requests list", method: http.MethodGet, path: "/api/payments/refund-requests"},
		{name: "payment refund request review", method: http.MethodPost, path: "/api/payments/refund-requests/ref-1/review"},
		{name: "payment bill download", method: http.MethodGet, path: "/api/payments/bills/download-url"},
		{name: "payment payouts create", method: http.MethodPost, path: "/api/payments/payouts"},
		{name: "payment payouts status", method: http.MethodGet, path: "/api/payments/payouts/status"},
		{name: "payment split", method: http.MethodPost, path: "/api/payments/pay-1/split"},
		{name: "payment split status", method: http.MethodGet, path: "/api/payments/pay-1/split-status"},
		{name: "payment split return", method: http.MethodPost, path: "/api/payments/pay-1/split-return"},
		{name: "payment split return status", method: http.MethodGet, path: "/api/payments/pay-1/split-return-status"},
		{name: "payment split unfreeze", method: http.MethodPost, path: "/api/payments/pay-1/split-unfreeze"},
		{name: "payment split unsplit amount", method: http.MethodGet, path: "/api/payments/pay-1/split-unsplit-amount"},
		{name: "payment split history", method: http.MethodGet, path: "/api/payments/split-history"},
		{name: "payment partners list", method: http.MethodGet, path: "/api/payments/partners"},
		{name: "payment partner relations", method: http.MethodGet, path: "/api/payments/partners/relations"},
		{name: "payment partner rate", method: http.MethodGet, path: "/api/payments/partners/rate"},
		{name: "payment partner register", method: http.MethodPost, path: "/api/payments/partners/register"},
		{name: "payment partner unregister", method: http.MethodPost, path: "/api/payments/partners/unregister"},
		{name: "payment configs", method: http.MethodGet, path: "/api/payments/configs"},
		{name: "payment config patch", method: http.MethodPatch, path: "/api/payments/configs"},
		{name: "payment history", method: http.MethodGet, path: "/api/payments/history"},
		{name: "payment history tenant", method: http.MethodGet, path: "/api/payments/history/tenant"},
		{name: "payment tenant operations", method: http.MethodGet, path: "/api/payments/operations/tenant"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			w := httptest.NewRecorder()

			r.ServeHTTP(w, req)

			assert.Equal(t, http.StatusUnauthorized, w.Code)
		})
	}
}

func TestPublicSensitiveRoutesStayAccessibleWithoutAuthentication(t *testing.T) {
	r := setupRouteMatrixRouter(t)

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{name: "auth register", method: http.MethodPost, path: "/api/auth/register"},
		{name: "auth login", method: http.MethodPost, path: "/api/auth/login"},
		{name: "auth payment access", method: http.MethodPost, path: "/api/auth/payment-access"},
		{name: "oidc login", method: http.MethodGet, path: "/api/auth/oidc/login"},
		{name: "oidc callback", method: http.MethodGet, path: "/api/auth/oidc/callback"},
		{name: "tenant info", method: http.MethodGet, path: "/api/tenant/info/demo-tenant"},
		{name: "tenant gallery", method: http.MethodGet, path: "/api/tenant/gallery/demo-gallery"},
		{name: "tenant delivery address", method: http.MethodPost, path: "/api/tenant/gallery/demo-gallery/delivery-address"},
		{name: "tenant cancel payment", method: http.MethodPost, path: "/api/tenant/gallery/demo-gallery/cancel-payment/pay-1"},
		{name: "media package download", method: http.MethodGet, path: "/api/media-packages/pkg-1/download"},
		{name: "printer job download", method: http.MethodGet, path: "/api/printer/jobs/job-1/download"},
		{name: "share link resolve", method: http.MethodGet, path: "/s/token-1"},
		{name: "payment auth session start", method: http.MethodPost, path: "/api/payments/auth-login-sessions/pay-1/start"},
		{name: "payment auth session status", method: http.MethodGet, path: "/api/payments/auth-login-sessions/pay-1/status"},
		{name: "wechat webhook probe", method: http.MethodGet, path: "/api/payments/webhook/wechat"},
		{name: "wechat webhook probe head", method: http.MethodHead, path: "/api/payments/webhook/wechat"},
		{name: "wechat webhook", method: http.MethodPost, path: "/api/payments/webhook/wechat"},
		{name: "alipay webhook probe", method: http.MethodGet, path: "/api/payments/webhook/alipay"},
		{name: "alipay webhook probe head", method: http.MethodHead, path: "/api/payments/webhook/alipay"},
		{name: "alipay webhook", method: http.MethodPost, path: "/api/payments/webhook/alipay"},
		{name: "paypal webhook probe", method: http.MethodGet, path: "/api/payments/webhook/paypal"},
		{name: "paypal webhook probe head", method: http.MethodHead, path: "/api/payments/webhook/paypal"},
		{name: "paypal webhook", method: http.MethodPost, path: "/api/payments/webhook/paypal"},
		{name: "paypal capture", method: http.MethodPost, path: "/api/payments/pay-1/paypal/capture"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			w := httptest.NewRecorder()

			r.ServeHTTP(w, req)

			assert.Equal(t, http.StatusOK, w.Code)
		})
	}
}

func TestDeviceOrderAndPaymentCreationRoutesAreAbsent(t *testing.T) {
	r := setupRouteMatrixRouter(t)

	for _, path := range []string{"/api/orders", "/api/payments"} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		w := httptest.NewRecorder()

		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code, path)
	}
}

func TestCriticalRouteRoleMatrix(t *testing.T) {
	r := setupRouteMatrixRouter(t)

	cases := []struct {
		name   string
		method string
		path   string
		role   string
		want   int
	}{
		{name: "all users allows super admin", method: http.MethodGet, path: "/api/auth/all-users", role: "super_admin", want: http.StatusOK},
		{name: "all users rejects admin", method: http.MethodGet, path: "/api/auth/all-users", role: "admin", want: http.StatusForbidden},
		{name: "logout allows user", method: http.MethodPost, path: "/api/auth/logout", role: "user", want: http.StatusOK},
		{name: "auth me allows user", method: http.MethodGet, path: "/api/auth/me", role: "user", want: http.StatusOK},
		{name: "profile allows user", method: http.MethodPatch, path: "/api/auth/profile", role: "user", want: http.StatusOK},
		{name: "password allows printer store", method: http.MethodPatch, path: "/api/auth/password", role: "printer_store", want: http.StatusOK},
		{name: "analytics allows accountant", method: http.MethodGet, path: "/api/auth/analytics", role: "accountant", want: http.StatusOK},
		{name: "analytics allows super admin passthrough", method: http.MethodGet, path: "/api/auth/analytics", role: "super_admin", want: http.StatusOK},
		{name: "analytics rejects printer store", method: http.MethodGet, path: "/api/auth/analytics", role: "printer_store", want: http.StatusForbidden},
		{name: "dealer overview allows admin", method: http.MethodGet, path: "/api/auth/dealer-overview", role: "admin", want: http.StatusOK},
		{name: "dealer overview allows accountant", method: http.MethodGet, path: "/api/auth/dealer-overview", role: "accountant", want: http.StatusOK},
		{name: "dealer overview allows super admin", method: http.MethodGet, path: "/api/auth/dealer-overview", role: "super_admin", want: http.StatusOK},
		{name: "dealer overview rejects printer store", method: http.MethodGet, path: "/api/auth/dealer-overview", role: "printer_store", want: http.StatusForbidden},
		{name: "auth users allows admin", method: http.MethodGet, path: "/api/auth/users", role: "admin", want: http.StatusOK},
		{name: "auth users rejects accountant", method: http.MethodGet, path: "/api/auth/users", role: "accountant", want: http.StatusForbidden},
		{name: "auth user create allows super admin via admin middleware", method: http.MethodPost, path: "/api/auth/users", role: "super_admin", want: http.StatusOK},
		{name: "auth user update rejects user", method: http.MethodPatch, path: "/api/auth/users/user-1", role: "user", want: http.StatusForbidden},
		{name: "auth user delete allows admin", method: http.MethodDelete, path: "/api/auth/users/user-1", role: "admin", want: http.StatusOK},
		{name: "auth user sync allows super admin", method: http.MethodPost, path: "/api/auth/users/user-1/sync-principals", role: "super_admin", want: http.StatusOK},
		{name: "auth user principal delete allows super admin", method: http.MethodDelete, path: "/api/auth/users/user-1/principals", role: "super_admin", want: http.StatusOK},
		{name: "auth user role rejects accountant", method: http.MethodPatch, path: "/api/auth/users/user-1/role", role: "accountant", want: http.StatusForbidden},
		{name: "oidc settings allows super admin", method: http.MethodGet, path: "/api/auth/oidc/settings", role: "super_admin", want: http.StatusOK},
		{name: "oidc settings patch allows super admin", method: http.MethodPatch, path: "/api/auth/oidc/settings", role: "super_admin", want: http.StatusOK},
		{name: "oidc settings rejects admin", method: http.MethodGet, path: "/api/auth/oidc/settings", role: "admin", want: http.StatusForbidden},
		{name: "oidc settings patch rejects admin", method: http.MethodPatch, path: "/api/auth/oidc/settings", role: "admin", want: http.StatusForbidden},
		{name: "tenant billing allows accountant", method: http.MethodGet, path: "/api/billing/tenant", role: "accountant", want: http.StatusOK},
		{name: "tenant billing allows super admin", method: http.MethodGet, path: "/api/billing/tenant", role: "super_admin", want: http.StatusOK},
		{name: "tenant billing rejects printer store", method: http.MethodGet, path: "/api/billing/tenant", role: "printer_store", want: http.StatusForbidden},
		{name: "tenant settings allows admin", method: http.MethodGet, path: "/api/tenant/settings", role: "admin", want: http.StatusOK},
		{name: "tenant settings rejects accountant", method: http.MethodGet, path: "/api/tenant/settings", role: "accountant", want: http.StatusForbidden},
		{name: "tenant stations allows admin", method: http.MethodGet, path: "/api/tenant/stations", role: "admin", want: http.StatusOK},
		{name: "tenant station mqtt credentials allows admin", method: http.MethodGet, path: "/api/tenant/stations/st-1/mqtt-credentials", role: "admin", want: http.StatusOK},
		{name: "tenant station print settings get allows admin", method: http.MethodGet, path: "/api/tenant/stations/st-1/print-settings", role: "admin", want: http.StatusOK},
		{name: "auth mqtt credentials allows user", method: http.MethodGet, path: "/api/auth/mqtt-credentials", role: "user", want: http.StatusOK},
		{name: "mqtt traces allows admin", method: http.MethodGet, path: "/api/mqtt/traces", role: "admin", want: http.StatusOK},
		{name: "mqtt traces rejects super admin", method: http.MethodGet, path: "/api/mqtt/traces", role: "super_admin", want: http.StatusForbidden},
		{name: "mqtt traces rejects printer store", method: http.MethodGet, path: "/api/mqtt/traces", role: "printer_store", want: http.StatusForbidden},
		{name: "mqtt traces rejects accountant", method: http.MethodGet, path: "/api/mqtt/traces", role: "accountant", want: http.StatusForbidden},
		{name: "tenant stations allows super admin passthrough", method: http.MethodGet, path: "/api/tenant/stations", role: "super_admin", want: http.StatusOK},
		{name: "tenant stations rejects accountant", method: http.MethodGet, path: "/api/tenant/stations", role: "accountant", want: http.StatusForbidden},
		{name: "tenant station update allows admin", method: http.MethodPut, path: "/api/tenant/stations/st-1", role: "admin", want: http.StatusOK},
		{name: "tenant station print settings update allows admin", method: http.MethodPut, path: "/api/tenant/stations/st-1/print-settings", role: "admin", want: http.StatusOK},
		{name: "tenant station delete rejects printer store", method: http.MethodDelete, path: "/api/tenant/stations/st-1", role: "printer_store", want: http.StatusForbidden},
		{name: "tenant station broadcast allows super admin passthrough", method: http.MethodPost, path: "/api/tenant/stations/commands/broadcast", role: "super_admin", want: http.StatusOK},
		{name: "tenant distributors allows super admin", method: http.MethodGet, path: "/api/tenant/distributors", role: "super_admin", want: http.StatusOK},
		{name: "tenant distributors rejects admin", method: http.MethodGet, path: "/api/tenant/distributors", role: "admin", want: http.StatusForbidden},
		{name: "tenant distributors update rejects accountant", method: http.MethodPut, path: "/api/tenant/distributors/tenant-a", role: "accountant", want: http.StatusForbidden},
		{name: "tenant distributors features allows super admin", method: http.MethodPut, path: "/api/tenant/distributors/tenant-a/features", role: "super_admin", want: http.StatusOK},
		{name: "tenant distributors delete allows super admin", method: http.MethodDelete, path: "/api/tenant/distributors/tenant-a", role: "super_admin", want: http.StatusOK},
		{name: "media serve allows user", method: http.MethodGet, path: "/api/media/sample.jpg", role: "user", want: http.StatusOK},
		{name: "media serve rejects printer store", method: http.MethodGet, path: "/api/media/sample.jpg", role: "printer_store", want: http.StatusForbidden},
		{name: "share link create allows user", method: http.MethodPost, path: "/api/share-links", role: "user", want: http.StatusOK},
		{name: "share link create allows admin", method: http.MethodPost, path: "/api/share-links", role: "admin", want: http.StatusOK},
		{name: "share link create rejects printer store", method: http.MethodPost, path: "/api/share-links", role: "printer_store", want: http.StatusForbidden},
		{name: "share link delete allows user", method: http.MethodDelete, path: "/api/share-links/link-1", role: "user", want: http.StatusOK},
		{name: "share link delete rejects accountant", method: http.MethodDelete, path: "/api/share-links/link-1", role: "accountant", want: http.StatusForbidden},
		{name: "images list allows user", method: http.MethodGet, path: "/api/images", role: "user", want: http.StatusOK},
		{name: "images list rejects accountant", method: http.MethodGet, path: "/api/images", role: "accountant", want: http.StatusForbidden},
		{name: "images get allows super admin passthrough", method: http.MethodGet, path: "/api/images/img-1", role: "super_admin", want: http.StatusOK},
		{name: "images upload allows admin", method: http.MethodPost, path: "/api/images/upload", role: "admin", want: http.StatusOK},
		{name: "images upload rejects user", method: http.MethodPost, path: "/api/images/upload", role: "user", want: http.StatusForbidden},
		{name: "images batch delete rejects accountant", method: http.MethodPost, path: "/api/images/batch-delete", role: "accountant", want: http.StatusForbidden},
		{name: "images update allows admin", method: http.MethodPut, path: "/api/images/img-1", role: "admin", want: http.StatusOK},
		{name: "images trash rejects user", method: http.MethodGet, path: "/api/images/trash", role: "user", want: http.StatusForbidden},
		{name: "storage upload session start allows admin", method: http.MethodPost, path: "/api/storage/uploads", role: "admin", want: http.StatusOK},
		{name: "storage upload session start allows network node", method: http.MethodPost, path: "/api/storage/uploads", role: "network_node", want: http.StatusOK},
		{name: "storage upload session start rejects user", method: http.MethodPost, path: "/api/storage/uploads", role: "user", want: http.StatusForbidden},
		{name: "storage upload register allows admin", method: http.MethodPost, path: "/api/storage/uploads/register", role: "admin", want: http.StatusOK},
		{name: "storage upload register allows network node", method: http.MethodPost, path: "/api/storage/uploads/register", role: "network_node", want: http.StatusOK},
		{name: "storage upload register rejects user", method: http.MethodPost, path: "/api/storage/uploads/register", role: "user", want: http.StatusForbidden},
		{name: "storage upload session complete allows admin", method: http.MethodPost, path: "/api/storage/uploads/asset-1/complete", role: "admin", want: http.StatusOK},
		{name: "storage upload session complete allows network node", method: http.MethodPost, path: "/api/storage/uploads/asset-1/complete", role: "network_node", want: http.StatusOK},
		{name: "storage upload session complete rejects user", method: http.MethodPost, path: "/api/storage/uploads/asset-1/complete", role: "user", want: http.StatusForbidden},
		{name: "tags list allows user", method: http.MethodGet, path: "/api/tags", role: "user", want: http.StatusOK},
		{name: "tags list rejects printer store", method: http.MethodGet, path: "/api/tags", role: "printer_store", want: http.StatusForbidden},
		{name: "tags create allows admin", method: http.MethodPost, path: "/api/tags", role: "admin", want: http.StatusOK},
		{name: "tags create rejects user", method: http.MethodPost, path: "/api/tags", role: "user", want: http.StatusForbidden},
		{name: "albums list allows user", method: http.MethodGet, path: "/api/albums", role: "user", want: http.StatusOK},
		{name: "albums list rejects accountant", method: http.MethodGet, path: "/api/albums", role: "accountant", want: http.StatusForbidden},
		{name: "albums get allows super admin passthrough", method: http.MethodGet, path: "/api/albums/alb-1", role: "super_admin", want: http.StatusOK},
		{name: "albums create allows admin", method: http.MethodPost, path: "/api/albums", role: "admin", want: http.StatusOK},
		{name: "albums create rejects user", method: http.MethodPost, path: "/api/albums", role: "user", want: http.StatusForbidden},
		{name: "albums update rejects user", method: http.MethodPut, path: "/api/albums/alb-1", role: "user", want: http.StatusForbidden},
		{name: "albums publish allows admin", method: http.MethodPost, path: "/api/albums/alb-1/publish", role: "admin", want: http.StatusOK},
		{name: "smart albums allows user", method: http.MethodGet, path: "/api/smart-albums", role: "user", want: http.StatusOK},
		{name: "smart albums rejects printer store", method: http.MethodGet, path: "/api/smart-albums", role: "printer_store", want: http.StatusForbidden},
		{name: "media packages allows admin", method: http.MethodGet, path: "/api/media-packages", role: "admin", want: http.StatusOK},
		{name: "media packages allows super admin passthrough", method: http.MethodGet, path: "/api/media-packages", role: "super_admin", want: http.StatusOK},
		{name: "media packages rejects printer store", method: http.MethodGet, path: "/api/media-packages", role: "printer_store", want: http.StatusForbidden},
		{name: "media package dispatches allows admin", method: http.MethodGet, path: "/api/media-packages/dispatches", role: "admin", want: http.StatusOK},
		{name: "media package preview allows admin", method: http.MethodGet, path: "/api/media-packages/pkg-1/preview", role: "admin", want: http.StatusOK},
		{name: "media package preview rejects user", method: http.MethodGet, path: "/api/media-packages/pkg-1/preview", role: "user", want: http.StatusForbidden},
		{name: "media package create allows network node", method: http.MethodPost, path: "/api/media-packages", role: "network_node", want: http.StatusOK},
		{name: "media package create rejects accountant", method: http.MethodPost, path: "/api/media-packages", role: "accountant", want: http.StatusForbidden},
		{name: "media package update allows super admin passthrough", method: http.MethodPut, path: "/api/media-packages/pkg-1", role: "super_admin", want: http.StatusOK},
		{name: "media package publish rejects user", method: http.MethodPost, path: "/api/media-packages/pkg-1/publish", role: "user", want: http.StatusForbidden},
		{name: "config get allows user", method: http.MethodGet, path: "/api/config", role: "user", want: http.StatusOK},
		{name: "config update allows admin", method: http.MethodPost, path: "/api/config", role: "admin", want: http.StatusOK},
		{name: "config update rejects accountant", method: http.MethodPost, path: "/api/config", role: "accountant", want: http.StatusForbidden},
		{name: "config provider allows super admin", method: http.MethodGet, path: "/api/config/provider", role: "super_admin", want: http.StatusOK},
		{name: "config provider update allows super admin", method: http.MethodPost, path: "/api/config/provider", role: "super_admin", want: http.StatusOK},
		{name: "config provider test allows super admin", method: http.MethodPost, path: "/api/config/provider/test", role: "super_admin", want: http.StatusOK},
		{name: "config provider rejects admin", method: http.MethodGet, path: "/api/config/provider", role: "admin", want: http.StatusForbidden},
		{name: "config provider update rejects admin", method: http.MethodPost, path: "/api/config/provider", role: "admin", want: http.StatusForbidden},
		{name: "config provider test rejects admin", method: http.MethodPost, path: "/api/config/provider/test", role: "admin", want: http.StatusForbidden},
		{name: "security audit allows super admin", method: http.MethodGet, path: "/api/security/audit", role: "super_admin", want: http.StatusOK},
		{name: "security audit rejects admin", method: http.MethodGet, path: "/api/security/audit", role: "admin", want: http.StatusForbidden},
		{name: "orders list allows printer store", method: http.MethodGet, path: "/api/orders", role: "printer_store", want: http.StatusOK},
		{name: "orders list rejects accountant", method: http.MethodGet, path: "/api/orders", role: "accountant", want: http.StatusForbidden},
		{name: "orders stores allows accountant", method: http.MethodGet, path: "/api/orders/stores", role: "accountant", want: http.StatusOK},
		{name: "orders stores rejects printer store", method: http.MethodGet, path: "/api/orders/stores", role: "printer_store", want: http.StatusForbidden},
		{name: "orders status allows admin", method: http.MethodPut, path: "/api/orders/ord-1/status", role: "admin", want: http.StatusOK},
		{name: "orders status allows printer store", method: http.MethodPut, path: "/api/orders/ord-1/status", role: "printer_store", want: http.StatusOK},
		{name: "orders status rejects user", method: http.MethodPut, path: "/api/orders/ord-1/status", role: "user", want: http.StatusForbidden},
		{name: "printer devices list allows printer store", method: http.MethodGet, path: "/api/printer/devices", role: "printer_store", want: http.StatusOK},
		{name: "printer devices create allows admin", method: http.MethodPost, path: "/api/printer/devices", role: "admin", want: http.StatusOK},
		{name: "printer devices update rejects accountant", method: http.MethodPut, path: "/api/printer/devices/dev-1", role: "accountant", want: http.StatusForbidden},
		{name: "printer devices delete rejects user", method: http.MethodDelete, path: "/api/printer/devices/dev-1", role: "user", want: http.StatusForbidden},
		{name: "printer devices heartbeat allows printer store", method: http.MethodPost, path: "/api/printer/devices/dev-1/heartbeat", role: "printer_store", want: http.StatusOK},
		{name: "printer jobs list allows printer store", method: http.MethodGet, path: "/api/printer/jobs", role: "printer_store", want: http.StatusOK},
		{name: "printer jobs claim allows printer store", method: http.MethodPost, path: "/api/printer/jobs/claim", role: "printer_store", want: http.StatusOK},
		{name: "printer jobs status allows admin", method: http.MethodPut, path: "/api/printer/jobs/job-1/status", role: "admin", want: http.StatusOK},
		{name: "printer jobs release rejects accountant", method: http.MethodPost, path: "/api/printer/jobs/job-1/release", role: "accountant", want: http.StatusForbidden},
		{name: "printer jobs device rejects accountant", method: http.MethodPut, path: "/api/printer/jobs/job-1/device", role: "accountant", want: http.StatusForbidden},
		{name: "payment status allows user", method: http.MethodGet, path: "/api/payments/pay-1/status", role: "user", want: http.StatusOK},
		{name: "payment refund status allows printer store route", method: http.MethodGet, path: "/api/payments/pay-1/refund-status", role: "printer_store", want: http.StatusOK},
		{name: "payment auth login allows printer store", method: http.MethodGet, path: "/api/payments/auth-login-url", role: "printer_store", want: http.StatusOK},
		{name: "payment auth login rejects network node", method: http.MethodGet, path: "/api/payments/auth-login-url", role: "network_node", want: http.StatusForbidden},
		{name: "payment auth login rejects accountant", method: http.MethodGet, path: "/api/payments/auth-login-url", role: "accountant", want: http.StatusForbidden},
		{name: "payment close allows user", method: http.MethodPost, path: "/api/payments/pay-1/close", role: "user", want: http.StatusOK},
		{name: "payment close allows admin", method: http.MethodPost, path: "/api/payments/pay-1/close", role: "admin", want: http.StatusOK},
		{name: "payment close rejects accountant", method: http.MethodPost, path: "/api/payments/pay-1/close", role: "accountant", want: http.StatusForbidden},
		{name: "payment direct refund allows super admin passthrough", method: http.MethodPost, path: "/api/payments/pay-1/refund", role: "super_admin", want: http.StatusOK},
		{name: "payment direct refund rejects user", method: http.MethodPost, path: "/api/payments/pay-1/refund", role: "user", want: http.StatusForbidden},
		{name: "payment simulate success allows user", method: http.MethodPost, path: "/api/payments/pay-1/simulate-success", role: "user", want: http.StatusOK},
		{name: "payment simulate success rejects network node", method: http.MethodPost, path: "/api/payments/pay-1/simulate-success", role: "network_node", want: http.StatusForbidden},
		{name: "payment simulate success rejects accountant", method: http.MethodPost, path: "/api/payments/pay-1/simulate-success", role: "accountant", want: http.StatusForbidden},
		{name: "payment refund request allows user", method: http.MethodPost, path: "/api/payments/pay-1/refund-requests", role: "user", want: http.StatusOK},
		{name: "payment refund request allows admin", method: http.MethodPost, path: "/api/payments/pay-1/refund-requests", role: "admin", want: http.StatusOK},
		{name: "payment refund request rejects printer store", method: http.MethodPost, path: "/api/payments/pay-1/refund-requests", role: "printer_store", want: http.StatusForbidden},
		{name: "payment reconcile allows admin", method: http.MethodPost, path: "/api/payments/pay-1/reconcile", role: "admin", want: http.StatusOK},
		{name: "payment reconcile rejects accountant", method: http.MethodPost, path: "/api/payments/pay-1/reconcile", role: "accountant", want: http.StatusForbidden},
		{name: "payment refund requests list allows accountant", method: http.MethodGet, path: "/api/payments/refund-requests", role: "accountant", want: http.StatusOK},
		{name: "payment refund requests list rejects printer store", method: http.MethodGet, path: "/api/payments/refund-requests", role: "printer_store", want: http.StatusForbidden},
		{name: "payment refund review allows admin", method: http.MethodPost, path: "/api/payments/refund-requests/ref-1/review", role: "admin", want: http.StatusOK},
		{name: "payment refund review rejects accountant", method: http.MethodPost, path: "/api/payments/refund-requests/ref-1/review", role: "accountant", want: http.StatusForbidden},
		{name: "payment bill download allows accountant", method: http.MethodGet, path: "/api/payments/bills/download-url", role: "accountant", want: http.StatusOK},
		{name: "payment payouts create rejects accountant", method: http.MethodPost, path: "/api/payments/payouts", role: "accountant", want: http.StatusForbidden},
		{name: "payment payouts status allows accountant", method: http.MethodGet, path: "/api/payments/payouts/status", role: "accountant", want: http.StatusOK},
		{name: "payment split allows admin", method: http.MethodPost, path: "/api/payments/pay-1/split", role: "admin", want: http.StatusOK},
		{name: "payment split status allows accountant", method: http.MethodGet, path: "/api/payments/pay-1/split-status", role: "accountant", want: http.StatusOK},
		{name: "payment split return allows admin", method: http.MethodPost, path: "/api/payments/pay-1/split-return", role: "admin", want: http.StatusOK},
		{name: "payment split return status allows accountant", method: http.MethodGet, path: "/api/payments/pay-1/split-return-status", role: "accountant", want: http.StatusOK},
		{name: "payment split unfreeze rejects accountant", method: http.MethodPost, path: "/api/payments/pay-1/split-unfreeze", role: "accountant", want: http.StatusForbidden},
		{name: "payment split unsplit amount allows accountant", method: http.MethodGet, path: "/api/payments/pay-1/split-unsplit-amount", role: "accountant", want: http.StatusOK},
		{name: "payment split rejects accountant", method: http.MethodPost, path: "/api/payments/pay-1/split", role: "accountant", want: http.StatusForbidden},
		{name: "payment split history rejects accountant", method: http.MethodGet, path: "/api/payments/split-history", role: "accountant", want: http.StatusForbidden},
		{name: "payment partners list allows accountant", method: http.MethodGet, path: "/api/payments/partners", role: "accountant", want: http.StatusOK},
		{name: "payment partner relations allows accountant", method: http.MethodGet, path: "/api/payments/partners/relations", role: "accountant", want: http.StatusOK},
		{name: "payment partner rate allows accountant", method: http.MethodGet, path: "/api/payments/partners/rate", role: "accountant", want: http.StatusOK},
		{name: "payment partner register rejects accountant", method: http.MethodPost, path: "/api/payments/partners/register", role: "accountant", want: http.StatusForbidden},
		{name: "payment partner unregister rejects accountant", method: http.MethodPost, path: "/api/payments/partners/unregister", role: "accountant", want: http.StatusForbidden},
		{name: "payment configs allows admin", method: http.MethodGet, path: "/api/payments/configs", role: "admin", want: http.StatusOK},
		{name: "payment configs route allows super admin pass-through", method: http.MethodGet, path: "/api/payments/configs", role: "super_admin", want: http.StatusOK},
		{name: "payment configs rejects user", method: http.MethodGet, path: "/api/payments/configs", role: "user", want: http.StatusForbidden},
		{name: "payment config patch allows admin", method: http.MethodPatch, path: "/api/payments/configs", role: "admin", want: http.StatusOK},
		{name: "payment config patch route allows super admin pass-through", method: http.MethodPatch, path: "/api/payments/configs", role: "super_admin", want: http.StatusOK},
		{name: "payment history allows printer store", method: http.MethodGet, path: "/api/payments/history", role: "printer_store", want: http.StatusOK},
		{name: "payment tenant history allows accountant", method: http.MethodGet, path: "/api/payments/history/tenant", role: "accountant", want: http.StatusOK},
		{name: "payment tenant history allows super admin", method: http.MethodGet, path: "/api/payments/history/tenant", role: "super_admin", want: http.StatusOK},
		{name: "payment tenant history rejects printer store", method: http.MethodGet, path: "/api/payments/history/tenant", role: "printer_store", want: http.StatusForbidden},
		{name: "payment tenant operations rejects accountant", method: http.MethodGet, path: "/api/payments/operations/tenant", role: "accountant", want: http.StatusForbidden},
		{name: "payment tenant operations rejects user", method: http.MethodGet, path: "/api/payments/operations/tenant", role: "user", want: http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Authorization", bearerTokenForRole(t, tc.role))

			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.Equal(t, tc.want, w.Code)
		})
	}
}

func TestBusinessIdentityRoutesWorkWithoutMQTTPrincipalTables(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	previous := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previous; require.NoError(t, conn.Close()) })
	t.Setenv("JWT_SECRET", "business-identity-route-test-secret")
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "business-tenant", Slug: "business-tenant"}).Error)
	admin := models.User{ID: "business-admin", Email: "business-admin@local.test", TenantID: "business-tenant", Role: "admin"}
	store := models.User{ID: "business-store", Email: "business-store@local.test", TenantID: "business-tenant", Role: "printer_store"}
	require.NoError(t, db.Create(&admin).Error)
	require.NoError(t, db.Create(&store).Error)
	require.False(t, db.Migrator().HasTable(&models.MQTTPrincipal{}))

	router := newBusinessRouter(nil)
	for _, test := range []struct {
		path string
		user models.User
	}{
		{"/api/v1/auth/me", store},
		{"/api/v1/auth/users", admin},
	} {
		key, err := middleware.GenerateToken(test.user.ID, test.user.Email, test.user.TenantID, test.user.Role)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodGet, test.path, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		assert.NotContains(t, recorder.Body.String(), "\"mqtt\"")
	}
}
