package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/api"
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
	"github.com/besscroft/picimpact/backend/internal/services/messageretention"
	"github.com/besscroft/picimpact/backend/internal/services/messaging"
	"github.com/besscroft/picimpact/backend/internal/services/metrics"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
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

func initializeApplicationData(appDSN string) error {
	if err := database.Connect(appDSN); err != nil {
		return fmt.Errorf("connect to application database: %w", err)
	}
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
		Endpoint: os.Getenv("S3_ENDPOINT"), Region: mqttprotocol.DomainID(),
		AccessKey: os.Getenv("S3_ACCESS_KEY"), SecretKey: os.Getenv("S3_SECRET_KEY"),
		Bucket: os.Getenv("S3_BUCKET"), Timeout: 30 * time.Second,
		GetTTL: storage.PresignedGetTTL(), PutTTL: storage.PresignedPutTTL(),
	})
	if err != nil {
		log.Fatal("Failed to initialize S3 storage: ", err)
	}
	return storageSvc
}

func runMessageRetention(options messageretention.Options) {
	prune := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		result, err := messageretention.PruneOnce(ctx, database.DB, time.Now().UTC(), options)
		if err != nil {
			log.Printf("Message retention sweep deferred: %v", err)
			return
		}
		if result.Total() > 0 {
			log.Printf(
				"Message retention sweep removed %d rows (topic_traces=%d device_records=%d operation_notifications=%d notification_reads=%d)",
				result.Total(), result.TopicTraces, result.DeviceRecords, result.OperationNotifications, result.NotificationReads,
			)
		}
	}

	prune()
	ticker := time.NewTicker(options.SweepInterval)
	defer ticker.Stop()
	for range ticker.C {
		prune()
	}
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

func readinessStatus(databaseReady, mqttReady bool) (int, gin.H) {
	return readinessStatusDetailed(databaseReady, true, true, mqttReady)
}

func readinessStatusDetailed(databaseReady, storageReady, flowieReady, mqttReady bool) (int, gin.H) {
	checks := gin.H{
		"database":          map[string]string{"status": "unavailable"},
		"storage":           map[string]string{"status": "unavailable"},
		"flowie_management": map[string]string{"status": "unavailable"},
		"mqtt":              map[string]string{"status": "disconnected"},
		// Payment is reported as an independent configuration signal. It is
		// deliberately not part of the infrastructure-ready gate because the
		// current dealer scope supports backend simulation without a provider
		// credential; an unconfigured real channel must still be visible.
		"payment": map[string]string{"status": paymentConfigurationStatus()},
	}
	if databaseReady {
		checks["database"] = map[string]string{"status": "ready"}
	}
	if storageReady {
		checks["storage"] = map[string]string{"status": "ready"}
	}
	if flowieReady {
		checks["flowie_management"] = map[string]string{"status": "configured"}
	}
	if mqttReady {
		checks["mqtt"] = map[string]string{"status": "connected"}
	}
	if databaseReady && storageReady && flowieReady && mqttReady {
		return 200, gin.H{"status": "ready", "checks": checks}
	}
	return 503, gin.H{"status": "not_ready", "checks": checks}
}

func paymentConfigurationStatus() string {
	if database.DB == nil {
		return "unavailable"
	}
	var enabled int64
	if err := database.DB.Model(&models.PaymentConfig{}).
		Where("is_enabled = ?", true).
		Count(&enabled).Error; err != nil {
		return "unavailable"
	}
	if enabled == 0 {
		return "unconfigured"
	}
	return "configured"
}

func flowieManagementConfigReady() bool {
	config, err := flowieconfig.Load(database.ConfigDB)
	if err != nil {
		return false
	}
	return config.PasswordConfigured && strings.TrimSpace(config.BusinessDomain) != "" && strings.TrimSpace(config.ManagementPrincipal) != ""
}

func main() {
	// Load environment variables for bootstrap
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, using system environment variables")
	}

	// 1. Initialize Config Store (Local SQLite)
	if err := database.InitConfigDB(); err != nil {
		log.Fatal("Failed to initialize config store:", err)
	}
	if err := mqttsync.SetDeviceACLTemplateOverride(database.GetConfigValue(mqttsync.DeviceACLTemplateConfigKey)); err != nil {
		log.Fatal("Invalid persisted Flowie device ACL template:", err)
	}
	if err := flowieconfig.RefreshRuntime(database.ConfigDB); err != nil {
		log.Fatal("Failed to load Flowie management config:", err)
	}

	// 2. Resolve Main Application DB URL
	appDSN := database.GetConfigValue("DATABASE_URL")
	if appDSN == "" {
		appDSN = os.Getenv("DATABASE_URL")
	}
	if appDSN == "" {
		appDSN = database.DefaultMainDatabaseDSN
		log.Printf("DATABASE_URL is not set; using local SQLite database %q", appDSN)
	}
	if err := database.ValidateMainDatabaseDSN(appDSN); err != nil {
		log.Fatal("Invalid main application database configuration:", err)
	}

	// 3. Connect to Main App DB
	if err := initializeApplicationData(appDSN); err != nil {
		log.Fatal("Failed to initialize application database:", err)
	}
	retentionOptions, err := messageretention.LoadOptions(os.Getenv)
	if err != nil {
		log.Fatal("Invalid message retention configuration: ", err)
	}
	go runMessageRetention(retentionOptions)
	storageSvc := initializeStorage()

	// Initialize Image service

	// Seed only an explicitly configured development account before deriving
	// MQTT scopes from operators. No source-controlled seed file or default
	// credential is accepted by the deployable backend.
	if os.Getenv("GIN_MODE") != "release" {
		if err := database.SeedDevUser(); err != nil {
			log.Println("Warning: Development account seed disabled:", err)
		}
	}

	// 5. Initialize Messaging (MQTT)
	deviceCommandTTL, err := deviceoutbox.ParseTTL(os.Getenv("DEVICE_COMMAND_TTL"))
	if err != nil {
		log.Fatal("Invalid DEVICE_COMMAND_TTL: ", err)
	}
	if err := deviceoutbox.Configure(database.DB, func(ctx context.Context, topic string, payload []byte) error {
		if messaging.GlobalMQTT == nil {
			return fmt.Errorf("MQTT service unavailable")
		}
		return messaging.GlobalMQTT.PublishContext(ctx, topic, json.RawMessage(payload))
	}, deviceoutbox.Options{
		TTL:                  deviceCommandTTL,
		OnSent:               api.MarkPrintFulfillmentDispatched,
		OnFailed:             api.MarkPrintFulfillmentFailed,
		AuthorizeMaintenance: api.AuthorizeStationMaintenance,
	}); err != nil {
		log.Fatal("Failed to configure device command outbox:", err)
	}
	if err := deviceoutbox.RegisterReconnectFlush(messaging.RegisterOnConnectHandler, func(err error) {
		log.Printf("Device command outbox reconnect flush failed: %v", err)
	}); err != nil {
		log.Fatal("Failed to register device command outbox reconnect handler:", err)
	}

	if err := messaging.InitMQTT(); err != nil {
		log.Fatal("Failed to configure MQTT:", err)
	}
	defer messaging.GlobalMQTT.Close()
	go func() {
		if err := deviceoutbox.RunFlusher(
			context.Background(), deviceoutbox.DefaultFlushInterval,
			deviceoutbox.DefaultFlushBatchSize,
			func(err error) {
				log.Printf("Device command outbox periodic flush deferred: %v", err)
			}); err != nil {
			log.Printf("Device command outbox flusher stopped: %v", err)
		}
	}()
	if err := api.StartStationStatusConsumer(); err != nil {
		log.Printf("Warning: failed to configure MQTT status consumer: %v", err)
	}

	// Initialize Handlers
	imageHandler := api.NewImageHandler(storageSvc)
	mediaPackageHandler := api.NewMediaPackageHandler(storageSvc)
	softwareUploadHandler := api.NewSoftwareUploadHandler(storageSvc)
	shareLinkHandler := api.NewShareLinkHandler(storageSvc)
	api.SetPrintJobDownloadStorage(storageSvc)
	api.SetPhotoDeliveryStorage(storageSvc)
	api.SetOperationAttachmentStorage(storageSvc)
	paymentSvc := payment.NewService()
	paymentHandler := api.NewPaymentHandler(paymentSvc)
	customerAuthenticator := api.NewEnvCustomerAuthenticator()
	customerHandler := api.NewCustomerHandler(customeridentity.New(database.DB, nil), customerAuthenticator, storageSvc)
	fieldWechatHandler := api.NewFieldWechatHandler(customerAuthenticator)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if err := customerHandler.ProcessPendingPayments(100); err != nil {
				log.Printf("Customer payment processor deferred: %v", err)
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if err := api.SyncAllOperationAlerts(); err != nil {
				log.Printf("Operation alert evaluator deferred: %v", err)
			}
		}
	}()

	// Initialize Gin router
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
		flowieReady := flowieManagementConfigReady()
		mqttReady := messaging.GlobalMQTT.IsReady()
		status, body := readinessStatusDetailed(databaseReady, storageReady, flowieReady, mqttReady)
		body["checks"].(gin.H)["mqtt"] = map[string]string{"status": messaging.GlobalMQTT.ReadinessStatus()}
		c.JSON(status, body)
	})

	r.GET("/s/:token", shareLinkHandler.ResolveShareLink)

	// API routes
	apiGroup := r.Group("/api")
	{
		apiGroup.GET("/ws", api.HandleRealtimeWebSocket)

		// Auth routes
		auth := apiGroup.Group("/auth")
		{
			auth.POST("/register", api.Register)
			auth.POST("/login", api.Login)
			auth.POST("/payment-access", api.PaymentAccessLogin)
			auth.POST("/logout", api.AuthMiddleware(), api.Logout)
			auth.GET("/me", api.AuthMiddleware(), api.GetCurrentUser)
			auth.GET("/mqtt-credentials", api.AuthMiddleware(), api.GetCurrentUserMQTTCredentials)
			auth.PATCH("/profile", api.AuthMiddleware(), api.UpdateProfile)
			auth.PATCH("/password", api.AuthMiddleware(), api.ChangePassword)
			auth.GET("/analytics", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), api.GetAnalytics)
			auth.GET("/dealer-overview", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant", "super_admin"), api.GetDealerOverview)
			auth.GET("/users", api.AuthMiddleware(), api.AdminMiddleware(), api.ListUsers)
			auth.GET("/users/:id/mqtt-credentials", api.AuthMiddleware(), api.AdminMiddleware(), api.GetUserMQTTToken)
			auth.POST("/users", api.AuthMiddleware(), api.AdminMiddleware(), api.CreateUser)
			auth.PATCH("/users/:id", api.AuthMiddleware(), api.AdminMiddleware(), api.UpdateUser)
			auth.DELETE("/users/:id", api.AuthMiddleware(), api.AdminMiddleware(), api.DeleteUser)
			auth.POST("/users/:id/sync-principals", api.AuthMiddleware(), api.AdminMiddleware(), api.SyncUserPrincipals)
			auth.DELETE("/users/:id/principals", api.AuthMiddleware(), api.AdminMiddleware(), api.DeleteUserPrincipals)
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

		// Customer mini-program routes. These use opaque bearer sessions and are
		// deliberately separate from operator JWT authentication.
		customer := apiGroup.Group("/customer")
		{
			customer.GET("/config", customerHandler.Config)
			customer.POST("/login", customerHandler.Login)
			customer.GET("/me", customerHandler.Authenticate(), customerHandler.Me)
			customer.POST("/logout", customerHandler.Authenticate(), customerHandler.Logout)
			customer.POST("/operator/claims", api.AuthMiddleware(), api.RoleMiddleware("user", "admin", "super_admin"), customerHandler.IssueClaim)
			customer.POST("/claims", customerHandler.Authenticate(), customerHandler.Claim)
			customer.GET("/albums", customerHandler.Authenticate(), customerHandler.Albums)
			customer.GET("/albums/:id", customerHandler.Authenticate(), customerHandler.Album)
			customer.GET("/albums/:id/photos/:index", customerHandler.Authenticate(), customerHandler.Photo)
			customer.POST("/links", customerHandler.Authenticate(), customerHandler.CreateAccountLink)
			customer.POST("/links/join", customerHandler.Authenticate(), customerHandler.JoinAccountLink)
			customer.GET("/links/:id", customerHandler.Authenticate(), customerHandler.GetAccountLink)
			customer.POST("/links/:id/confirm", customerHandler.Authenticate(), customerHandler.ConfirmAccountLink)
			customer.POST("/operator/printer-codes", api.AuthMiddleware(), api.RoleMiddleware("admin"), customerHandler.IssuePrinterCode)
			customer.GET("/printers/resolve", customerHandler.Authenticate(), customerHandler.ResolvePrinter)
			customer.GET("/printers/:token", customerHandler.Authenticate(), customerHandler.Printer)
			customer.POST("/printers/:token/print", customerHandler.Authenticate(), customerHandler.Print)
		}

		// Field operators may authenticate with wx.login after the server has
		// verified and bound their WeChat identity to an existing staff account.
		fieldAuth := apiGroup.Group("/tenant/field")
		fieldAuth.POST("/wechat-login", fieldWechatHandler.Login)
		fieldAuth.POST("/alipay-login", fieldWechatHandler.AlipayLogin)
		fieldBinding := apiGroup.Group("/tenant/field/wechat-bindings")
		fieldBinding.Use(api.AuthMiddleware(), api.RoleMiddleware("admin", "super_admin"))
		fieldBinding.GET("", fieldWechatHandler.ListBindings)
		fieldBinding.POST("/:id/approve", fieldWechatHandler.Approve)
		fieldBinding.POST("/:id/reject", fieldWechatHandler.Reject)

		// Tenant routes (Distributor Management)
		tenant := apiGroup.Group("/tenant")
		{
			tenant.GET("/info/:slug", api.GetPublicTenantInfo)
			tenant.GET("/gallery/:slug", api.GetPublicGallery)
			tenant.POST("/gallery/:slug/delivery-address", api.SubmitPublicDeliveryAddress)
			tenant.POST("/gallery/:slug/cancel-payment/:id", paymentHandler.ClosePublicGalleryPayment)

			// Field operations routes. These are deliberately separate from the
			// administrator workspace so printer-store staff can maintain devices
			// without receiving access to billing, configuration, or user management.
			field := tenant.Group("/field")
			field.Use(api.AuthMiddleware(), api.RoleMiddleware("admin", "super_admin", "printer_store", "operations"))
			field.Use(func(c *gin.Context) {
				c.Set("principal_role", c.GetString("user_role"))
				c.Set("frame.field.qr_required", true)
				// Field staff share tenant-scoped handler implementations without widening legacy admin routes.
				if c.GetString("user_role") == "printer_store" || c.GetString("user_role") == "operations" {
					c.Set("user_role", "admin")
				}
				c.Next()
			})
			{
				field.GET("/artifacts/access", api.MiniArtifactAccess)
				field.GET("/operations", api.PermissionMiddleware("operations", false), api.ListOperations)
				field.GET("/operations/notifications", api.PermissionMiddleware("operations", false), api.ListOperationNotifications)
				field.GET("/service", api.PermissionMiddleware("supplies", false), api.ListServiceRecords)
				field.GET("/service/devices/:id", api.PermissionMiddleware("supplies", false), api.ListServiceRecords)
				field.POST("/service/warranties", api.PermissionMiddleware("supplies", true), api.SaveServiceWarranty)
				field.POST("/service/requests", api.PermissionMiddleware("supplies", true), api.CreateServiceRequest)
				field.PATCH("/service/requests/:id/status", api.PermissionMiddleware("supplies", true), api.UpdateServiceRequestStatus)
				field.POST("/service/tickets", api.PermissionMiddleware("supplies", true), api.LinkServiceTicket)
				field.GET("/operations/tickets/:id", api.GetOperationTicket)
				field.POST("/operations/tickets", api.CreateOperationTicket)
				field.PATCH("/operations/tickets/:id/status", api.UpdateOperationTicketStatus)
				field.PATCH("/operations/tickets/:id/assignee", api.AssignOperationTicket)
				field.GET("/supplies", api.PermissionMiddleware("supplies", false), api.ListSupplyRecords)
				field.POST("/supplies/devices/:id/:action", api.PermissionMiddleware("supplies", true), api.SaveSupplyLoad)
				field.GET("/stations/:id/lifecycle", api.GetDeviceLifecycle)
				field.POST("/stations/:id/lifecycle/:action", api.UpdateDeviceLifecycle)
				field.GET("/stations/:id/maintenance", api.PermissionMiddleware("devices", false), api.GetStationMaintenance)
				field.GET("/stations/:id/maintenance/history", api.PermissionMiddleware("devices", false), api.GetStationMaintenanceHistory)
				field.POST("/stations/:id/maintenance", api.PermissionMiddleware("operations", true), mediaPackageHandler.SendStationMaintenance)
			}

			// Operator Admin routes (Disty managing their own operator)
			admin := tenant.Group("")
			admin.Use(api.AuthMiddleware(), api.AdminMiddleware())
			{
				admin.GET("/settings", api.GetTenantSettings)
				admin.GET("/permissions", api.RoleMiddleware("admin", "super_admin"), api.GetPermissions)
				admin.PUT("/permissions", api.RoleMiddleware("admin", "super_admin"), api.SavePermissions)
				admin.GET("/alert-rules", api.RoleMiddleware("admin", "super_admin"), api.ListAlertRules)
				admin.POST("/alert-rules", api.RoleMiddleware("admin", "super_admin"), api.SaveAlertRule)
				admin.PUT("/alert-rules/:id", api.RoleMiddleware("admin", "super_admin"), api.UpdateAlertRule)
				admin.DELETE("/alert-rules/:id", api.RoleMiddleware("admin", "super_admin"), api.DeleteAlertRule)
				admin.GET("/mini-artifacts/access", api.MiniArtifactAccess)
				admin.PUT("/settings", api.UpdateTenantSettings)
				admin.GET("/operations", api.RoleMiddleware("admin", "super_admin"), api.ListOperations)
				admin.GET("/operations/notifications", api.RoleMiddleware("admin", "super_admin"), api.ListOperationNotifications)
				admin.GET("/operations/tickets/:id", api.RoleMiddleware("admin", "super_admin"), api.GetOperationTicket)
				admin.POST("/operations/tickets", api.RoleMiddleware("admin", "super_admin"), api.CreateOperationTicket)
				admin.PATCH("/operations/tickets/:id/status", api.RoleMiddleware("admin", "super_admin"), api.UpdateOperationTicketStatus)
				admin.PATCH("/operations/tickets/:id/assignee", api.RoleMiddleware("admin", "super_admin"), api.AssignOperationTicket)
				admin.POST("/operations/tickets/:id/notes", api.RoleMiddleware("admin", "super_admin"), api.AddOperationTicketNote)
				admin.POST("/operations/tickets/:id/attachments", api.RoleMiddleware("admin", "super_admin"), api.AddOperationTicketAttachment)
				admin.POST("/operations/tickets/:id/attachments/:attachment_id/complete", api.RoleMiddleware("admin", "super_admin"), api.CompleteOperationTicketAttachment)
				admin.GET("/operations/attachments/:id", api.RoleMiddleware("admin", "super_admin"), api.GetOperationAttachment)
				admin.POST("/operations/notifications/:id/read", api.RoleMiddleware("admin", "super_admin"), api.ReadOperationNotification)
				admin.PATCH("/operations/alerts/:id/acknowledge", api.RoleMiddleware("admin", "super_admin"), api.AcknowledgeOperationAlert)
				admin.PATCH("/operations/alerts/:id/silence", api.RoleMiddleware("admin", "super_admin"), api.SilenceOperationAlert)
				admin.PUT("/operations/settings", api.RoleMiddleware("admin", "super_admin"), api.UpdateOperationSettings)
				admin.GET("/service", api.RoleMiddleware("admin", "super_admin"), api.ListServiceRecords)
				admin.GET("/service/devices/:id", api.RoleMiddleware("admin", "super_admin"), api.ListServiceRecords)
				admin.POST("/service/warranties", api.RoleMiddleware("admin", "super_admin"), api.SaveServiceWarranty)
				admin.POST("/service/requests", api.RoleMiddleware("admin", "super_admin"), api.CreateServiceRequest)
				admin.PATCH("/service/requests/:id/status", api.RoleMiddleware("admin", "super_admin"), api.UpdateServiceRequestStatus)
				admin.POST("/service/tickets", api.RoleMiddleware("admin", "super_admin"), api.LinkServiceTicket)
				admin.GET("/supplies", api.RoleMiddleware("admin", "super_admin"), api.ListSupplyRecords)
				admin.POST("/supplies/profiles", api.RoleMiddleware("admin", "super_admin"), api.SaveSupplyProfile)
				admin.POST("/supplies/stock", api.RoleMiddleware("admin", "super_admin"), api.AdjustSupplyStock)
				admin.POST("/supplies/devices/:id/:action", api.RoleMiddleware("admin", "super_admin"), api.SaveSupplyLoad)
				admin.GET("/stations/:id/lifecycle", api.RoleMiddleware("admin", "super_admin"), api.GetDeviceLifecycle)
				admin.POST("/stations/:id/lifecycle/:action", api.RoleMiddleware("admin", "super_admin"), api.UpdateDeviceLifecycle)
				admin.GET("/photo-collections", api.RoleMiddleware("admin", "super_admin"), imageHandler.ListPhotoCollections)
				admin.GET("/photo-collections/:id/images", api.RoleMiddleware("admin", "super_admin"), imageHandler.GetPhotoCollectionImages)
				admin.GET("/photo-delivery", api.RoleMiddleware("admin", "super_admin"), api.ListPhotoDeliveryCollections)
				admin.GET("/photo-delivery/policy", api.RoleMiddleware("admin", "super_admin"), api.GetPhotoDeliveryPolicy)
				admin.PUT("/photo-delivery/policy", api.RoleMiddleware("admin", "super_admin"), api.UpdatePhotoDeliveryPolicy)
				admin.POST("/photo-delivery/:id/hold", api.RoleMiddleware("admin", "super_admin"), api.UpdatePhotoDeliveryHold)
				admin.POST("/photo-delivery/:id/cleanup", api.RoleMiddleware("admin", "super_admin"), api.CleanupPhotoDeliveryCollection)
				admin.GET("/photo-delivery/:id", api.RoleMiddleware("admin", "super_admin"), api.GetPhotoDeliveryCollection)
				admin.GET("/configuration", api.RoleMiddleware("admin", "super_admin"), api.ListConfiguration)
				admin.POST("/configuration/drafts", api.RoleMiddleware("admin", "super_admin"), api.SaveConfigurationDraft)
				admin.GET("/configuration/drafts/:id/preview", api.RoleMiddleware("admin", "super_admin"), api.PreviewConfigurationDraft)
				admin.POST("/configuration/drafts/:id/publish", api.RoleMiddleware("admin", "super_admin"), api.PublishConfigurationDraft)
				admin.POST("/configuration/deployments/:id/retry", api.RoleMiddleware("admin", "super_admin"), api.RetryConfigurationDeployment)
				admin.POST("/configuration/deployments/:id/rollback", api.RoleMiddleware("admin", "super_admin"), api.RollbackConfigurationDeployment)

				// The existing tenant path remains an alias for one platform-wide RustFS configuration.
				admin.GET("/storage-settings", api.SuperAdminMiddleware(), api.GetStorageSettings)
				admin.PUT("/storage-settings", api.SuperAdminMiddleware(), api.SaveStorageSettings)
				admin.POST("/storage-settings/check", api.SuperAdminMiddleware(), api.CheckStorageSettings)
				admin.POST("/storage-settings/sync", api.SuperAdminMiddleware(), api.SyncStorageAccounts)
				// Station management
				admin.GET("/device-models", api.SuperAdminMiddleware(), api.ListDeviceModels)
				admin.GET("/stations/models", api.ListDeviceModels)
				admin.GET("/stations/locations", api.ListStationLocations)
				admin.PUT("/device-models/:code", api.SuperAdminMiddleware(), api.SaveDeviceModel)
				admin.GET("/software-uploads", softwareUploadHandler.List)
				admin.POST("/software-uploads", softwareUploadHandler.Start)
				admin.POST("/software-uploads/:id/complete", softwareUploadHandler.Complete)
				admin.GET("/software-uploads/:id/download-url", softwareUploadHandler.DownloadURL)
				admin.GET("/stations", api.ListStations)
				admin.GET("/stations/:id", api.GetStation)
				admin.GET("/stations/:id/data", api.GetStationData)
				admin.GET("/stations/:id/mqtt-credentials", api.GetStationMQTTCredentials)
				admin.GET("/stations/:id/field-qr", api.RoleMiddleware("admin", "super_admin"), api.GetStationFieldQR)
				admin.GET("/stations/:id/field-qr/image", api.RoleMiddleware("admin", "super_admin"), api.GetStationFieldQRImage)
				admin.GET("/printer/devices/:id/field-qr", api.RoleMiddleware("admin", "super_admin"), api.GetPrinterFieldQR)
				admin.GET("/stations/:id/print-settings", api.GetStationPrintSettings)
				admin.POST("/stations", api.CreateStation)
				admin.PUT("/stations/:id", api.UpdateStation)
				admin.PUT("/stations/:id/print-settings", api.UpdateStationPrintSettings)
				admin.DELETE("/stations/:id", api.DeleteStation)
				admin.POST("/stations/:id/command", api.SendStationCommand)
				admin.GET("/stations/:id/maintenance", api.PermissionMiddleware("devices", false), api.GetStationMaintenance)
				admin.GET("/stations/:id/maintenance/history", api.PermissionMiddleware("devices", false), api.GetStationMaintenanceHistory)
				admin.POST("/stations/:id/maintenance", api.PermissionMiddleware("devices", true), mediaPackageHandler.SendStationMaintenance)
				admin.GET("/stations/:id/commands/:operation_id", api.GetStationCommandResult)
				admin.POST("/stations/commands/broadcast", api.BroadcastStationCommand)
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
		printerPublic := apiGroup.Group("/printer")
		{
			printerPublic.GET("/jobs/:id/download", api.DownloadPrintJob)
		}

		mediaPackages := apiGroup.Group("/media-packages")
		mediaPackages.Use(api.AuthMiddleware())
		{
			mediaPackages.GET("", api.RoleMiddleware("admin"), mediaPackageHandler.ListMediaPackages)
			mediaPackages.GET("/dispatches", api.RoleMiddleware("admin"), mediaPackageHandler.ListMediaPackageDispatches)
			mediaPackages.GET("/:id/preview", api.RoleMiddleware("admin"), mediaPackageHandler.PreviewMediaPackage)
			mediaPackages.GET("/:id/admin-download-url", api.RoleMiddleware("admin"), mediaPackageHandler.GetMediaPackageAdminDownloadURL)
			mediaPackages.GET("/:id/admin-download", api.RoleMiddleware("admin"), mediaPackageHandler.DownloadMediaPackageForAdmin)
			mediaPackages.POST("", api.RoleMiddleware("admin", "network_node"), mediaPackageHandler.CreateMediaPackage)
			mediaPackages.POST("/upload-session", api.RoleMiddleware("admin"), mediaPackageHandler.StartMediaPackageUploadSession)
			mediaPackages.POST("/upload-session/:asset_id/complete", api.RoleMiddleware("admin"), mediaPackageHandler.CompleteMediaPackageUploadSession)
			mediaPackages.GET("/:id", api.RoleMiddleware("admin"), mediaPackageHandler.GetMediaPackage)
			mediaPackages.PUT("/:id", api.RoleMiddleware("admin"), mediaPackageHandler.UpdateMediaPackage)
			mediaPackages.DELETE("/:id", api.RoleMiddleware("admin"), mediaPackageHandler.DeleteMediaPackage)
			mediaPackages.POST("/:id/publish", api.RoleMiddleware("admin"), mediaPackageHandler.PublishMediaPackage)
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

		mqttTraces := apiGroup.Group("/mqtt/traces")
		mqttTraces.Use(api.AuthMiddleware(), api.TenantAdminMiddleware())
		{
			mqttTraces.GET("", api.ListDeviceTopicTraces)
		}

		mqttServiceAccount := apiGroup.Group("/mqtt/service-account")
		mqttServiceAccount.Use(api.AuthMiddleware(), api.SuperAdminMiddleware())
		{
			mqttServiceAccount.GET("", api.GetMQTTServiceAccountStatus)
			mqttServiceAccount.PUT("/broker", api.UpdateMQTTBroker)
			mqttServiceAccount.PUT("/config", api.UpdateFlowieManagementConfig)
			mqttServiceAccount.POST("/sync", api.SyncMQTTServiceAccount)
			mqttServiceAccount.POST("/reconnect", api.ReconnectMQTTService)
			mqttServiceAccount.GET("/policy", api.GetMQTTServiceAccountPolicy)
			mqttServiceAccount.PUT("/policy", api.UpdateMQTTServiceAccountPolicy)
			mqttServiceAccount.POST("/policy/dry-run", api.DryRunMQTTServiceAccountPolicy)
			mqttServiceAccount.GET("/acl-template", api.GetMQTTDeviceACLTemplate)
			mqttServiceAccount.PUT("/acl-template", api.UpdateMQTTDeviceACLTemplate)
			mqttServiceAccount.POST("/acl-template/dry-run", api.DryRunMQTTDeviceACLTemplate)
			mqttServiceAccount.POST("/acl-template/sync", api.SyncMQTTDeviceACLTemplate)
		}

		// Order routes (Printing)
		orders := apiGroup.Group("/orders")
		orders.Use(api.AuthMiddleware())
		{
			orders.GET("", api.RoleMiddleware("user", "admin", "printer_store"), api.ListPrintOrders)
			orders.GET("/stores", api.RoleMiddleware("user", "admin", "accountant"), api.ListPrinterStores)
			orders.GET("/:id/items/:imageId/view-url", api.RoleMiddleware("user", "admin", "printer_store"), imageHandler.GetOrderImageViewURL)
			orders.GET("/:id", api.RoleMiddleware("user", "admin", "printer_store"), api.GetPrintOrder)
			orders.PUT("/:id/status", api.RoleMiddleware("admin", "printer_store"), api.UpdatePrintOrderStatus)
		}

		printer := apiGroup.Group("/printer")
		printer.Use(api.AuthMiddleware())
		{
			printer.GET("/devices", api.RoleMiddleware("admin", "printer_store"), api.ListPrinterDevices)
			printer.POST("/devices", api.RoleMiddleware("admin", "printer_store"), api.CreatePrinterDevice)
			printer.PUT("/devices/:id", api.RoleMiddleware("admin", "printer_store"), api.UpdatePrinterDevice)
			printer.DELETE("/devices/:id", api.RoleMiddleware("admin", "printer_store"), api.DeletePrinterDevice)
			printer.POST("/devices/:id/heartbeat", api.RoleMiddleware("admin", "printer_store"), api.HeartbeatPrinterDevice)
			printer.GET("/jobs", api.RoleMiddleware("admin", "printer_store"), api.ListPrintJobs)
			printer.POST("/jobs/claim", api.RoleMiddleware("admin", "printer_store"), api.ClaimPrintJob)
			printer.PUT("/jobs/:id/status", api.RoleMiddleware("admin", "printer_store"), api.UpdatePrintJobStatus)
			printer.POST("/jobs/:id/release", api.RoleMiddleware("admin", "printer_store"), api.ReleasePrintJob)
			printer.PUT("/jobs/:id/device", api.RoleMiddleware("admin", "printer_store"), api.AssignPrintJobPrinterDevice)
		}

		// Payment routes
		payments := apiGroup.Group("/payments")
		{
			payments.POST("/auth-login-sessions/:id/start", paymentHandler.StartAuthLoginSession)
			payments.GET("/auth-login-sessions/:id/status", paymentHandler.GetAuthLoginSessionStatus)
			payments.GET("/:id/status", api.AuthMiddleware(), paymentHandler.CheckPaymentStatus)
			payments.GET("/auth-login-url", api.AuthMiddleware(), api.RoleMiddleware("admin", "printer_store"), paymentHandler.CreateAuthLoginURL)
			payments.GET("/webhook/wechat", paymentHandler.WechatWebhookProbe)
			payments.HEAD("/webhook/wechat", paymentHandler.WechatWebhookProbe)
			payments.POST("/webhook/wechat", paymentHandler.WechatWebhook)
			payments.GET("/webhook/alipay", paymentHandler.AlipayWebhookProbe)
			payments.HEAD("/webhook/alipay", paymentHandler.AlipayWebhookProbe)
			payments.POST("/webhook/alipay", paymentHandler.AlipayWebhook)
			payments.GET("/webhook/paypal", paymentHandler.PaypalWebhookProbe)
			payments.HEAD("/webhook/paypal", paymentHandler.PaypalWebhookProbe)
			payments.POST("/webhook/paypal", paymentHandler.PaypalWebhook)
			payments.POST("/:id/paypal/capture", paymentHandler.CapturePaypalPayment)
			payments.POST("/:id/close", api.AuthMiddleware(), api.RoleMiddleware("user", "admin"), paymentHandler.ClosePayment)
			payments.POST("/:id/refund", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.RefundPayment)
			payments.GET("/:id/refund-status", api.AuthMiddleware(), paymentHandler.CheckRefundStatus)
			payments.POST("/:id/refund-requests", api.AuthMiddleware(), api.RoleMiddleware("user", "admin"), paymentHandler.CreateRefundRequest)
			payments.POST("/:id/reconcile", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.ReconcilePayment)
			payments.GET("/refund-requests", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.ListRefundRequests)
			payments.POST("/refund-requests/:id/review", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.ReviewRefundRequest)
			payments.POST("/refund-requests/:id/compensate", api.AuthMiddleware(), api.RoleMiddleware("admin", "super_admin"), paymentHandler.CreateCompensationPrint)
			payments.GET("/bills/download-url", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.GetBillDownloadURL)
			payments.POST("/payouts", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.CreatePayout)
			payments.GET("/payouts/status", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.GetPayoutStatus)
			payments.POST("/:id/split", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.RequestSplit)
			payments.GET("/:id/split-status", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.QuerySplitStatus)
			payments.POST("/:id/split-return", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.ReturnSplit)
			payments.GET("/:id/split-return-status", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.QuerySplitReturnStatus)
			payments.POST("/:id/split-unfreeze", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.UnfreezeSplit)
			payments.GET("/:id/split-unsplit-amount", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.QuerySplitUnsplitAmount)
			payments.GET("/split-history", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.GetSplitHistory)
			payments.GET("/partners", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.ListPartners)
			payments.GET("/partners/relations", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.QueryPartnerRelations)
			payments.GET("/partners/rate", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant"), paymentHandler.QueryPartnerRate)
			payments.POST("/partners/register", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.RegisterPartner)
			payments.POST("/partners/unregister", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.UnregisterPartner)

			// Payment Configs (tenant merchant setup managed by tenant admin)
			payments.GET("/configs", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.GetPaymentConfigs)
			payments.PATCH("/configs", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.UpdatePaymentConfig)
			payments.GET("/options", api.AuthMiddleware(), paymentHandler.GetAvailablePaymentMethods)

			// Payment History
			payments.GET("/history", api.AuthMiddleware(), paymentHandler.ListUserPaymentHistory)
			payments.GET("/history/tenant", api.AuthMiddleware(), api.RoleMiddleware("admin", "accountant", "super_admin"), paymentHandler.ListTenantPaymentHistory)
			payments.GET("/operations/system", api.AuthMiddleware(), api.SuperAdminMiddleware(), paymentHandler.GetSystemPaymentOperations)
			payments.GET("/operations/tenant", api.AuthMiddleware(), api.RoleMiddleware("admin"), paymentHandler.GetTenantPaymentOperations)
		}
	}
	installVersionedAPIAlias(r)

	// Start server. 默认只监听回环地址，后端 API 不直接暴露公网，仅由本机 nginx 反代访问。
	// 需要覆盖时显式设置 BACKEND_LISTEN_HOST（例如 0.0.0.0）。
	port := os.Getenv("PORT")
	if port == "" {
		port = "8081"
	}
	listenHost := os.Getenv("BACKEND_LISTEN_HOST")
	if listenHost == "" {
		listenHost = "127.0.0.1"
	}

	log.Printf("Server starting on %s:%s", listenHost, port)
	if err := r.Run(net.JoinHostPort(listenHost, port)); err != nil {
		log.Fatal("Failed to start server:", err)
	}
}
