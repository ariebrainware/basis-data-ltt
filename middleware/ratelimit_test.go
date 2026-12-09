package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ariebrainware/basis-data-ltt/config"
	"github.com/gin-gonic/gin"
)

func TestRateLimiter_WithoutRedis(t *testing.T) {
	// Ensure no Redis client is available
	config.SetRedisClientForTesting(nil)
	defer config.SetRedisClientForTesting(nil)

	gin.SetMode(gin.TestMode)
	r := gin.New()

	rateLimiter := RateLimiter(RateLimitConfig{
		Limit:  5,
		Window: 15 * time.Minute,
	})

	r.Use(rateLimiter)
	r.GET("/test", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "success"})
	})

	// Without Redis the in-memory limiter still enforces the limit per IP.
	for i := 0; i < 10; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/test", nil)
		req.RemoteAddr = "192.168.1.1:1234"
		r.ServeHTTP(w, req)

		want := http.StatusOK
		if i >= 5 {
			want = http.StatusBadRequest
		}
		if w.Code != want {
			t.Errorf("Request %d: expected status %d, got %d", i+1, want, w.Code)
		}
	}

	// A different client IP has its own budget.
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/test", nil)
	req.RemoteAddr = "192.168.1.2:1234"
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("other IP: expected 200, got %d", w.Code)
	}
}

func TestMemoryLimiterWindowResets(t *testing.T) {
	m := newMemoryLimiter()
	now := time.Unix(1000, 0)
	for i := 0; i < 3; i++ {
		if !m.allow("k", 3, time.Minute, now) {
			t.Fatalf("request %d should pass", i+1)
		}
	}
	if m.allow("k", 3, time.Minute, now) {
		t.Fatal("4th request in window should be blocked")
	}
	if !m.allow("k", 3, time.Minute, now.Add(time.Minute)) {
		t.Fatal("new window should allow again")
	}
}

func TestRateLimiter_DefaultConfig(t *testing.T) {
	// Ensure no Redis client is available
	config.SetRedisClientForTesting(nil)
	defer config.SetRedisClientForTesting(nil)

	gin.SetMode(gin.TestMode)
	r := gin.New()

	// Use rate limiter with empty config to test defaults
	rateLimiter := RateLimiter(RateLimitConfig{})

	r.Use(rateLimiter)
	r.GET("/test", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "success"})
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/test", nil)
	req.RemoteAddr = "192.168.1.1:1234"
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
}

func TestResetRateLimit_NoRedis(t *testing.T) {
	config.SetRedisClientForTesting(nil)
	defer config.SetRedisClientForTesting(nil)

	err := ResetRateLimit("192.168.1.1", "/test")
	if err == nil {
		t.Error("Expected error when Redis not available, got nil")
	}
}
