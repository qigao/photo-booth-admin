package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type fakeCustomerAuthenticator struct{}

func (fakeCustomerAuthenticator) Configured(provider string) bool {
	return provider == customeridentity.ProviderWechat
}

func (fakeCustomerAuthenticator) Exchange(_ context.Context, provider, code string) (VerifiedCustomerIdentity, error) {
	return VerifiedCustomerIdentity{Provider: provider, AppID: "test-app", Subject: "subject-" + code}, nil
}

func newCustomerAPIHandler(t *testing.T) *CustomerHandler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:customer-api-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.CustomerAccount{}, &models.CustomerPlatformIdentity{}, &models.CustomerSession{}))
	return NewCustomerHandler(customeridentity.New(db, nil), fakeCustomerAuthenticator{})
}

func TestCustomerLoginSessionAndLogoutUseBearerContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newCustomerAPIHandler(t)
	r := gin.New()
	r.GET("/api/customer/config", handler.Config)
	r.POST("/api/customer/login", handler.Login)
	r.GET("/api/customer/me", handler.Authenticate(), handler.Me)
	r.POST("/api/customer/logout", handler.Authenticate(), handler.Logout)

	config := httptest.NewRecorder()
	r.ServeHTTP(config, httptest.NewRequest(http.MethodGet, "/api/customer/config", nil))
	require.Equal(t, http.StatusOK, config.Code)
	var configBody map[string]any
	require.NoError(t, json.Unmarshal(config.Body.Bytes(), &configBody))
	require.Equal(t, true, configBody["providers"].(map[string]any)[customeridentity.ProviderWechat])
	require.Equal(t, false, configBody["providers"].(map[string]any)[customeridentity.ProviderAlipay])
	require.Equal(t, "provider_qr", configBody["paymentMode"])
	require.Equal(t, true, configBody["paymentBeforeLogin"])
	require.Equal(t, "verified_webhook", configBody["paymentBinding"])

	login := httptest.NewRecorder()
	r.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/customer/login", jsonBody(`{"provider":"wechat","code":"one"}`)))
	require.Equal(t, http.StatusOK, login.Code)
	var loginBody struct {
		Token      string `json:"token"`
		CustomerID string `json:"customerId"`
	}
	require.NoError(t, json.Unmarshal(login.Body.Bytes(), &loginBody))
	require.Len(t, loginBody.Token, 43)
	require.NotEmpty(t, loginBody.CustomerID)

	me := httptest.NewRecorder()
	meRequest := httptest.NewRequest(http.MethodGet, "/api/customer/me", nil)
	meRequest.Header.Set("Authorization", "Bearer "+loginBody.Token)
	r.ServeHTTP(me, meRequest)
	require.Equal(t, http.StatusOK, me.Code)
	require.Contains(t, me.Body.String(), loginBody.CustomerID)

	logout := httptest.NewRecorder()
	logoutRequest := httptest.NewRequest(http.MethodPost, "/api/customer/logout", jsonBody(`{}`))
	logoutRequest.Header.Set("Authorization", "Bearer "+loginBody.Token)
	r.ServeHTTP(logout, logoutRequest)
	require.Equal(t, http.StatusNoContent, logout.Code)

	afterLogout := httptest.NewRecorder()
	requestAfterLogout := httptest.NewRequest(http.MethodGet, "/api/customer/me", nil)
	requestAfterLogout.Header.Set("Authorization", "Bearer "+loginBody.Token)
	r.ServeHTTP(afterLogout, requestAfterLogout)
	require.Equal(t, http.StatusUnauthorized, afterLogout.Code)
}

func TestWechatCustomerAuthenticatorExchangesCodeWithoutReturningSessionKey(t *testing.T) {
	var received url.Values
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"openid":"openid-1","session_key":"do-not-forward"}`))
	}))
	defer provider.Close()

	auth := newCustomerAuthenticator(map[string]string{
		"FRAME_WECHAT_APP_ID":     "mini-app",
		"FRAME_WECHAT_APP_SECRET": "server-secret",
	}, provider.Client(), provider.URL)
	require.True(t, auth.Configured("wechat"))

	identity, err := auth.Exchange(context.Background(), "wechat", "login-code")
	require.NoError(t, err)
	require.Equal(t, VerifiedCustomerIdentity{Provider: "wechat", AppID: "mini-app", Subject: "openid-1"}, identity)
	require.Equal(t, "mini-app", received.Get("appid"))
	require.Equal(t, "server-secret", received.Get("secret"))
	require.Equal(t, "login-code", received.Get("js_code"))
	require.NotEqual(t, "do-not-forward", identity.Subject)
}

func TestCustomerLoginRejectsTrailingJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newCustomerAPIHandler(t)
	r := gin.New()
	r.POST("/api/customer/login", handler.Login)

	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/customer/login", jsonBody(`{"provider":"wechat","code":"one"}{}`)))
	require.Equal(t, http.StatusUnprocessableEntity, response.Code)
}

type customerTestStorage struct{}

func (customerTestStorage) Upload(context.Context, string, io.Reader, int64, string) (string, error) {
	return "", nil
}
func (customerTestStorage) Delete(context.Context, string) error { return nil }
func (customerTestStorage) GetURL(context.Context, string) (string, error) {
	return "https://cdn.example.test/photo.jpg", nil
}
func (customerTestStorage) Get(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("photo")), nil
}
func (customerTestStorage) GeneratePresignedPutURL(context.Context, string, string) (string, error) {
	return "", nil
}
func (customerTestStorage) GeneratePresignedGetURL(_ context.Context, key string) (string, error) {
	return "https://cdn.example.test/" + key, nil
}

func TestCustomerClaimListsAlbumAndSignsOnlyAssociatedPhotos(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:customer-album-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&models.Tenant{}, &models.User{}, &models.Album{}, &models.Image{}, &models.PrintOrder{}, &models.PrintOrderItem{}, &models.Payment{},
		&models.CustomerAccount{}, &models.CustomerPlatformIdentity{}, &models.CustomerSession{}, &models.CustomerAlbum{}, &models.CustomerAlbumClaim{}, &models.CustomerPaymentRequest{}, &models.PaymentLog{},
	))
	tenant := models.Tenant{ID: "tenant-customer", Name: "Customer Tenant", Slug: "customer-tenant"}
	operator := models.User{ID: "operator-customer", Email: "operator@example.test", TenantID: tenant.ID, Role: "admin"}
	album := models.Album{ID: "album-customer", Name: "Customer album", TenantID: tenant.ID, UserID: &operator.ID}
	image := models.Image{ID: "image-customer", URL: "https://origin.example/photo.jpg", StorageKey: "images/customer.jpg", TenantID: tenant.ID, UserID: operator.ID}
	order := models.PrintOrder{ID: "order-customer", UserID: operator.ID, TenantID: tenant.ID, AlbumID: album.ID, Status: "paid", TotalAmount: 12.5}
	item := models.PrintOrderItem{ID: "item-customer", PrintOrderID: order.ID, ImageID: image.ID, Quantity: 2, Size: "4x6"}
	require.NoError(t, db.Create(&tenant).Error)
	require.NoError(t, db.Create(&operator).Error)
	require.NoError(t, db.Create(&album).Error)
	require.NoError(t, db.Create(&image).Error)
	require.NoError(t, db.Create(&order).Error)
	require.NoError(t, db.Create(&item).Error)
	claimValue := strings.Repeat("c", 43)
	sum := sha256.Sum256([]byte(claimValue))
	require.NoError(t, db.Create(&models.CustomerAlbumClaim{ID: "claim-customer", TokenHash: hex.EncodeToString(sum[:]), TenantID: tenant.ID, OrderID: order.ID, IssuerID: operator.ID, ExpiresAt: time.Now().Add(time.Hour)}).Error)

	identity := customeridentity.New(db, nil)
	session, err := identity.Login("wechat", "app-id", "subject-customer")
	require.NoError(t, err)
	handler := NewCustomerHandler(identity, fakeCustomerAuthenticator{}, customerTestStorage{})
	r := gin.New()
	r.POST("/api/customer/claims", handler.Authenticate(), handler.Claim)
	r.GET("/api/customer/albums", handler.Authenticate(), handler.Albums)
	r.POST("/api/customer/albums/:id/payment", handler.Authenticate(), handler.Payment)
	r.GET("/api/customer/albums/:id/photos/:index", handler.Authenticate(), handler.Photo)

	claimResponse := httptest.NewRecorder()
	claimRequest := httptest.NewRequest(http.MethodPost, "/api/customer/claims", jsonBody(`{"token":"ccccccccccccccccccccccccccccccccccccccccccc"}`))
	claimRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(claimResponse, claimRequest)
	require.Equal(t, http.StatusOK, claimResponse.Code)
	require.Contains(t, claimResponse.Body.String(), order.ID)

	albumsResponse := httptest.NewRecorder()
	albumsRequest := httptest.NewRequest(http.MethodGet, "/api/customer/albums", nil)
	albumsRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(albumsResponse, albumsRequest)
	require.Equal(t, http.StatusOK, albumsResponse.Code)
	require.Contains(t, albumsResponse.Body.String(), `"photoCount":1`)
	require.Contains(t, albumsResponse.Body.String(), `"amountMinor":1250`)

	paymentResponse := httptest.NewRecorder()
	paymentRequest := httptest.NewRequest(http.MethodPost, "/api/customer/albums/"+order.ID+"/payment", jsonBody(`{"requestKey":"payment-key-1"}`))
	paymentRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(paymentResponse, paymentRequest)
	require.Equal(t, http.StatusOK, paymentResponse.Code)
	require.Contains(t, paymentResponse.Body.String(), `"status":"pending"`)
	var paymentBody struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(paymentResponse.Body.Bytes(), &paymentBody))
	require.NotEmpty(t, paymentBody.ID)
	repeatPayment := httptest.NewRecorder()
	repeatRequest := httptest.NewRequest(http.MethodPost, "/api/customer/albums/"+order.ID+"/payment", jsonBody(`{"requestKey":"payment-key-1"}`))
	repeatRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(repeatPayment, repeatRequest)
	require.Equal(t, http.StatusOK, repeatPayment.Code)
	var repeatPaymentBody struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(repeatPayment.Body.Bytes(), &repeatPaymentBody))
	require.Equal(t, paymentBody.ID, repeatPaymentBody.ID)
	var pendingRequest models.CustomerPaymentRequest
	require.NoError(t, db.First(&pendingRequest, "id = ?", paymentBody.ID).Error)
	require.Equal(t, "pending", pendingRequest.Status)
	var pendingPayment models.Payment
	require.NoError(t, db.Where("order_id = ?", order.ID).First(&pendingPayment).Error)
	require.Equal(t, "pending", pendingPayment.Status)
	require.NoError(t, handler.ProcessPendingPayments(10))
	var payment models.Payment
	require.NoError(t, db.Where("order_id = ?", order.ID).First(&payment).Error)
	var paymentLogs []models.PaymentLog
	require.NoError(t, db.Where("payment_id = ?", payment.ID).Find(&paymentLogs).Error)
	require.Len(t, paymentLogs, 1)
	require.Equal(t, "customer_simulated_success", paymentLogs[0].Status)

	paidAlbums := httptest.NewRecorder()
	paidAlbumsRequest := httptest.NewRequest(http.MethodGet, "/api/customer/albums", nil)
	paidAlbumsRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(paidAlbums, paidAlbumsRequest)
	require.Contains(t, paidAlbums.Body.String(), `"paid":true`)

	photoResponse := httptest.NewRecorder()
	photoRequest := httptest.NewRequest(http.MethodGet, "/api/customer/albums/"+order.ID+"/photos/0", nil)
	photoRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(photoResponse, photoRequest)
	require.Equal(t, http.StatusOK, photoResponse.Code)
	require.Contains(t, photoResponse.Body.String(), "https://cdn.example.test/images/customer.jpg")
	require.NoError(t, db.Model(&image).Updates(map[string]any{"storage_key": "", "thumbnail_storage_key": "images/thumbnail.jpg"}).Error)
	thumbnailResponse := httptest.NewRecorder()
	thumbnailRequest := httptest.NewRequest(http.MethodGet, "/api/customer/albums/"+order.ID+"/photos/0?variant=thumbnail", nil)
	thumbnailRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(thumbnailResponse, thumbnailRequest)
	require.Equal(t, http.StatusOK, thumbnailResponse.Code)
	require.Contains(t, thumbnailResponse.Body.String(), "https://cdn.example.test/images/thumbnail.jpg")
	originalResponse := httptest.NewRecorder()
	originalRequest := httptest.NewRequest(http.MethodGet, "/api/customer/albums/"+order.ID+"/photos/0?variant=pic", nil)
	originalRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(originalResponse, originalRequest)
	require.Equal(t, http.StatusNotFound, originalResponse.Code)
}

func TestCustomerPaymentProcessorPublishesReferencePaymentUpdate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:customer-payment-mqtt-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&models.Tenant{}, &models.User{}, &models.Station{}, &models.MQTTPrincipal{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentLog{}, &models.CustomerAccount{}, &models.CustomerPlatformIdentity{}, &models.CustomerSession{}, &models.CustomerAlbum{}, &models.CustomerPaymentRequest{}, &models.DeviceCommandOutbox{},
		&models.PrintOrderItem{},
	))
	originalDB := database.DB
	database.DB = db
	defer func() { database.DB = originalDB }()
	require.NoError(t, deviceoutbox.Configure(db, func(context.Context, string, []byte) error { return nil }, deviceoutbox.Options{MaxPendingCommands: 10, TTL: time.Hour}))
	tenant := models.Tenant{ID: "tenant-payment-mqtt", Name: "Payment MQTT", Slug: "payment-mqtt", RegionID: "beijing", GroupID: "payment-group"}
	operator := models.User{ID: "operator-payment-mqtt", Email: "operator-payment-mqtt@example.test", TenantID: tenant.ID, Role: "admin"}
	station := models.Station{ID: "station-payment-mqtt", Name: "Payment Station", TenantID: tenant.ID, Status: "online"}
	order := models.PrintOrder{ID: "order-payment-mqtt", UserID: operator.ID, DeviceID: station.ID, TenantID: tenant.ID, Status: "created", TotalAmount: 12.5}
	payment := models.Payment{ID: "payment-payment-mqtt", OrderID: order.ID, TenantID: tenant.ID, Provider: "wechat", Currency: "CNY", Amount: 12.5, Status: "pending"}
	identity := customeridentity.New(db, nil)
	session, err := identity.Login("wechat", "app-payment-mqtt", "subject-payment-mqtt")
	require.NoError(t, err)
	request := models.CustomerPaymentRequest{ID: "request-payment-mqtt", TenantID: tenant.ID, OrderID: order.ID, CustomerID: session.CustomerID, RequestKey: "payment-mqtt-key", Provider: "wechat", AmountMinor: 1250, Currency: "CNY", Status: "pending", ExpiresAt: time.Now().Add(time.Hour)}
	principal := models.MQTTPrincipal{ID: station.ID, TenantID: tenant.ID, OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: station.ID, Username: "station-payment-mqtt", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced}
	for _, value := range []any{&tenant, &operator, &station, &principal, &order, &payment, &request, &models.CustomerAlbum{TenantID: tenant.ID, OrderID: order.ID, CustomerID: session.CustomerID, OperatorID: operator.ID}} {
		require.NoError(t, db.Create(value).Error)
	}
	handler := NewCustomerHandler(identity, fakeCustomerAuthenticator{})
	require.NoError(t, handler.ProcessPendingPayments(10))
	var confirmed models.CustomerPaymentRequest
	require.NoError(t, db.First(&confirmed, "id = ?", request.ID).Error)
	require.Equal(t, "confirmed", confirmed.Status)
	var envelopeRecord models.DeviceCommandOutbox
	require.NoError(t, db.First(&envelopeRecord, "message_id = ?", "payment:"+payment.ID+":success").Error)
	require.Equal(t, "booth/groups/payment-group/devices/station-payment-mqtt/camera/command", envelopeRecord.Topic)
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(envelopeRecord.PayloadJSON, &envelope))
	require.Equal(t, "picimpact.payment.v1", envelope["schema"])
	require.Equal(t, "payment_update", envelope["type"])
	payload := envelope["payload"].(map[string]any)
	require.Equal(t, payment.ID, payload["payment_id"])
	require.Equal(t, order.ID, payload["order_id"])
	require.Equal(t, "success", payload["status"])
}

func TestOperatorCanIssueOneExpiringAlbumClaimPerOrder(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:customer-operator-claim-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Album{}, &models.PrintOrder{}, &models.CustomerAccount{}, &models.CustomerAlbumClaim{}, &models.CustomerAlbum{}))
	operator := models.User{ID: "operator-claim", Email: "operator-claim@example.test", TenantID: "tenant-claim", Role: "admin"}
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-claim", Name: "Claims", Slug: "claims"}).Error)
	require.NoError(t, db.Create(&operator).Error)
	require.NoError(t, db.Create(&models.Album{ID: "album-claim", Name: "Claim album", TenantID: operator.TenantID, UserID: &operator.ID}).Error)
	require.NoError(t, db.Create(&models.PrintOrder{ID: "order-claim", UserID: operator.ID, TenantID: operator.TenantID, AlbumID: "album-claim", Status: "created"}).Error)
	handler := NewCustomerHandler(customeridentity.New(db, nil), fakeCustomerAuthenticator{})
	r := gin.New()
	r.POST("/api/customer/operator/claims", func(c *gin.Context) {
		c.Set("user_id", operator.ID)
		c.Set("user_role", operator.Role)
		c.Set("tenant_id", operator.TenantID)
		handler.IssueClaim(c)
	})

	first := httptest.NewRecorder()
	r.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/api/customer/operator/claims", jsonBody(`{"orderId":"order-claim"}`)))
	require.Equal(t, http.StatusOK, first.Code)
	var firstBody struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &firstBody))
	require.Len(t, firstBody.Token, 43)

	second := httptest.NewRecorder()
	r.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/api/customer/operator/claims", jsonBody(`{"orderId":"order-claim"}`)))
	require.Equal(t, http.StatusOK, second.Code)
	var pending int64
	require.NoError(t, db.Model(&models.CustomerAlbumClaim{}).Where("order_id = ? AND consumed_by IS NULL", "order-claim").Count(&pending).Error)
	require.Equal(t, int64(1), pending)
}

func TestCustomerAccountLinkRoutesRequireExplicitConfirmation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:customer-link-api-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.CustomerAccount{}, &models.CustomerPlatformIdentity{}, &models.CustomerSession{}, &models.CustomerAccountLink{}, &models.CustomerAlbum{}, &models.CustomerAlbumClaim{}))
	identity := customeridentity.New(db, nil)
	first, err := identity.Login("wechat", "wechat-app", "link-first")
	require.NoError(t, err)
	second, err := identity.Login("alipay", "alipay-app", "link-second")
	require.NoError(t, err)
	handler := NewCustomerHandler(identity, fakeCustomerAuthenticator{})
	r := gin.New()
	r.POST("/api/customer/links", handler.Authenticate(), handler.CreateAccountLink)
	r.POST("/api/customer/links/join", handler.Authenticate(), handler.JoinAccountLink)
	r.GET("/api/customer/links/:id", handler.Authenticate(), handler.GetAccountLink)
	r.POST("/api/customer/links/:id/confirm", handler.Authenticate(), handler.ConfirmAccountLink)

	create := httptest.NewRecorder()
	createRequest := httptest.NewRequest(http.MethodPost, "/api/customer/links", jsonBody(`{}`))
	createRequest.Header.Set("Authorization", "Bearer "+first.Token)
	r.ServeHTTP(create, createRequest)
	require.Equal(t, http.StatusOK, create.Code)
	var link struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(create.Body.Bytes(), &link))

	join := httptest.NewRecorder()
	joinRequest := httptest.NewRequest(http.MethodPost, "/api/customer/links/join", jsonBody(`{"token":"`+link.Token+`"}`))
	joinRequest.Header.Set("Authorization", "Bearer "+second.Token)
	r.ServeHTTP(join, joinRequest)
	require.Equal(t, http.StatusOK, join.Code)

	state := httptest.NewRecorder()
	stateRequest := httptest.NewRequest(http.MethodGet, "/api/customer/links/"+link.ID, nil)
	stateRequest.Header.Set("Authorization", "Bearer "+first.Token)
	r.ServeHTTP(state, stateRequest)
	require.Equal(t, http.StatusOK, state.Code)
	require.Contains(t, state.Body.String(), `"status":"joined"`)

	confirm := httptest.NewRecorder()
	confirmRequest := httptest.NewRequest(http.MethodPost, "/api/customer/links/"+link.ID+"/confirm", jsonBody(`{}`))
	confirmRequest.Header.Set("Authorization", "Bearer "+first.Token)
	r.ServeHTTP(confirm, confirmRequest)
	require.Equal(t, http.StatusOK, confirm.Code)
	require.Contains(t, confirm.Body.String(), `"status":"confirmed"`)
}

func TestAlipayCustomerAuthenticatorRequiresValidServerKeyPair(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privatePEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
	publicBytes, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	require.NoError(t, err)
	publicPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicBytes})

	auth := newCustomerAuthenticator(map[string]string{
		"FRAME_ALIPAY_APP_ID":      "alipay-app",
		"FRAME_ALIPAY_PRIVATE_KEY": string(privatePEM),
		"FRAME_ALIPAY_PUBLIC_KEY":  string(publicPEM),
		"FRAME_ALIPAY_PRODUCTION":  "false",
	}, http.DefaultClient, "https://openapi.example.test/gateway.do")
	require.True(t, auth.Configured("alipay"))

	invalid := newCustomerAuthenticator(map[string]string{
		"FRAME_ALIPAY_APP_ID":      "alipay-app",
		"FRAME_ALIPAY_PRIVATE_KEY": "not-a-key",
		"FRAME_ALIPAY_PUBLIC_KEY":  "not-a-key",
	}, http.DefaultClient, "https://openapi.example.test/gateway.do")
	require.False(t, invalid.Configured("alipay"))
}

func TestOperatorPrinterCodeBindsCustomerPrintRequestToActiveDevice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:customer-printer-api-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&models.Tenant{}, &models.User{}, &models.PrinterDevice{}, &models.Album{}, &models.Image{}, &models.PrintOrder{}, &models.PrintOrderItem{}, &models.Payment{}, &models.PrintJob{},
		&models.CustomerAccount{}, &models.CustomerPlatformIdentity{}, &models.CustomerSession{}, &models.CustomerAlbum{}, &models.CustomerPrinterCode{}, &models.CustomerPrintRequest{}, &models.DevicePrintSetting{},
	))
	tenant := models.Tenant{ID: "tenant-printer", Name: "Printer Tenant", Slug: "printer-tenant"}
	operator := models.User{ID: "operator-printer", Email: "operator-printer@example.test", TenantID: tenant.ID, Role: "admin"}
	device := models.PrinterDevice{ID: "device-printer", TenantID: tenant.ID, StoreID: operator.ID, Name: "Printer A", Identifier: "printer-a", Status: "active"}
	album := models.Album{ID: "album-printer", Name: "Printer album", TenantID: tenant.ID, UserID: &operator.ID}
	image := models.Image{ID: "image-printer", URL: "https://origin.example/photo.jpg", StorageKey: "images/printer.jpg", TenantID: tenant.ID, UserID: operator.ID}
	image2 := models.Image{ID: "image-printer-2", URL: "https://origin.example/photo-2.jpg", StorageKey: "images/printer-2.jpg", TenantID: tenant.ID, UserID: operator.ID}
	payment := models.Payment{ID: "payment-printer", OrderID: "order-printer", TenantID: tenant.ID, Provider: "wechat", Currency: "CNY", Amount: 1, Status: "success"}
	order := models.PrintOrder{ID: "order-printer", UserID: operator.ID, TenantID: tenant.ID, AlbumID: album.ID, PrinterDeviceID: &device.ID, PrintMode: "deferred", PrintCopies: 1, PaymentID: payment.ID, Status: "paid", TotalAmount: 1}
	item := models.PrintOrderItem{ID: "item-printer", PrintOrderID: order.ID, ImageID: image.ID, Quantity: 1, Size: "4x6"}
	item2 := models.PrintOrderItem{ID: "item-printer-2", PrintOrderID: order.ID, ImageID: image2.ID, Quantity: 1, Size: "4x6"}
	job := models.PrintJob{ID: "job-printer-1", TenantID: tenant.ID, OrderID: order.ID, PrintOrderItemID: item.ID, StoreID: operator.ID, ImageID: image.ID, Copies: 1, Size: "4x6", Status: "queued"}
	job2 := models.PrintJob{ID: "job-printer-2", TenantID: tenant.ID, OrderID: order.ID, PrintOrderItemID: item2.ID, StoreID: operator.ID, ImageID: image2.ID, Copies: 1, Size: "4x6", Status: "queued"}
	for _, value := range []any{&tenant, &operator, &device, &album, &image, &image2, &payment, &order, &item, &item2, &job, &job2} {
		require.NoError(t, db.Create(value).Error)
	}
	require.NoError(t, db.Create(&models.DevicePrintSetting{DeviceID: device.ID, TenantID: tenant.ID, Mode: "deferred", Copies: 1, EnabledPrinter: true}).Error)
	identity := customeridentity.New(db, nil)
	session, err := identity.Login("wechat", "printer-app", "printer-customer")
	require.NoError(t, err)
	require.NoError(t, db.Create(&models.CustomerAlbum{TenantID: tenant.ID, OrderID: order.ID, CustomerID: session.CustomerID, OperatorID: operator.ID}).Error)
	handler := NewCustomerHandler(identity, fakeCustomerAuthenticator{})
	r := gin.New()
	r.POST("/api/customer/operator/printer-codes", func(c *gin.Context) {
		c.Set("user_id", operator.ID)
		c.Set("user_role", operator.Role)
		c.Set("tenant_id", tenant.ID)
		handler.IssuePrinterCode(c)
	})
	r.GET("/api/customer/printers/:token", handler.Authenticate(), handler.Printer)
	r.POST("/api/customer/printers/:token/print", handler.Authenticate(), handler.Print)

	issue := httptest.NewRecorder()
	r.ServeHTTP(issue, httptest.NewRequest(http.MethodPost, "/api/customer/operator/printer-codes", jsonBody(`{"deviceId":"device-printer"}`)))
	require.Equal(t, http.StatusOK, issue.Code)
	var issued struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issue.Body.Bytes(), &issued))
	require.Len(t, issued.Token, 43)

	printer := httptest.NewRecorder()
	printerRequest := httptest.NewRequest(http.MethodGet, "/api/customer/printers/"+issued.Token, nil)
	printerRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(printer, printerRequest)
	require.Equal(t, http.StatusOK, printer.Code)
	require.Contains(t, printer.Body.String(), "Printer A")

	print := httptest.NewRecorder()
	printRequest := httptest.NewRequest(http.MethodPost, "/api/customer/printers/"+issued.Token+"/print", jsonBody(`{"orderId":"order-printer","photoIndex":1,"requestKey":"print-key-1"}`))
	printRequest.Header.Set("Authorization", "Bearer "+session.Token)
	r.ServeHTTP(print, printRequest)
	require.Equal(t, http.StatusOK, print.Code)
	require.Contains(t, print.Body.String(), `"state":"queued"`)
	var jobs []models.PrintJob
	require.NoError(t, db.Where("order_id = ?", order.ID).Order("id ASC").Find(&jobs).Error)
	require.Len(t, jobs, 2)
	require.Equal(t, "cancelled", jobs[0].Status)
	require.Equal(t, "queued", jobs[1].Status)
	require.NotNil(t, jobs[1].PrinterDeviceID)
	require.Equal(t, device.ID, *jobs[1].PrinterDeviceID)
}

var _ storage.Storage = customerTestStorage{}

func jsonBody(value string) *strings.Reader { return strings.NewReader(value) }
