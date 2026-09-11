package api

import (
	"errors"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var tenantSlugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

var reservedTenantSubdomains = map[string]struct{}{
	"admin": {},
	"api":   {},
	"files": {},
	"msg":   {},
	"www":   {},
}

func publicBaseDomain() string {
	for _, key := range []string{"PUBLIC_BASE_DOMAIN", "APP_BASE_DOMAIN", "BASE_DOMAIN"} {
		if value := normalizeDomain(os.Getenv(key)); value != "" {
			return value
		}
	}
	if value := normalizeDomain(os.Getenv("WEBAUTHN_RP_ID")); value != "" {
		for _, prefix := range []string{"admin.", "api.", "msg."} {
			value = strings.TrimPrefix(value, prefix)
		}
		return value
	}
	return "my-photo.xyz"
}

func accountDomain() string {
	for _, key := range []string{"PICIMPACT_ACCOUNT_DOMAIN", "ACCOUNT_BASE_DOMAIN"} {
		if value := normalizeDomain(os.Getenv(key)); value != "" {
			return value
		}
	}
	return "my-photo.xyz"
}

func normalizeDomain(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	normalized = strings.TrimPrefix(normalized, "http://")
	normalized = strings.TrimPrefix(normalized, "https://")
	normalized = strings.TrimSuffix(normalized, "/")
	if host, _, err := net.SplitHostPort(normalized); err == nil {
		normalized = host
	}
	return strings.Trim(normalized, ".")
}

func normalizeTenantSlug(slug string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(slug))
	if normalized == "" {
		return "", errors.New("tenant slug is required")
	}
	if _, reserved := reservedTenantSubdomains[normalized]; reserved {
		return "", errors.New("tenant slug is reserved")
	}
	if !tenantSlugPattern.MatchString(normalized) {
		return "", errors.New("tenant slug must use lowercase letters, numbers, or hyphens")
	}
	return normalized, nil
}

func tenantSlugFromRequest(c *gin.Context, explicit string) string {
	if slug := strings.TrimSpace(explicit); slug != "" {
		return slug
	}
	if slug := strings.TrimSpace(c.GetHeader("X-Operator-Slug")); slug != "" {
		return slug
	}
	if slug := strings.TrimSpace(c.GetHeader("X-Tenant-Slug")); slug != "" {
		return slug
	}
	return ""
}

func tenantBySlug(slug string) (*models.Tenant, error) {
	normalized, err := normalizeTenantSlug(slug)
	if err != nil {
		return nil, err
	}
	var tenant models.Tenant
	if err := database.DB.Where("slug = ?", normalized).First(&tenant).Error; err != nil {
		return nil, err
	}
	return &tenant, nil
}

func tenantLoginEmail(username, tenantSlug string) (email string, tenant *models.Tenant, err error) {
	identifier := strings.ToLower(strings.TrimSpace(username))
	if identifier == "" {
		return "", nil, errors.New("username is required")
	}
	if strings.Contains(identifier, "@") {
		return "", nil, errors.New("username must not include a domain")
	}

	if strings.TrimSpace(tenantSlug) == "" {
		return identifier, nil, nil
	}
	tenant, err = tenantBySlug(tenantSlug)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil, err
		}
		return "", nil, err
	}
	return managedLoginEmail(identifier), tenant, nil
}

func managedLoginEmail(username string) string {
	return strings.ToLower(strings.TrimSpace(username)) + "@" + accountDomain()
}

func tenantNotFoundStatus(err error) int {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return http.StatusUnauthorized
	}
	return http.StatusBadRequest
}
