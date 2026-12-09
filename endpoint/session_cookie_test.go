package endpoint

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func cookieFrom(t *testing.T) *http.Cookie {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	setSessionCookie(c, "tok", 60)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("want 1 cookie, got %d", len(cookies))
	}
	return cookies[0]
}

func TestSessionCookieDefaults(t *testing.T) {
	t.Setenv("COOKIE_SAMESITE", "")
	t.Setenv("COOKIE_SECURE", "")
	t.Setenv("COOKIE_DOMAIN", "")
	ck := cookieFrom(t)
	assert.Equal(t, "session_token", ck.Name)
	assert.True(t, ck.HttpOnly)
	assert.True(t, ck.Secure)
	assert.Equal(t, http.SameSiteLaxMode, ck.SameSite)
}

func TestSessionCookieSameSiteNoneForcesSecure(t *testing.T) {
	t.Setenv("COOKIE_SAMESITE", "none")
	t.Setenv("COOKIE_SECURE", "false")
	t.Setenv("COOKIE_DOMAIN", "example.com")
	ck := cookieFrom(t)
	assert.Equal(t, http.SameSiteNoneMode, ck.SameSite)
	assert.True(t, ck.Secure)
	assert.Equal(t, "example.com", ck.Domain)
}
