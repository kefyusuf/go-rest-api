// Package testsupport centralizes opt-in integration test connections.
package testsupport

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// PostgresURL requires a dedicated, disposable database whose name ends in _test.
// DATABASE_URL is deliberately never consulted by the integration suite.
func PostgresURL(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("REQUIRE_INTEGRATION") == "1" {
			t.Fatal("TEST_DATABASE_URL required")
		}
		t.Skip("TEST_DATABASE_URL not set")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || !strings.HasSuffix(u.Path, "_test") {
		t.Fatal("TEST_DATABASE_URL must name a disposable PostgreSQL database ending in _test")
	}
	return dsn
}

// Redis uses an explicitly supplied disposable Redis instance. Each test package
// uses its own database number (1-5); never point this at a shared or live Redis.
func Redis(t *testing.T, db int) *redis.Client {
	t.Helper()
	dsn := os.Getenv("TEST_REDIS_URL")
	if dsn == "" {
		if os.Getenv("REQUIRE_INTEGRATION") == "1" {
			t.Fatal("TEST_REDIS_URL required")
		}
		t.Skip("TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(dsn)
	if err != nil {
		t.Fatal("invalid TEST_REDIS_URL")
	}
	opts.DB = db
	opts.ContextTimeoutEnabled = true
	opts.DialTimeout = 2 * time.Second
	opts.ReadTimeout = 2 * time.Second
	opts.WriteTimeout = 2 * time.Second
	client := redis.NewClient(opts)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		t.Fatalf("test Redis unavailable: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}
