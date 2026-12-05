package util

import (
	"context"
	"fmt"
	"time"

	"github.com/ariebrainware/basis-data-ltt/config"
	"github.com/redis/go-redis/v9"
)

// addSessionToUserSetWithClient is the internal implementation that accepts a Redis client.
// This allows for dependency injection in tests.
func addSessionToUserSetWithClient(rdb *redis.Client, userID uint, token string, exp time.Duration) error {
	if rdb == nil {
		return nil
	}
	ctx := context.Background()
	userSetKey := fmt.Sprintf("user_sessions:%d", userID)
	if err := rdb.SAdd(ctx, userSetKey, token).Err(); err != nil {
		return err
	}
	return rdb.Expire(ctx, userSetKey, exp).Err()
}

// AddSessionToUserSet adds the session token to the per-user Redis set and
// sets the TTL to `exp` so the set expires when the last session expires.
func AddSessionToUserSet(userID uint, token string, exp time.Duration) error {
	return addSessionToUserSetWithClient(config.GetRedisClient(), userID, token, exp)
}

// removeSessionTokenFromUserSetWithClient is the internal implementation that accepts a Redis client.
// This allows for dependency injection in tests.
func removeSessionTokenFromUserSetWithClient(rdb *redis.Client, userID uint, token string) error {
	if rdb == nil {
		return nil
	}
	ctx := context.Background()
	userSetKey := fmt.Sprintf("user_sessions:%d", userID)
	return rdb.SRem(ctx, userSetKey, token).Err()
}

// RemoveSessionTokenFromUserSet removes a single session token from the per-user set.
func RemoveSessionTokenFromUserSet(userID uint, token string) error {
	return removeSessionTokenFromUserSetWithClient(config.GetRedisClient(), userID, token)
}

// invalidateUserSessionsWithClient is the internal implementation that accepts a Redis client.
// This allows for dependency injection in tests. Besides the tokens recorded
// in the per-user set it deletes the session:<token> keys for knownTokens,
// so a session survives revocation even when the set is missing or stale.
func invalidateUserSessionsWithClient(rdb *redis.Client, userID uint, knownTokens ...string) error {
	if rdb == nil {
		return nil
	}
	ctx := context.Background()
	userSetKey := fmt.Sprintf("user_sessions:%d", userID)
	members, err := rdb.SMembers(ctx, userSetKey).Result()
	if err != nil && err != redis.Nil {
		return err
	}
	keys := []string{userSetKey}
	seen := map[string]bool{}
	for _, tok := range append(members, knownTokens...) {
		if tok == "" || seen[tok] {
			continue
		}
		seen[tok] = true
		keys = append(keys, fmt.Sprintf("session:%s", tok))
	}
	return rdb.Del(ctx, keys...).Err()
}

// InvalidateUserSessions deletes all session:<token> keys for the given user
// (from the per-user set and from knownTokens) and removes the per-user set.
// It returns an error when Redis cannot be updated, in which case cached
// sessions may still be valid.
func InvalidateUserSessions(userID uint, knownTokens ...string) error {
	return invalidateUserSessionsWithClient(config.GetRedisClient(), userID, knownTokens...)
}
