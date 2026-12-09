package auth

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestNewRedisClientInvalidURL(t *testing.T) {
	if _, err := NewRedisClient("not-a-redis-url"); err == nil {
		t.Fatal("NewRedisClient accepted an invalid URL")
	}
}

func TestRedisRevocationIntegration(t *testing.T) {
	url := os.Getenv("REDIS_URL")
	if url == "" {
		t.Skip("REDIS_URL is not set")
	}

	client, err := NewRedisClient(url)
	if err != nil {
		t.Fatalf("NewRedisClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	prefix := fmt.Sprintf("zerohttp-example-fullstack-test-%d:", time.Now().UnixNano())
	store := NewRedisRevocation(client, prefix)
	ctx := context.Background()

	if err := store.Revoke(ctx, "jti-1", time.Minute); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	revoked, err := store.IsRevoked(ctx, "jti-1")
	if err != nil || !revoked {
		t.Fatalf("IsRevoked(jti-1) = (%v, %v), want (true, nil)", revoked, err)
	}

	revoked, err = store.IsRevoked(ctx, "jti-other")
	if err != nil || revoked {
		t.Fatalf("IsRevoked(jti-other) = (%v, %v), want (false, nil)", revoked, err)
	}

	consumed, err := store.Consume(ctx, "jti-consume", time.Minute)
	if err != nil || !consumed {
		t.Fatalf("Consume(jti-consume) = (%v, %v), want (true, nil)", consumed, err)
	}
	consumed, err = store.Consume(ctx, "jti-consume", time.Minute)
	if err != nil || consumed {
		t.Fatalf("second Consume(jti-consume) = (%v, %v), want (false, nil)", consumed, err)
	}
}
