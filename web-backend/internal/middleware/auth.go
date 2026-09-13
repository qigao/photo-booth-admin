package middleware

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

type Claims struct {
	UserID   string `json:"user_id"`
	Email    string `json:"email"`
	TenantID string `json:"tenant_id"`
	Role     string `json:"role"`
	jwt.RegisteredClaims
}

const AuthCookieName = "picimpact_token"

var (
	ErrSessionInvalid            = errors.New("session is no longer valid")
	ErrAuthenticationUnavailable = errors.New("authentication service unavailable")
)

// AuthMiddleware validates JWT tokens
func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tokenString, err := ExtractTokenFromRequest(c)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			c.Abort()
			return
		}

		claims, err := ParseToken(tokenString)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid token"})
			c.Abort()
			return
		}

		if !refreshCurrentUser(c, claims) {
			return
		}
		c.Next()
	}
}

// refreshCurrentUser makes JWTs an authentication proof rather than a stale
// authorization snapshot. The database check is deliberately performed for
// every authenticated request so a disabled account, tenant move, or role
// change takes effect before the next API handler runs.
func refreshCurrentUser(c *gin.Context, claims *Claims) bool {
	if err := RefreshClaims(claims); err != nil {
		if errors.Is(err, ErrSessionInvalid) {
			expireAuthCookie(c)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Session is no longer valid"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Authentication service unavailable"})
		}
		c.Abort()
		return false
	}
	setCurrentUserContext(c, claims.UserID, claims.Email, claims.TenantID, claims.Role)
	return true
}

// RefreshClaims replaces mutable identity fields from the current account.
// JWTs intentionally do not carry the authority to survive an account delete,
// tenant move, or role change. A nil database is retained for token-only unit
// consumers; the running server initializes database.DB before serving APIs.
func RefreshClaims(claims *Claims) error {
	if claims == nil || strings.TrimSpace(claims.UserID) == "" {
		return ErrSessionInvalid
	}
	if database.DB == nil {
		return nil
	}

	var user models.User
	if err := database.DB.Select("id", "email", "tenant_id", "role").Where("id = ? AND deleted_at IS NULL", claims.UserID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrSessionInvalid
		}
		return fmt.Errorf("%w: %v", ErrAuthenticationUnavailable, err)
	}
	if strings.TrimSpace(claims.TenantID) != "" && user.TenantID != claims.TenantID {
		return ErrSessionInvalid
	}
	claims.Email = user.Email
	claims.TenantID = user.TenantID
	claims.Role = user.Role
	return nil
}

func setCurrentUserContext(c *gin.Context, userID, email, tenantID, role string) {
	c.Set("user_id", userID)
	c.Set("email", email)
	c.Set("tenant_id", tenantID)
	c.Set("user_role", role)
}

func expireAuthCookie(c *gin.Context) {
	secure := c.Request != nil && (c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https"))
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(AuthCookieName, "", -1, "/", "", secure, true)
}

func ExtractTokenFromRequest(c *gin.Context) (string, error) {
	authHeader := strings.TrimSpace(c.GetHeader("Authorization"))
	if authHeader != "" {
		tokenString := strings.TrimPrefix(authHeader, "Bearer ")
		if tokenString == authHeader {
			return "", errors.New("Invalid authorization format")
		}
		return tokenString, nil
	}

	tokenString, err := c.Cookie(AuthCookieName)
	if err == nil && strings.TrimSpace(tokenString) != "" {
		return tokenString, nil
	}

	return "", errors.New("Authorization header or auth cookie required")
}

func ParseToken(tokenString string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(os.Getenv("JWT_SECRET")), nil
	})
	if err != nil || !token.Valid {
		return nil, err
	}
	claims, ok := token.Claims.(*Claims)
	if !ok {
		return nil, jwt.ErrTokenMalformed
	}
	return claims, nil
}

func TokenExpiryDuration() time.Duration {
	expiryStr := os.Getenv("JWT_EXPIRY")
	if expiryStr == "" {
		expiryStr = "24h"
	}

	expiry, err := time.ParseDuration(expiryStr)
	if err != nil {
		return 24 * time.Hour
	}
	return expiry
}

// GenerateToken creates a new JWT token
func GenerateToken(userID, email, tenantID, role string) (string, error) {
	expiry := TokenExpiryDuration()

	claims := Claims{
		UserID:   userID,
		Email:    email,
		TenantID: tenantID,
		Role:     role,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(expiry)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(os.Getenv("JWT_SECRET")))
}

// RoleCheck checks if the user has any of the required roles
func RoleCheck(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userRole, exists := c.Get("user_role")
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "User role not found in context"})
			c.Abort()
			return
		}

		roleStr := userRole.(string)

		// Super admins can access everything
		if roleStr == "super_admin" {
			c.Next()
			return
		}

		for _, role := range roles {
			if roleStr == role {
				c.Next()
				return
			}
		}

		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied: insufficient permissions"})
		c.Abort()
	}
}

// SuperAdminOnly allows only super_admin users
func SuperAdminOnly() gin.HandlerFunc {
	return RoleCheck("super_admin")
}

// AdminOnly allows admin and super_admin users
func AdminOnly() gin.HandlerFunc {
	return RoleCheck("admin")
}
