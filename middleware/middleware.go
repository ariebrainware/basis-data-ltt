package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ariebrainware/basis-data-ltt/config"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	DBKey     = "db"
	UserIDKey = "user_id"
	RoleIDKey = "role_id"
)

// HeaderSpec groups header configuration to avoid passing many primitive strings
type HeaderSpec struct {
	Name    string
	EnvKey  string
	Default string
}

// getenvOrDefault returns the environment value for key or the provided default.
func getenvOrDefault(key, def string) string {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	return v
}

// setHSTSHeader sets the Strict-Transport-Security header when appropriate.
func setHSTSHeader(c *gin.Context) {
	hstsMaxAge := getenvOrDefault("HSTS_MAX_AGE", "31536000")
	includeSubDomains := os.Getenv("HSTS_INCLUDE_SUBDOMAINS")
	hstsValue := fmt.Sprintf("max-age=%s", hstsMaxAge)
	if includeSubDomains == "true" {
		hstsValue += "; includeSubDomains"
	}
	c.Writer.Header().Set("Strict-Transport-Security", hstsValue)
}

// unauthorizedSession logs and returns a standardized unauthorized session response.
func unauthorizedSession(c *gin.Context, msg, logMsg string, err error) {
	util.LogUnauthorizedAccess(util.UnauthorizedAccessParams{
		UserID:   "",
		Email:    "",
		IP:       c.ClientIP(),
		Resource: c.Request.URL.Path,
		Reason:   logMsg,
	})
	unauthorizedAbort(c, msg, err)
}

// unauthorizedAbort calls the standardized unauthorized response and aborts the context.
func unauthorizedAbort(c *gin.Context, msg string, err error) {
	util.CallUserNotAuthorized(c, util.APIErrorParams{Msg: msg, Err: err})
	c.Abort()
}

// logUnauthorizedWithUser logs an unauthorized access event, including the
// authenticated user id when available. This consolidates repeated logic
// found in RequireRole and other middleware helpers.
func logUnauthorizedWithUser(c *gin.Context, logMsg string) {
	userID, _ := GetUserID(c)
	util.LogUnauthorizedAccess(util.UnauthorizedAccessParams{
		UserID:   fmt.Sprintf("%d", userID),
		Email:    "",
		IP:       c.ClientIP(),
		Resource: c.Request.URL.Path,
		Reason:   logMsg,
	})
}

func logAndAbortUnauthorized(c *gin.Context, logMsg, userMsg string, err error) {
	logUnauthorizedWithUser(c, logMsg)
	unauthorizedAbort(c, userMsg, err)
}

// isRoleAllowed checks whether the current request's role is among allowedRoles.
// It returns (allowed, roleID, exists).
func isRoleAllowed(c *gin.Context, allowedRoles ...uint32) (bool, uint32, bool) {
	roleID, exists := GetRoleID(c)
	if !exists {
		return false, 0, false
	}
	for _, allowed := range allowedRoles {
		if roleID == allowed {
			return true, roleID, true
		}
	}
	return false, roleID, true
}

// tryParseRedisSession parses a Redis session value of the form "userID:roleID".
// It returns parsed userID, roleID and whether parsing succeeded.
func tryParseRedisSession(val string) (uint, uint32, bool) {
	parts := strings.Split(val, ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	uid64, errUID := strconv.ParseUint(parts[0], 10, strconv.IntSize)
	rid64, errRID := strconv.ParseUint(parts[1], 10, 32)
	if errUID != nil || errRID != nil {
		return 0, 0, false
	}
	if uid64 == 0 {
		return 0, 0, false
	}
	maxUint := uint64(^uint(0))
	if uid64 > maxUint {
		return 0, 0, false
	}
	return uint(uid64), uint32(rid64), true
}

func setCorsHeaders(c *gin.Context) {
	origin := c.Request.Header.Get("Origin")
	allowedOriginSetting := getenvOrDefault("CORSALLOWORIGIN", "http://localhost:3000")
	var allowedOrigin string

	if allowedOriginSetting == "*" {
		if getenvOrDefault("CORSALLOWCREDENTIALS", "true") == "true" {
			allowedOrigin = origin
		} else {
			allowedOrigin = "*"
		}
	} else {
		allowedOrigins := configuredOrigins()
		for _, o := range allowedOrigins {
			if o == origin {
				allowedOrigin = origin
				break
			}
		}
		if allowedOrigin == "" && len(allowedOrigins) > 0 {
			allowedOrigin = allowedOrigins[0]
		}
	}

	c.Writer.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
	c.Writer.Header().Set("Access-Control-Allow-Methods", getenvOrDefault("CORSALLOWMETHODS", "POST, PUT, GET, OPTIONS, DELETE, PATCH"))
	c.Writer.Header().Set("Access-Control-Allow-Headers", getenvOrDefault("CORSALLOWHEADERS", "X-Requested-With, Content-Type, Authorization, session-token, Origin, Accept, Access-Control-Request-Method, Access-Control-Request-Headers"))
	c.Writer.Header().Set("Access-Control-Max-Age", getenvOrDefault("CORSMAXAGE", "86400"))
	c.Writer.Header().Set("Access-Control-Allow-Credentials", getenvOrDefault("CORSALLOWCREDENTIALS", "true"))
	if !strings.HasPrefix(c.Request.URL.Path, "/uploads/") &&
		!strings.HasPrefix(c.Request.URL.Path, "/storage/") &&
		!strings.Contains(c.Request.URL.Path, "/attachment") {
		c.Writer.Header().Set("Content-Type", getenvOrDefault("CORSCONTENTTYPE", "application/json"))
	}

	// Add HSTS header for HTTPS security. Only set when TLS is present or explicitly enabled
	if c.Request.TLS != nil || os.Getenv("ENABLE_HSTS") == "true" {
		setHSTSHeader(c)
	}
}

// CORSMiddleware configures CORS headers for incoming requests.
func CORSMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Set CORS headers
		setCorsHeaders(c)

		// For preflight requests, simply return after setting CORS headers.
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusOK)
			return
		}

		c.Next()
	}
}

// SecurityHeaders sets response headers that apply to every API response.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		c.Next()
	}
}

// MaxBodySize caps the request body for routes that read JSON, so a public
// endpoint cannot be made to buffer an unbounded payload.
func MaxBodySize(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}

// DatabaseMiddleware injects the database connection into the context
func DatabaseMiddleware(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(DBKey, db)
		c.Next()
	}
}

// GetDB retrieves the database from the Gin context
func GetDB(c *gin.Context) *gorm.DB {
	db, exists := c.Get(DBKey)
	if !exists {
		return nil
	}
	return db.(*gorm.DB)
}

// GetUserID retrieves the user ID from the Gin context
func GetUserID(c *gin.Context) (uint, bool) {
	return getTypedValueFromContext[uint](c, UserIDKey)
}

// GetRoleID retrieves the role ID from the Gin context
func GetRoleID(c *gin.Context) (uint32, bool) {
	return getTypedValueFromContext[uint32](c, RoleIDKey)
}

// getTypedValueFromContext is a generic helper to retrieve typed values from Gin context
func getTypedValueFromContext[T any](c *gin.Context, key string) (T, bool) {
	var zero T
	val, exists := c.Get(key)
	if !exists {
		return zero, false
	}
	typedVal, ok := val.(T)
	if !ok {
		return zero, false
	}
	return typedVal, true
}

// RequireRole creates a middleware that checks if the user has one of the specified roles
func RequireRole(allowedRoles ...uint32) gin.HandlerFunc {
	return func(c *gin.Context) {
		allowed, roleID, exists := isRoleAllowed(c, allowedRoles...)
		if !exists {
			logAndAbortUnauthorized(c, "Role information not available", "Role information not available", fmt.Errorf("role information not available in context"))
			return
		}
		if !allowed {
			logAndAbortUnauthorized(c, fmt.Sprintf("Insufficient permissions (role %d)", roleID), "Insufficient permissions to access this resource", fmt.Errorf("user role %d not authorized", roleID))
			return
		}
		c.Next()
	}
}

// RequireRoleOrOwner allows access when the user's role is one of the
// allowedRoles OR when the authenticated user is the owner of the
// resource identified by the URL parameter `id`.
func RequireRoleOrOwner(allowedRoles ...uint32) gin.HandlerFunc {
	return func(c *gin.Context) {
		// First allow if the user's role is one of the allowed roles
		if allowed, _, _ := isRoleAllowed(c, allowedRoles...); allowed {
			c.Next()
			return
		}

		// Otherwise check ownership: compare context user id with URL param `id`
		userID, ok := GetUserID(c)
		if !ok {
			logAndAbortUnauthorized(c, "User not authenticated", "User not authenticated", fmt.Errorf("user id not found in context"))
			return
		}

		idParam := c.Param("id")
		if idParam == "" {
			logAndAbortUnauthorized(c, "Resource id required", "Resource id required", fmt.Errorf("resource id parameter missing"))
			return
		}

		// Parse id param to unsigned integer, constrained to platform uint size
		uid, err := strconv.ParseUint(idParam, 10, 0)
		if err != nil {
			logAndAbortUnauthorized(c, "Invalid resource id", "Invalid resource id", err)
			return
		}

		// Ensure the parsed id fits into the platform-dependent uint type to avoid overflow
		maxUint := ^uint(0)
		if uid > uint64(maxUint) {
			logAndAbortUnauthorized(c, "Invalid resource id", "Invalid resource id", fmt.Errorf("resource id out of range"))
			return
		}
		if uint(uid) == userID {
			c.Next()
			return
		}

		logAndAbortUnauthorized(c, fmt.Sprintf("User %d not owner nor allowed role", userID), "Insufficient permissions to access this resource", fmt.Errorf("user %d not owner nor allowed role", userID))
	}
}

func ValidateLoginToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := GetDB(c)
		if db == nil {
			util.CallServerError(c, util.APIErrorParams{
				Msg: "Database connection not available in context",
				Err: fmt.Errorf("database connection not available in context"),
			})
			c.Abort()
			return
		}
		sessionToken, fromCookie := SessionTokenFromRequest(c)
		if sessionToken == "" {
			unauthorizedSession(c, "Session token not provided", "Session token not provided", fmt.Errorf("session token not provided"))
			return
		}
		// Browsers attach the session cookie to cross-site requests too, so a
		// cookie-authenticated write must come from an allowed origin (CSRF).
		if fromCookie && isUnsafeMethod(c.Request.Method) && !requestOriginAllowed(c) {
			util.LogUnauthorizedAccess(util.UnauthorizedAccessParams{
				IP:       c.ClientIP(),
				Resource: c.Request.URL.Path,
				Reason:   "cross-site request with session cookie blocked",
			})
			util.CallUserForbidden(c, util.APIErrorParams{
				Msg: "Request origin not allowed",
				Err: fmt.Errorf("origin not allowed"),
			})
			c.Abort()
			return
		}
		// First try Redis for fast session validation: key session:<token> -> "userID:roleID"
		if rdb := config.GetRedisClient(); rdb != nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 500*time.Millisecond)
			val, err := rdb.Get(ctx, fmt.Sprintf("session:%s", sessionToken)).Result()
			cancel()
			if err == nil {
				if uid, rid, ok := tryParseRedisSession(val); ok {
					c.Set(UserIDKey, uid)
					c.Set(RoleIDKey, rid)
					c.Next()
					return
				}
			}
			// any Redis error, malformed value, or missing key -> fallback to DB
		}

		// Fallback to DB lookup when Redis doesn't have the session
		var result struct {
			UserID             uint
			RoleID             uint32
			MustChangePassword bool
		}
		err := db.Table("sessions").
			Select("sessions.user_id, users.role_id, users.must_change_password").
			Joins("JOIN users ON users.id = sessions.user_id").
			Where("sessions.session_token = ? AND sessions.expires_at > ? AND sessions.deleted_at IS NULL AND users.deleted_at IS NULL AND users.deactivated_at IS NULL", sessionToken, time.Now()).
			Take(&result).Error
		if err != nil {
			unauthorizedSession(c, "Invalid or expired session token", "Invalid or expired session token", fmt.Errorf("failed to validate session: %w", err))
			return
		}

		if result.UserID == 0 {
			unauthorizedSession(c, "Invalid or expired session token", "No active session found", fmt.Errorf("no active session found for provided token"))
			return
		}

		if result.MustChangePassword && !allowedDuringPasswordChange(c) {
			util.CallUserForbidden(c, util.APIErrorParams{
				Msg: "You must change your password before continuing.",
				Err: fmt.Errorf("password change required"),
			})
			c.Abort()
			return
		}

		// Store user_id and role_id in context for use in handlers
		c.Set(UserIDKey, result.UserID)
		c.Set(RoleIDKey, result.RoleID)
		c.Next()
	}
}

// passwordChangeRoutes are the only requests a user on the shared default
// password may make: load their profile, verify and change the password, and
// log out.
var passwordChangeRoutes = map[string]bool{
	"GET /user/:id":         true,
	"PATCH /user":           true,
	"POST /verify-password": true,
	"DELETE /logout":        true,
}

func allowedDuringPasswordChange(c *gin.Context) bool {
	return passwordChangeRoutes[c.Request.Method+" "+c.FullPath()]
}

// SessionCookieName is the HttpOnly cookie that carries the session token.
const SessionCookieName = "session_token"

// legacySessionCookieNames are older cookie names still accepted on input.
var legacySessionCookieNames = []string{"session-token", "token"}

// SessionTokenFromRequest returns the session token sent with the request and
// whether it came from a cookie. Headers (session-token or a Bearer token) are
// for API clients; the web app relies on the HttpOnly cookie. Tokens in the
// query string are not accepted: they end up in logs, history and Referer.
func SessionTokenFromRequest(c *gin.Context) (string, bool) {
	if t := strings.TrimSpace(c.GetHeader("session-token")); t != "" {
		return t, false
	}
	if h := c.GetHeader("Authorization"); strings.HasPrefix(h, "Bearer ") {
		if t := strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")); t != "" {
			return t, false
		}
	}
	for _, name := range append([]string{SessionCookieName}, legacySessionCookieNames...) {
		if v, err := c.Cookie(name); err == nil && v != "" {
			return v, true
		}
	}
	return "", false
}

// configuredOrigins returns the trimmed CORSALLOWORIGIN list.
func configuredOrigins() []string {
	var out []string
	for _, o := range strings.Split(getenvOrDefault("CORSALLOWORIGIN", "http://localhost:3000"), ",") {
		if o = strings.TrimRight(strings.TrimSpace(o), "/"); o != "" {
			out = append(out, o)
		}
	}
	return out
}

func isUnsafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// requestOriginAllowed checks the Origin header (or, when a browser omits it,
// the Referer) against CORSALLOWORIGIN. With CORSALLOWORIGIN="*" every origin
// is accepted, which also disables this CSRF check; do not use "*" in
// production.
func requestOriginAllowed(c *gin.Context) bool {
	allowed := configuredOrigins()
	for _, o := range allowed {
		if o == "*" {
			return true
		}
	}
	origin := c.GetHeader("Origin")
	if origin == "" || origin == "null" {
		ref, err := url.Parse(c.GetHeader("Referer"))
		if err != nil || ref.Scheme == "" || ref.Host == "" {
			return false
		}
		origin = ref.Scheme + "://" + ref.Host
	}
	origin = strings.TrimRight(origin, "/")
	for _, o := range allowed {
		if strings.EqualFold(o, origin) {
			return true
		}
	}
	return false
}
