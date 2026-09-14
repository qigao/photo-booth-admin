package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// MiniArtifactAccess is an authorization probe for the EU edge. Authentication
// and the administrator role are enforced by route middleware before this
// handler returns a successful auth_request response.
func MiniArtifactAccess(c *gin.Context) {
	c.Status(http.StatusNoContent)
}
