package api

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

// OIDCProvider represents an OIDC provider configuration
type OIDCProvider struct {
	Enabled      bool
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURI  string
}

func requireOIDCSettingsManager(c *gin.Context) bool {
	if c.GetString("user_role") != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only super admins can manage OIDC settings"})
		return false
	}
	return true
}

func getOIDCConfig() *OIDCProvider {
	return &OIDCProvider{
		Enabled:      database.GetConfigValue("oidc_enabled") == "true",
		Issuer:       database.GetConfigValue("oidc_issuer"),
		ClientID:     database.GetConfigValue("oidc_client_id"),
		ClientSecret: database.GetConfigValue("oidc_client_secret"),
		RedirectURI:  database.GetConfigValue("oidc_redirect_uri"),
	}
}

// OIDCLogin redirects to the OIDC provider
func OIDCLogin(c *gin.Context) {
	config := getOIDCConfig()
	if !config.Enabled {
		c.JSON(http.StatusForbidden, gin.H{"error": "OIDC is not enabled"})
		return
	}

	provider, err := oidc.NewProvider(c.Request.Context(), config.Issuer)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to get provider: %v", err)})
		return
	}

	oauth2Config := oauth2.Config{
		ClientID:     config.ClientID,
		ClientSecret: config.ClientSecret,
		RedirectURL:  config.RedirectURI,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}

	state := generateState(32)
	// In a real app, store state in a cookie or session
	c.SetCookie("oidc_state", state, 300, "/", "", false, true)

	c.Redirect(http.StatusTemporaryRedirect, oauth2Config.AuthCodeURL(state))
}

// OIDCCallback handles the callback from the OIDC provider
func OIDCCallback(c *gin.Context) {
	state, err := c.Cookie("oidc_state")
	if err != nil || state != c.Query("state") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid state"})
		return
	}

	config := getOIDCConfig()
	provider, err := oidc.NewProvider(c.Request.Context(), config.Issuer)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to get provider: %v", err)})
		return
	}

	oauth2Config := oauth2.Config{
		ClientID:     config.ClientID,
		ClientSecret: config.ClientSecret,
		RedirectURL:  config.RedirectURI,
		Endpoint:     provider.Endpoint(),
	}

	token, err := oauth2Config.Exchange(c.Request.Context(), c.Query("code"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to exchange token: %v", err)})
		return
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No id_token in response"})
		return
	}

	idToken, err := provider.Verifier(&oidc.Config{ClientID: config.ClientID}).Verify(c.Request.Context(), rawIDToken)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to verify ID token: %v", err)})
		return
	}

	var claims struct {
		Email string `json:"email"`
		Sub   string `json:"sub"`
	}
	if err := idToken.Claims(&claims); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to parse claims: %v", err)})
		return
	}

	// Upsert user and OpenID account
	_, jwtToken, err := UpsertOIDCUser(claims.Email, claims.Sub, config.Issuer)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Database error: %v", err)})
		return
	}
	setAuthCookie(c, jwtToken)

	// Redirect to frontend with token
	frontendURL := database.GetConfigValue("frontend_url")
	if frontendURL == "" {
		frontendURL = "http://localhost:5173"
	}
	c.Redirect(http.StatusTemporaryRedirect, fmt.Sprintf("%s/login?token=%s", frontendURL, jwtToken))
}

// UpsertOIDCUser handles the database logic for creating or linking OIDC users
func UpsertOIDCUser(email string, sub string, issuer string) (*models.User, string, error) {
	var openIDAcc models.OpenIDAccount
	var user models.User

	err := database.DB.Transaction(func(tx *gorm.DB) error {
		// Try to find existing OpenID account
		if err := tx.Where("subject = ? AND issuer = ?", sub, issuer).First(&openIDAcc).Error; err == nil {
			// Found OpenID account, get associated user
			if err := tx.First(&user, "id = ?", openIDAcc.UserID).Error; err != nil {
				return err
			}
		} else {
			// Not found, check if user with email exists
			if err := tx.Where("email = ?", email).First(&user).Error; err != nil {
				// Create new user if not exists
				// Default to 'default' tenant for now
				var defaultTenant models.Tenant
				tx.Where("slug = ?", "default").First(&defaultTenant)

				user = models.User{
					Email:    email,
					TenantID: defaultTenant.ID,
					Role:     "user",
				}
				if err := tx.Create(&user).Error; err != nil {
					return err
				}
			}

			// Create OpenID account
			openIDAcc = models.OpenIDAccount{
				UserID:   user.ID,
				Subject:  sub,
				Issuer:   issuer,
				TenantID: user.TenantID,
			}
			if err := tx.Create(&openIDAcc).Error; err != nil {
				return err
			}
		}
		return nil
	})

	if err != nil {
		return nil, "", err
	}

	// Generate JWT
	jwtToken, err := middleware.GenerateToken(user.ID, user.Email, user.TenantID, user.Role)
	if err != nil {
		return nil, "", err
	}

	return &user, jwtToken, nil
}

func generateState(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.URLEncoding.EncodeToString(b)
}

// GetOIDCSettings returns current OIDC settings (Admin only)
func GetOIDCSettings(c *gin.Context) {
	if !requireOIDCSettingsManager(c) {
		return
	}

	settings := map[string]string{
		"oidc_enabled":      database.GetConfigValue("oidc_enabled"),
		"oidc_issuer":       database.GetConfigValue("oidc_issuer"),
		"oidc_client_id":    database.GetConfigValue("oidc_client_id"),
		"oidc_redirect_uri": database.GetConfigValue("oidc_redirect_uri"),
	}
	c.JSON(http.StatusOK, gin.H{
		"settings":          settings,
		"secret_configured": strings.TrimSpace(database.GetConfigValue("oidc_client_secret")) != "",
	})
}

// UpdateOIDCSettings updates OIDC settings (Super Admin only)
func UpdateOIDCSettings(c *gin.Context) {
	if !requireOIDCSettingsManager(c) {
		return
	}

	var settings map[string]string
	if err := c.ShouldBindJSON(&settings); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	for k, v := range settings {
		// Only allow specific keys
		if k == "oidc_enabled" || k == "oidc_issuer" || k == "oidc_client_id" || k == "oidc_client_secret" || k == "oidc_redirect_uri" {
			var cfg models.SystemConfig
			if err := database.ConfigDB.Where("key = ?", k).First(&cfg).Error; err != nil {
				cfg = models.SystemConfig{Key: k, Value: v}
				database.ConfigDB.Create(&cfg)
			} else {
				cfg.Value = v
				database.ConfigDB.Save(&cfg)
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "OIDC settings updated"})
}
