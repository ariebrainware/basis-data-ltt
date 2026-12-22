package endpoint

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/notification"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestNotificationsDisabledReturns503(t *testing.T) {
	notification.Close()
	r := newTestRouter()
	r.GET("/notifications", func(c *gin.Context) {
		c.Set("user_id", uint(7))
		ListNotifications(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/notifications", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestNotificationsUnauthorizedWithoutUserID(t *testing.T) {
	r := newTestRouter()
	r.GET("/notifications", ListNotifications)

	req := httptest.NewRequest(http.MethodGet, "/notifications", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}
