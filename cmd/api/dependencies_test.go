package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/alexferl/zerohttp-example-fullstack/internal/config"
	"github.com/alexferl/zerohttp-example-fullstack/internal/store"
)

func TestNewDependenciesWithoutRedisOrMongo(t *testing.T) {
	opts, closeFn, err := newDependencies(context.Background(), config.Config{})
	if err != nil {
		t.Fatalf("newDependencies: %v", err)
	}
	if opts.Revocation != nil || opts.RateLimitStore != nil ||
		opts.PublicRateLimitStore != nil || opts.DataStore != nil || opts.Tracer != nil {
		t.Fatalf("opts = %+v, want nil stores", opts)
	}
	if closeFn != nil {
		t.Fatal("closeFn is non-nil without Redis, MongoDB, or tracing")
	}
}

func TestNewDependenciesInvalidRedisURL(t *testing.T) {
	if _, _, err := newDependencies(context.Background(), config.Config{RedisURL: "not-a-url"}); err == nil {
		t.Fatal("newDependencies accepted an invalid Redis URL")
	}
}

func TestNewDependenciesMongoIntegration(t *testing.T) {
	uri := os.Getenv("MONGO_URL")
	if uri == "" {
		t.Skip("MONGO_URL is not set")
	}

	opts, closeFn, err := newDependencies(context.Background(), config.Config{
		MongoURL:      uri,
		MongoDatabase: fmt.Sprintf("zerohttp-example-fullstack-test-%d", time.Now().UnixNano()),
	})
	if err != nil {
		t.Fatalf("newDependencies: %v", err)
	}
	if opts.DataStore == nil || closeFn == nil {
		t.Fatal("MongoDB data store or close function not set")
	}
	defer func() { _ = closeFn() }()

	if _, err := opts.DataStore.CreateUser(context.Background(), store.User{
		Name:  "Test",
		Email: "test@example.com",
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
}

func TestNewDependenciesRedisIntegration(t *testing.T) {
	url := os.Getenv("REDIS_URL")
	if url == "" {
		t.Skip("REDIS_URL is not set")
	}

	opts, closeFn, err := newDependencies(context.Background(), config.Config{
		RedisURL:       url,
		RedisKeyPrefix: fmt.Sprintf("zerohttp-example-fullstack-test-%d:", time.Now().UnixNano()),
	})
	if err != nil {
		t.Fatalf("newDependencies: %v", err)
	}
	if opts.Revocation == nil || opts.RateLimitStore == nil ||
		opts.PublicRateLimitStore == nil || opts.RedisPing == nil || closeFn == nil {
		t.Fatalf("stores: revocation=%v ratelimit=%v public=%v ping=%v close=%v, want all set",
			opts.Revocation != nil, opts.RateLimitStore != nil, opts.PublicRateLimitStore != nil,
			opts.RedisPing != nil, closeFn != nil)
	}
	defer func() { _ = closeFn() }()

	ctx := context.Background()
	if err := opts.RedisPing(ctx); err != nil {
		t.Fatalf("RedisPing: %v", err)
	}
	if err := opts.Revocation.Revoke(ctx, "jti-1", time.Minute); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	revoked, err := opts.Revocation.IsRevoked(ctx, "jti-1")
	if err != nil || !revoked {
		t.Fatalf("IsRevoked = (%v, %v), want (true, nil)", revoked, err)
	}
}
