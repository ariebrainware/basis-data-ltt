package middleware

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ariebrainware/basis-data-ltt/config"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
)

const (
	// Rate limiting defaults
	defaultRateLimit  = 5                // 5 attempts
	defaultRateWindow = 15 * time.Minute // per 15 minutes
)

// RateLimitConfig holds configuration for rate limiting
type RateLimitConfig struct {
	Limit  int
	Window time.Duration
}

// RateLimiter creates a rate limiting middleware
func RateLimiter(cfg RateLimitConfig) gin.HandlerFunc {
	if cfg.Limit == 0 {
		cfg.Limit = defaultRateLimit
	}
	if cfg.Window == 0 {
		cfg.Window = defaultRateWindow
	}

	// Per-process fallback used when Redis is missing or failing, so the
	// limit still holds (per instance) instead of letting every request in.
	mem := newMemoryLimiter()

	return func(c *gin.Context) {
		// Get client identifier (IP address)
		clientIP := c.ClientIP()
		endpoint := c.Request.URL.Path

		// Create rate limit key
		key := fmt.Sprintf("ratelimit:%s:%s", endpoint, clientIP)

		allowed, err := checkRateLimit(key, cfg.Limit, cfg.Window)
		if err != nil {
			util.LogSecurityEvent(util.SecurityEvent{
				EventType: util.EventSuspiciousActivity,
				IP:        clientIP,
				Message:   fmt.Sprintf("Rate limit check failed, using in-memory limiter: %v", err),
			})
		}
		if err != nil || config.GetRedisClient() == nil {
			allowed = mem.allow(key, cfg.Limit, cfg.Window, time.Now())
		}

		if !allowed {
			// Log rate limit exceeded
			util.LogRateLimitExceeded(util.RateLimitParams{Email: "", IP: clientIP, Endpoint: endpoint})

			util.CallUserError(c, util.APIErrorParams{
				Msg: "Too many requests. Please try again later.",
				Err: fmt.Errorf("rate limit exceeded"),
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// checkRateLimit checks if a request is within rate limits
// Returns true if allowed, false if rate limit exceeded
func checkRateLimit(key string, limit int, window time.Duration) (bool, error) {
	rdb := config.GetRedisClient()
	if rdb == nil {
		// The caller falls back to its in-memory limiter.
		return true, nil
	}

	ctx := context.Background()

	// Use Lua script for atomic rate limit check and increment
	// This prevents race conditions between multiple concurrent requests
	luaScript := `
		local key = KEYS[1]
		local limit = tonumber(ARGV[1])
		local window = tonumber(ARGV[2])
		
		local current = redis.call('GET', key)
		if current == false then
			redis.call('SET', key, 1, 'EX', window)
			return 1
		end
		
		current = tonumber(current)
		if current >= limit then
			return 0
		end
		
		redis.call('INCR', key)
		return 1
	`

	result, err := rdb.Eval(ctx, luaScript, []string{key}, limit, int(window.Seconds())).Int()
	if err != nil {
		return false, fmt.Errorf("failed to check rate limit: %w", err)
	}

	return result == 1, nil
}

// ResetRateLimit resets the rate limit for a given key (useful for testing or admin operations)
func ResetRateLimit(clientIP, endpoint string) error {
	rdb := config.GetRedisClient()
	if rdb == nil {
		return fmt.Errorf("redis not available")
	}

	key := fmt.Sprintf("ratelimit:%s:%s", endpoint, clientIP)
	ctx := context.Background()

	return rdb.Del(ctx, key).Err()
}

// memoryLimiter is a fixed-window counter kept in process memory.
type memoryLimiter struct {
	mu        sync.Mutex
	entries   map[string]memoryWindow
	lastSweep time.Time
}

type memoryWindow struct {
	count   int
	expires time.Time
}

func newMemoryLimiter() *memoryLimiter {
	return &memoryLimiter{entries: make(map[string]memoryWindow)}
}

func (m *memoryLimiter) allow(key string, limit int, window time.Duration, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Drop expired windows now and then so the map cannot grow without bound.
	if now.Sub(m.lastSweep) > time.Minute {
		for k, w := range m.entries {
			if !now.Before(w.expires) {
				delete(m.entries, k)
			}
		}
		m.lastSweep = now
	}

	w, ok := m.entries[key]
	if !ok || !now.Before(w.expires) {
		m.entries[key] = memoryWindow{count: 1, expires: now.Add(window)}
		return true
	}
	if w.count >= limit {
		return false
	}
	w.count++
	m.entries[key] = w
	return true
}
