package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/api"
	"github.com/besscroft/picimpact/backend/internal/bsi"
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/services/metrics"
	"github.com/besscroft/picimpact/backend/internal/services/payment"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

func readConfigOrEnv(keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(database.GetConfigValue(key)); value != "" {
			return value
		}
	}
	for _, key := range keys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return ""
}

func initializeApplicationData() error {
	if err := database.Migrate(); err != nil {
		return fmt.Errorf("run application database migrations: %w", err)
	}
	if err := database.EnsureDefaultSuperAdmin(); err != nil {
		return fmt.Errorf("bootstrap default super admin: %w", err)
	}
	return nil
}

func initializeStorage() *storage.S3Storage {
	if strings.TrimSpace(os.Getenv("STORAGE_DRIVER")) != "s3" {
		log.Fatal("STORAGE_DRIVER=s3 is required")
	}
	storageSvc, err := storage.NewS3Storage(storage.S3Config{
		Endpoint: os.Getenv("S3_ENDPOINT"), Region: strings.TrimSpace(os.Getenv("S3_REGION")),
		AccessKey: os.Getenv("S3_ACCESS_KEY"), SecretKey: os.Getenv("S3_SECRET_KEY"),
		Bucket: os.Getenv("S3_BUCKET"), Timeout: 30 * time.Second,
		GetTTL: storage.PresignedGetTTL(), PutTTL: storage.PresignedPutTTL(),
	})
	if err != nil {
		log.Fatal("Failed to initialize S3 storage: ", err)
	}
	return storageSvc
}

// readStorageConfig remains a compatibility helper for local-only storage tests.
// PicImpact no longer resolves or contacts RustFS/MinIO.
func readStorageConfig(keys ...string) string {
	return readConfigOrEnv(keys...)
}

func corsAllowOriginsFromEnv() []string {
	seen := map[string]struct{}{}
	origins := make([]string, 0, 8)
	addOrigin := func(origin string) {
		origin = strings.TrimRight(strings.TrimSpace(origin), "/")
		if origin == "" {
			return
		}
		if !strings.Contains(origin, "://") {
			origin = "https://" + origin
		}
		if _, ok := seen[origin]; ok {
			return
		}
		seen[origin] = struct{}{}
		origins = append(origins, origin)
	}
	addHostOrigin := func(host string) {
		host = strings.TrimRight(strings.TrimSpace(host), "/")
		if host == "" || host == "_" {
			return
		}
		if strings.Contains(host, "://") {
			addOrigin(host)
			return
		}
		addOrigin("http://" + host)
		addOrigin("https://" + host)
	}
	if explicit := strings.TrimSpace(os.Getenv("CORS_ALLOW_ORIGINS")); explicit != "" {
		for _, origin := range strings.FieldsFunc(explicit, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			addOrigin(origin)
		}
		return origins
	}

	webAuthnOrigin := os.Getenv("WEBAUTHN_ORIGIN")
	addOrigin(webAuthnOrigin)
	for _, alias := range loopbackOriginAliases(webAuthnOrigin) {
		addOrigin(alias)
	}
	for _, key := range []string{
		"NGINX_ADMIN_SERVER_NAME",
		"NGINX_API_SERVER_NAME",
		"NGINX_MSG_SERVER_NAME",
	} {
		host := strings.Fields(strings.TrimSpace(os.Getenv(key)))
		if len(host) > 0 {
			addHostOrigin(host[0])
		}
	}
	if baseDomain := strings.TrimSpace(os.Getenv("PUBLIC_BASE_DOMAIN")); baseDomain != "" {
		baseDomain = strings.TrimPrefix(strings.TrimPrefix(baseDomain, "https://"), "http://")
		baseDomain = strings.TrimRight(baseDomain, "/")
		addHostOrigin(baseDomain)
		for _, service := range []string{"admin", "api", "msg", "s3"} {
			addHostOrigin(service + "." + baseDomain)
		}
	}
	if len(origins) == 0 {
		// Safe local default only. Production deployments must configure an
		// explicit origin or a public domain before serving browser traffic.
		addOrigin("http://localhost:4173")
		addOrigin("http://127.0.0.1:4173")
	}

	return origins
}

func loopbackOriginAliases(rawOrigin string) []string {
	parsed, err := url.Parse(strings.TrimSpace(rawOrigin))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil
	}

	hostname := parsed.Hostname()
	ip := net.ParseIP(hostname)
	if hostname != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil
	}

	aliases := make([]string, 0, 2)
	for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
		if host == hostname {
			continue
		}
		alias := *parsed
		if port := parsed.Port(); port != "" {
			alias.Host = net.JoinHostPort(host, port)
		} else if strings.Contains(host, ":") {
			alias.Host = "[" + host + "]"
		} else {
			alias.Host = host
		}
		alias.Path = ""
		alias.RawPath = ""
		alias.RawQuery = ""
		alias.Fragment = ""
		aliases = append(aliases, alias.String())
	}
	return aliases
}

// installVersionedAPIAlias keeps the copied baseline's /api contract available
// while exposing the stable /api/v1 prefix to independently deployed clients.
// The alias re-enters Gin with the original route so auth, role checks and
// handler behavior remain identical during the rollout.
func installVersionedAPIAlias(r *gin.Engine) {
	alias := func(c *gin.Context) {
		api.MarkVersionedAPIRequest(c)
		originalPath := c.Request.URL.Path
		originalRawPath := c.Request.URL.RawPath
		originalRawQuery := c.Request.URL.RawQuery
		suffix := strings.TrimPrefix(originalPath, "/api/v1")
		if suffix == "" {
			suffix = "/"
		}
		if suffix == "/operator" || strings.HasPrefix(suffix, "/operator/") {
			suffix = "/tenant" + strings.TrimPrefix(suffix, "/operator")
		}
		rewriteVersionedScopeQuery(c)
		rewriteVersionedScopeBody(c)
		c.Request.URL.Path = "/api" + suffix
		c.Request.URL.RawPath = ""
		r.HandleContext(c)
		// HandleContext restores the outer handler index after dispatch. If the
		// legacy route aborted (for example, auth rejected the request), that
		// restored index would otherwise let the outer alias chain continue and
		// append a second response body.
		c.Abort()
		c.Request.URL.Path = originalPath
		c.Request.URL.RawPath = originalRawPath
		c.Request.URL.RawQuery = originalRawQuery
	}
	r.Any("/api/v1", alias)
	r.Any("/api/v1/*path", alias)
}

func rewriteVersionedScopeQuery(c *gin.Context) {
	query := c.Request.URL.Query()
	changed := false
	if query.Get("tenant_id") == "" && query.Get("operator_id") != "" {
		query.Set("tenant_id", query.Get("operator_id"))
		changed = true
	}
	if query.Get("target_tenant_id") == "" && query.Get("target_operator_id") != "" {
		query.Set("target_tenant_id", query.Get("target_operator_id"))
		changed = true
	}
	if changed {
		c.Request.URL.RawQuery = query.Encode()
	}
}

func rewriteVersionedScopeBody(c *gin.Context) {
	if c.Request.Body == nil || !strings.HasPrefix(strings.ToLower(c.GetHeader("Content-Type")), "application/json") {
		return
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.Request.Body = io.NopCloser(bytes.NewReader(raw))
		return
	}
	reset := func(body []byte) {
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		c.Request.ContentLength = int64(len(body))
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil || payload == nil {
		reset(raw)
		return
	}
	changed := false
	if _, exists := payload["tenant_id"]; !exists {
		if operatorID, exists := payload["operator_id"]; exists {
			payload["tenant_id"] = operatorID
			changed = true
		}
	}
	if _, exists := payload["target_tenant_id"]; !exists {
		if operatorID, exists := payload["target_operator_id"]; exists {
			payload["target_tenant_id"] = operatorID
			changed = true
		}
	}
	if !changed {
		reset(raw)
		return
	}
	rewritten, err := json.Marshal(payload)
	if err != nil {
		reset(raw)
		return
	}
	reset(rewritten)
}

func readinessStatus(databaseReady, storageReady bool) (int, gin.H) {
	checks := gin.H{
		"database": map[string]string{"status": "unavailable"},
		"storage":  map[string]string{"status": "unavailable"},
	}
	if databaseReady {
		checks["database"] = map[string]string{"status": "ready"}
	}
	if storageReady {
		checks["storage"] = map[string]string{"status": "ready"}
	}
	if databaseReady && storageReady {
		return http.StatusOK, gin.H{"status": "ready", "checks": checks}
	}
	return http.StatusServiceUnavailable, gin.H{"status": "not_ready", "checks": checks}
}

func main() {
	// Load environment variables for bootstrap
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, using system environment variables")
	}

	if strings.TrimSpace(os.Getenv("CONFIG_DATABASE_URL")) != "" {
		log.Fatal("CONFIG_DATABASE_URL has been retired. Migrate the settings database to PostgreSQL and remove this variable.")
	}
	bsiConfig, err := bsi.LoadConfig(os.Getenv)
	if err != nil {
		log.Fatal("Invalid BSI configuration: ", err)
	}
	if err := database.Connect(os.Getenv("DATABASE_URL")); err != nil {
		log.Fatal("Failed to connect to application PostgreSQL: ", err)
	}
	if err := initializeApplicationData(); err != nil {
		log.Fatal("Failed to initialize application database: ", err)
	}
	storageSvc := initializeStorage()

	// Seed only an explicitly configured development account.
	if os.Getenv("GIN_MODE") != "release" {
		if err := database.SeedDevUser(); err != nil {
			log.Println("Warning: Development account seed disabled:", err)
		}
	}

	api.SetPhotoDeliveryStorage(storageSvc)
	r := newBusinessRouter(storageSvc)
	handler, err := bsi.Mount(bsiConfig, database.DB, r)
	if err != nil {
		log.Fatal("Failed to mount BSI service: ", err)
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8081"
	}
	listenHost := os.Getenv("BACKEND_LISTEN_HOST")
	if listenHost == "" {
		listenHost = "127.0.0.1"
	}
	server := &http.Server{Addr: net.JoinHostPort(listenHost, port), Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("Server starting on %s", server.Addr)
	if err := server.ListenAndServe(); err != nil {
		log.Fatal("Failed to start server:", err)
	}
}

func newBusinessRouter(storageSvc *storage.S3Storage) *gin.Engine {
	imageHandler := api.NewImageHandler(storageSvc)
	mediaPackageHandler := api.NewMediaPackageHandler(storageSvc)
	shareLinkHandler := api.NewShareLinkHandler(storageSvc)
	paymentHandler := api.NewPaymentHandler(payment.NewService())
	r := gin.Default()
	r.Use(metrics.HTTPMiddleware())

	// CORS middleware
	r.Use(cors.New(cors.Config{
		AllowOrigins:     corsAllowOriginsFromEnv(),
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization", "X-Tenant-Slug"},
		AllowCredentials: true,
	}))

	// Health check
	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})
	r.GET("/metrics", metrics.Handler)
	r.GET("/ready", func(c *gin.Context) {
		databaseReady := false
		if database.DB != nil {
			if sqlDB, err := database.DB.DB(); err == nil {
				databaseReady = sqlDB.Ping() == nil
			}
		}
		storageReady := storageSvc != nil
		status, body := readinessStatus(databaseReady, storageReady)
		c.JSON(status, body)
	})

	r.GET("/s/:token", shareLinkHandler.ResolveShareLink)

	// API routes
	apiGroup := r.Group("/api")
	{

		// Auth routes
		auth := apiGroup.Group("/auth", api.BusinessAccountScope)
		{
			auth.POST("/register", api.Register)
			auth.POST("/login", api.Login)
			auth.POST("/logout", api.AuthMiddleware(), api.Logout)
			auth.GET("/me", api.AuthMiddleware(), api.GetCurrentUser)
			auth.PATCH("/profile", api.AuthMiddleware(), api.UpdateProfile)
			auth.PATCH("/password", api.AuthMiddleware(), api.ChangePassword)
			auth.GET("/analytics", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), api.GetAnalytics)
			auth.GET("/dealer-overview", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant", "super_admin"), api.GetDealerOverview)
			auth.GET("/users", api.AuthMiddleware(), api.AdminMiddleware(), api.ListUsers)
			auth.POST("/users", api.AuthMiddleware(), api.AdminMiddleware(), api.CreateUser)
			auth.PATCH("/users/:id", api.AuthMiddleware(), api.AdminMiddleware(), api.UpdateUser)
			auth.DELETE("/users/:id", api.AuthMiddleware(), api.AdminMiddleware(), api.DeleteUser)
			auth.PATCH("/users/:id/role", api.AuthMiddleware(), api.AdminMiddleware(), api.UpdateUserRole)
			auth.GET("/all-users", api.AuthMiddleware(), api.SuperAdminMiddleware(), api.ListAllUsers)

			// OIDC routes
			oidc := auth.Group("/oidc")
			{
				oidc.GET("/login", api.OIDCLogin)
				oidc.GET("/callback", api.OIDCCallback)
				oidc.GET("/settings", api.AuthMiddleware(), api.SuperAdminMiddleware(), api.GetOIDCSettings)
				oidc.PATCH("/settings", api.AuthMiddleware(), api.SuperAdminMiddleware(), api.UpdateOIDCSettings)
			}
		}

		// Tenant routes (Distributor Management)
		tenant := apiGroup.Group("/tenant")
		{
			tenant.GET("/info/:slug", api.GetPublicTenantInfo)
			tenant.GET("/gallery/:slug", api.GetPublicGallery)

			// Operator Admin routes (Disty managing their own operator)
			admin := tenant.Group("")
			admin.Use(api.AuthMiddleware(), api.AdminMiddleware())
			{
				admin.GET("/settings", api.GetTenantSettings)
				admin.GET("/permissions", api.RoleMiddleware("admin", "super_admin"), api.GetPermissions)
				admin.PUT("/permissions", api.RoleMiddleware("admin", "super_admin"), api.SavePermissions)
				admin.PUT("/settings", api.UpdateTenantSettings)
				admin.GET("/photo-collections", api.RoleMiddleware("admin", "super_admin"), imageHandler.ListPhotoCollections)
				admin.GET("/photo-collections/:id/images", api.RoleMiddleware("admin", "super_admin"), imageHandler.GetPhotoCollectionImages)
				admin.GET("/photo-delivery", api.RoleMiddleware("admin", "super_admin"), api.ListPhotoDeliveryCollections)
				admin.GET("/photo-delivery/policy", api.RoleMiddleware("admin", "super_admin"), api.GetPhotoDeliveryPolicy)
				admin.PUT("/photo-delivery/policy", api.RoleMiddleware("admin", "super_admin"), api.UpdatePhotoDeliveryPolicy)
				admin.POST("/photo-delivery/:id/hold", api.RoleMiddleware("admin", "super_admin"), api.UpdatePhotoDeliveryHold)
				admin.POST("/photo-delivery/:id/cleanup", api.RoleMiddleware("admin", "super_admin"), api.CleanupPhotoDeliveryCollection)
				admin.GET("/photo-delivery/:id", api.RoleMiddleware("admin", "super_admin"), api.GetPhotoDeliveryCollection)

			}

			// Super Admin & Admin routes (Managing Distributors)
			super := tenant.Group("/distributors")
			super.Use(api.AuthMiddleware(), api.SuperAdminMiddleware())
			{
				super.POST("", api.CreateTenant)
				super.GET("", api.ListTenants)
				super.PUT("/:id/features", api.UpdateTenantFeatures)
				super.PUT("/:id", api.UpdateDistributor)
				super.DELETE("/:id", api.DeleteTenant)
			}
		}

		// Image routes
		images := apiGroup.Group("/images")
		images.Use(api.AuthMiddleware())
		{
			images.GET("", api.RoleMiddleware("user", "admin"), imageHandler.ListImages)
			images.POST("/batch-delete", api.RoleMiddleware("admin"), imageHandler.BatchDeleteImages)
			images.GET("/:id/view-url", api.RoleMiddleware("user", "admin"), imageHandler.GetImageViewURL)
			images.GET("/:id/download-url", api.RoleMiddleware("user", "admin"), imageHandler.GetImageDownloadURL)
			images.GET("/:id", api.RoleMiddleware("user", "admin"), imageHandler.GetImage)
			images.PUT("/:id", api.RoleMiddleware("admin"), imageHandler.UpdateImage)
			images.DELETE("/:id", api.RoleMiddleware("admin"), imageHandler.DeleteImage)
			images.POST("/:id/restore", api.RoleMiddleware("admin"), imageHandler.RestoreImage)
			images.GET("/trash", api.RoleMiddleware("admin"), imageHandler.ListTrash)
		}

		shareLinks := apiGroup.Group("/share-links")
		shareLinks.Use(api.AuthMiddleware())
		{
			shareLinks.POST("", api.RoleMiddleware("user", "admin"), shareLinkHandler.CreateShareLink)
			shareLinks.DELETE("/:id", api.RoleMiddleware("user", "admin"), shareLinkHandler.DeleteShareLink)
		}

		mediaPackagesPublic := apiGroup.Group("/media-packages")
		{
			mediaPackagesPublic.GET("/:id/download", mediaPackageHandler.DownloadMediaPackage)
		}
		mediaPackages := apiGroup.Group("/media-packages")
		mediaPackages.Use(api.AuthMiddleware())
		{
			mediaPackages.GET("", api.RoleMiddleware("admin"), mediaPackageHandler.ListMediaPackages)
			mediaPackages.GET("/:id/preview", api.RoleMiddleware("admin"), mediaPackageHandler.PreviewMediaPackage)
			mediaPackages.GET("/:id/admin-download-url", api.RoleMiddleware("admin"), mediaPackageHandler.GetMediaPackageAdminDownloadURL)
			mediaPackages.GET("/:id/admin-download", api.RoleMiddleware("admin"), mediaPackageHandler.DownloadMediaPackageForAdmin)
			mediaPackages.POST("", api.RoleMiddleware("admin", "network_node"), mediaPackageHandler.CreateMediaPackage)
			mediaPackages.POST("/upload-session", api.RoleMiddleware("admin"), mediaPackageHandler.StartMediaPackageUploadSession)
			mediaPackages.POST("/upload-session/:asset_id/complete", api.RoleMiddleware("admin"), mediaPackageHandler.CompleteMediaPackageUploadSession)
			mediaPackages.GET("/:id", api.RoleMiddleware("admin"), mediaPackageHandler.GetMediaPackage)
			mediaPackages.PUT("/:id", api.RoleMiddleware("admin"), mediaPackageHandler.UpdateMediaPackage)
			mediaPackages.DELETE("/:id", api.RoleMiddleware("admin"), mediaPackageHandler.DeleteMediaPackage)
		}

		// Tag routes
		tags := apiGroup.Group("/tags")
		tags.Use(api.AuthMiddleware())
		{
			tags.POST("", api.RoleMiddleware("admin"), imageHandler.CreateTag)
			tags.GET("", api.RoleMiddleware("user", "admin"), imageHandler.ListTags)
		}

		// Album routes
		albums := apiGroup.Group("/albums")
		albums.Use(api.AuthMiddleware())
		{
			albums.POST("", api.RoleMiddleware("admin"), imageHandler.CreateAlbum)
			albums.GET("", api.RoleMiddleware("user", "admin"), imageHandler.ListAlbums)
			albums.GET("/:id", api.RoleMiddleware("user", "admin"), imageHandler.GetAlbum)
			albums.PUT("/:id", api.RoleMiddleware("admin"), imageHandler.UpdateAlbum)
			albums.DELETE("/:id", api.RoleMiddleware("admin"), imageHandler.DeleteAlbum)
			albums.POST("/:id/images", api.RoleMiddleware("admin"), imageHandler.AddImageToAlbum)
			albums.POST("/:id/batch-add", api.RoleMiddleware("admin"), imageHandler.BatchAddToAlbum)
			albums.DELETE("/:id/images/:imageId", api.RoleMiddleware("admin"), imageHandler.RemoveImageFromAlbum)
			apiGroup.GET("/smart-albums", api.AuthMiddleware(), api.RoleMiddleware("user", "admin"), imageHandler.GetSmartAlbums)
		}

		// System configuration routes
		config := apiGroup.Group("/config")
		{
			config.GET("", api.AuthMiddleware(), api.GetSystemConfig)
			config.POST("", api.AuthMiddleware(), api.AdminMiddleware(), api.UpdateSystemConfig)
			config.GET("/provider", api.AuthMiddleware(), api.SuperAdminMiddleware(), api.GetProviderConfig)
			config.POST("/provider", api.AuthMiddleware(), api.SuperAdminMiddleware(), api.UpdateProviderConfig)
			config.POST("/provider/test", api.AuthMiddleware(), api.SuperAdminMiddleware(), api.TestProviderConnection)
		}

		// Billing routes
		billing := apiGroup.Group("/billing")
		{
			billing.GET("/tenant", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant", "super_admin"), api.GetTenantBilling)
		}

		// Settlement routes. These are deliberately separate from payment routes:
		// payments remain the provider/MQTT evidence source, while these endpoints
		// own the legacy bill, reconciliation and receipt state machine.
		settlements := apiGroup.Group("/tenant/settlements")
		settlements.Use(api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant", "super_admin"))
		{
			settlements.GET("", api.ListSettlements)
			settlements.GET("/rules", api.ListSettlementRules)
			settlements.GET("/bills/:id", api.GetSettlement)
			settlements.GET("/bills/:id/export.csv", api.ExportSettlementCSV)
			settlements.POST("/rules", api.AddSettlementRule)
			settlements.POST("/sync", api.SyncSettlementEvidence)
			settlements.POST("/bills", api.CreateSettlementBill)
			settlements.POST("/bills/:id/refresh", api.RefreshSettlementBill)
			settlements.POST("/bills/:id/review", api.ReviewSettlementBill)
			settlements.POST("/bills/:id/payable", api.MakeSettlementBillPayable)
			settlements.POST("/bills/:id/payment", api.RecordSettlementPayment)
			settlements.POST("/bills/:id/verify", api.VerifySettlementPayment)
			settlements.POST("/bills/:id/reject", api.RejectSettlementPayment)
			settlements.POST("/bills/:id/adjust", api.AddSettlementAdjustment)
			settlements.POST("/cases", api.CreateSettlementCase)
			settlements.POST("/cases/:id/:action", api.ChangeSettlementCase)
		}

		// Security & Audit routes
		security := apiGroup.Group("/security")
		security.Use(api.AuthMiddleware(), api.SuperAdminMiddleware())
		{
			security.GET("/audit", api.ListAuditLogs)
		}

		serviceHealth := api.NewServiceHealthHandler(storageSvc)
		apiGroup.GET("/service-health", api.AuthMiddleware(), api.SuperAdminMiddleware(), serviceHealth.History)
		apiGroup.POST("/service-health", api.AuthMiddleware(), api.SuperAdminMiddleware(), serviceHealth.Check)

		// Order routes (Printing)
		orders := apiGroup.Group("/orders")
		orders.Use(api.AuthMiddleware())
		{
			orders.GET("", api.RoleMiddleware("user", "admin", "printer_store"), api.ListPrintOrders)
			orders.GET("/stores", api.RoleMiddleware("user", "admin", "accountant"), api.ListPrinterStores)
			orders.GET("/:id/items/:imageId/view-url", api.RoleMiddleware("user", "admin", "printer_store"), imageHandler.GetOrderImageViewURL)
			orders.GET("/:id", api.RoleMiddleware("user", "admin", "printer_store"), api.GetPrintOrder)
		}

		payments := apiGroup.Group("/payments")
		{
			payments.GET("/refund-requests", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.ListRefundRequests)
			// Payment History
			payments.GET("/history", api.AuthMiddleware(), paymentHandler.ListUserPaymentHistory)
			payments.GET("/history/tenant", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant", "super_admin"), paymentHandler.ListTenantPaymentHistory)
		}
	}
	installVersionedAPIAlias(r)
	return r
}
