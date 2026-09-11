package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/gin-gonic/gin"
)

var customerTokenPattern = regexp.MustCompile(`^Bearer ([A-Za-z0-9_-]{43})$`)

type VerifiedCustomerIdentity struct {
	Provider string
	AppID    string
	Subject  string
}

type CustomerAuthenticator interface {
	Configured(provider string) bool
	Exchange(ctx context.Context, provider, code string) (VerifiedCustomerIdentity, error)
}

type CustomerHandler struct {
	identities *customeridentity.Service
	auth       CustomerAuthenticator
}

type customerLoginRequest struct {
	Provider string `json:"provider"`
	Code     string `json:"code"`
}

func NewCustomerHandler(identities *customeridentity.Service, auth CustomerAuthenticator) *CustomerHandler {
	return &CustomerHandler{identities: identities, auth: auth}
}

func (h *CustomerHandler) Config(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"providers": gin.H{
			customeridentity.ProviderWechat: h.auth.Configured(customeridentity.ProviderWechat),
			customeridentity.ProviderAlipay: h.auth.Configured(customeridentity.ProviderAlipay),
		},
		"paymentMode": "simulation",
	})
}

func (h *CustomerHandler) Login(c *gin.Context) {
	var request customerLoginRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&request); err != nil || decoder.Decode(&trailing) != io.EOF || strings.TrimSpace(request.Provider) != request.Provider || strings.TrimSpace(request.Code) != request.Code {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid login request")
		return
	}
	if request.Provider != customeridentity.ProviderWechat && request.Provider != customeridentity.ProviderAlipay {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid login provider")
		return
	}
	if len(request.Code) == 0 || len(request.Code) > 2048 || strings.ContainsAny(request.Code, "\x00\r\n") {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid login code")
		return
	}
	if !h.auth.Configured(request.Provider) {
		customerError(c, http.StatusServiceUnavailable, "login_unconfigured", "Platform login is not configured")
		return
	}

	verified, err := h.auth.Exchange(c.Request.Context(), request.Provider, request.Code)
	if err != nil || verified.Provider != request.Provider {
		customerError(c, http.StatusServiceUnavailable, "login_unavailable", "Platform login is unavailable")
		return
	}
	session, err := h.identities.Login(verified.Provider, verified.AppID, verified.Subject)
	if err != nil {
		switch {
		case errors.Is(err, customeridentity.ErrInvalidIdentity):
			customerError(c, http.StatusServiceUnavailable, "login_unavailable", "Platform login is unavailable")
		case errors.Is(err, customeridentity.ErrSessionCapacity):
			customerError(c, http.StatusTooManyRequests, "rate_limited", "Please try again later")
		default:
			customerError(c, http.StatusServiceUnavailable, "login_unavailable", "Platform login is unavailable")
		}
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"token":      session.Token,
		"customerId": session.CustomerID,
		"expiresAt":  session.ExpiresAt,
		"provider":   session.Provider,
	})
}

func (h *CustomerHandler) Authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		match := customerTokenPattern.FindStringSubmatch(strings.TrimSpace(c.GetHeader("Authorization")))
		if len(match) != 2 {
			customerError(c, http.StatusUnauthorized, "authentication_required", "Customer authentication required")
			c.Abort()
			return
		}
		session, err := h.identities.Session(match[1])
		if err != nil {
			customerError(c, http.StatusUnauthorized, "authentication_required", "Customer session expired")
			c.Abort()
			return
		}
		c.Set("customer_token", match[1])
		c.Set("customer_session", session)
		c.Next()
	}
}

func (h *CustomerHandler) Me(c *gin.Context) {
	session := customerSession(c)
	c.JSON(http.StatusOK, gin.H{"customerId": session.CustomerID, "provider": session.Provider})
}

func (h *CustomerHandler) Logout(c *gin.Context) {
	if err := h.identities.Revoke(c.GetString("customer_token")); err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to end customer session")
		return
	}
	c.Status(http.StatusNoContent)
}

func customerSession(c *gin.Context) customeridentity.ActiveSession {
	value, exists := c.Get("customer_session")
	if !exists {
		return customeridentity.ActiveSession{}
	}
	session, _ := value.(customeridentity.ActiveSession)
	return session
}

func customerError(c *gin.Context, status int, code, message string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}
