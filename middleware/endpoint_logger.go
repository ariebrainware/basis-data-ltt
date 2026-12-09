package middleware

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
)

// EndpointCallLogger logs each HTTP request as a security/endpoint event.
// It relies on the DatabaseMiddleware having already set DB in context and
// util.SetSecurityLoggerDB having been called during startup so events
// will be persisted to the SecurityLog table.
func EndpointCallLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		duration := time.Since(start)
		status := c.Writer.Status()

		// Skip logging CORS preflight OPTIONS requests
		if c.Request.Method == "OPTIONS" {
			return
		}

		userID, _ := GetUserID(c)
		roleID, _ := GetRoleID(c)

		details := map[string]interface{}{
			"method":      c.Request.Method,
			"path":        c.FullPath(),
			"raw_path":    c.Request.URL.Path,
			"status":      status,
			"duration_ms": duration.Milliseconds(),
			"query":       redactedQuery(c.Request.URL.Query()),
		}
		if userID != 0 {
			details["user_id"] = userID
		}
		if roleID != 0 {
			details["role_id"] = roleID
		}

		// Attempt to fetch the user's email when userID is present. Use in-memory cache.
		email := ""
		if userID != 0 {
			if db := GetDB(c); db != nil {
				email = util.GetUserEmail(db, userID)
			}
		}

		util.LogSecurityEvent(util.SecurityEvent{
			EventType: util.EventEndpointCall,
			UserID:    fmt.Sprintf("%d", userID),
			Email:     email,
			IP:        c.ClientIP(),
			UserAgent: c.Request.UserAgent(),
			Message:   fmt.Sprintf("%s %s -> %d", c.Request.Method, c.Request.URL.Path, status),
			Details:   details,
		})
	}
}

// sensitiveQueryParams are query parameters that carry credentials (the
// session token is accepted as ?token= for attachment links). They are
// masked before the query is written to the security log.
var sensitiveQueryParams = map[string]bool{
	"token":         true,
	"session_token": true,
	"session-token": true,
	"password":      true,
}

func redactedQuery(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	for key := range values {
		if sensitiveQueryParams[strings.ToLower(key)] {
			values[key] = []string{"REDACTED"}
		}
	}
	return values.Encode()
}
