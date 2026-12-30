package auth_test

import (
	"context"
	"github.com/kefyusuf/go-rest-api/internal/testsupport"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kefyusuf/go-rest-api/internal/auth"
)

// redisClient returns a Redis client connected to localhost. The test
// is skipped when Redis is not reachable, so the suite stays green
// on machines without a Redis daemon.
func redisClient(t *testing.T) *redis.Client {
	return testsupport.Redis(t, 1)
}

func TestRedisBlacklistRevokeAndCheck(t *testing.T) {
	client := redisClient(t)
	defer client.Close()

	jti := "test-revoke-" + time.Now().Format("150405.000000000")
	defer client.Del(context.Background(), "auth:blacklist:"+jti)

	bl := auth.NewRedisBlacklist(client)
	if bl.IsRevoked(jti) {
		t.Fatal("expected fresh jti to not be revoked")
	}

	expires := time.Now().Add(time.Hour)
	bl.Revoke(jti, expires)
	if !bl.IsRevoked(jti) {
		t.Fatal("expected revoked jti to be detected")
	}
}

func TestRedisBlacklistExpiredJtiIsNotRevoked(t *testing.T) {
	client := redisClient(t)
	defer client.Close()

	jti := "test-expired-" + time.Now().Format("150405.000000000")
	defer client.Del(context.Background(), "auth:blacklist:"+jti)

	bl := auth.NewRedisBlacklist(client)
	// Revoke with an already-expired timestamp: the implementation
	// should treat the call as a no-op because the underlying SET
	// with a non-positive TTL would be rejected by Redis.
	bl.Revoke(jti, time.Now().Add(-time.Minute))
	if bl.IsRevoked(jti) {
		t.Fatal("expected already-expired jti to not be revoked")
	}
}
