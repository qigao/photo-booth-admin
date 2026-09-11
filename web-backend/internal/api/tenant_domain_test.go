package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestTenantSlugFromRequestIgnoresHostTenant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req, _ := http.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.Host = "tenant-a.my-photo.xyz"
	c.Request = req

	assert.Equal(t, "", tenantSlugFromRequest(c, ""))
}

func TestTenantSlugFromRequestUsesExplicitOrHeaderSlug(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req, _ := http.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.Header.Set("X-Tenant-Slug", "tenant-a")
	c.Request = req

	assert.Equal(t, "tenant-b", tenantSlugFromRequest(c, "tenant-b"))
	assert.Equal(t, "tenant-a", tenantSlugFromRequest(c, ""))
}

func TestTenantSlugFromRequestAcceptsOperatorHeaderAlias(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req, _ := http.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.Header.Set("X-Operator-Slug", "operator-a")
	c.Request = req

	assert.Equal(t, "operator-a", tenantSlugFromRequest(c, ""))
}

func TestNormalizeTenantSlugReservesFilesButNotLegacyS3(t *testing.T) {
	_, err := normalizeTenantSlug("files")
	assert.Error(t, err)

	slug, err := normalizeTenantSlug("s3")
	assert.NoError(t, err)
	assert.Equal(t, "s3", slug)
}
