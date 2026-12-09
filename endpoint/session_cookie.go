package endpoint

import (
	"net/http"
	"os"
	"strings"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/gin-gonic/gin"
)

// sessionCookieOptions reads the cookie settings from the environment:
//
//	COOKIE_SAMESITE  lax (default), strict or none. Use none only when the web
//	                 app and the API are on different sites; it requires HTTPS.
//	COOKIE_SECURE    true (default). Set false only for plain-HTTP local setups
//	                 where the browser refuses Secure cookies.
//	COOKIE_DOMAIN    optional, e.g. example.com to share the cookie with
//	                 subdomains. Empty means host-only.
func sessionCookieOptions() (sameSite http.SameSite, secure bool, domain string) {
	secure = !strings.EqualFold(os.Getenv("COOKIE_SECURE"), "false")
	switch strings.ToLower(os.Getenv("COOKIE_SAMESITE")) {
	case "strict":
		sameSite = http.SameSiteStrictMode
	case "none":
		sameSite = http.SameSiteNoneMode
		secure = true // browsers drop SameSite=None cookies without Secure
	default:
		sameSite = http.SameSiteLaxMode
	}
	return sameSite, secure, strings.TrimSpace(os.Getenv("COOKIE_DOMAIN"))
}

func writeSessionCookie(c *gin.Context, name, value string, maxAge int) {
	sameSite, secure, domain := sessionCookieOptions()
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		Domain:   domain,
		MaxAge:   maxAge,
		Secure:   secure,
		HttpOnly: true,
		SameSite: sameSite,
	})
}

// setSessionCookie stores the session token in an HttpOnly cookie, so page
// scripts (and any XSS) cannot read it.
func setSessionCookie(c *gin.Context, token string, maxAge int) {
	writeSessionCookie(c, middleware.SessionCookieName, token, maxAge)
}

// clearSessionCookies removes the session cookie and the legacy names.
func clearSessionCookies(c *gin.Context) {
	for _, name := range []string{middleware.SessionCookieName, "session-token", "token"} {
		writeSessionCookie(c, name, "", -1)
	}
}
