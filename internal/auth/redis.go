package auth

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// NewRedisClient parses url, connects to Redis, and verifies the connection.
// The caller owns the client and must close it.
func NewRedisClient(url string) (*redis.Client, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parse FULLSTACK_REDIS_URL: %w", err)
	}

	client := redis.NewClient(opts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("connect to Redis: %w", err)
	}
	return client, nil
}

// redisRevocation stores revocations as Redis keys with a TTL. Consume uses
// SET NX, which gives refresh rotation an atomic check-and-revoke.
type redisRevocation struct {
	client *redis.Client
	prefix string
}

// NewRedisRevocation returns a RevocationStore backed by Redis. Keys are
// prefixed with keyPrefix followed by "jwt:revoke:".
func NewRedisRevocation(client *redis.Client, keyPrefix string) RevocationStore {
	return &redisRevocation{
		client: client,
		prefix: keyPrefix + "jwt:revoke:",
	}
}

func (r *redisRevocation) key(jti string) string {
	return r.prefix + jti
}

func (r *redisRevocation) Revoke(ctx context.Context, jti string, ttl time.Duration) error {
	if jti == "" || ttl <= 0 {
		return nil
	}
	return r.client.Set(ctx, r.key(jti), "1", ttl).Err()
}

func (r *redisRevocation) IsRevoked(ctx context.Context, jti string) (bool, error) {
	if jti == "" {
		return false, nil
	}
	n, err := r.client.Exists(ctx, r.key(jti)).Result()
	return n > 0, err
}

func (r *redisRevocation) Consume(ctx context.Context, jti string, ttl time.Duration) (bool, error) {
	if jti == "" || ttl <= 0 {
		return false, nil
	}
	return r.client.SetNX(ctx, r.key(jti), "1", ttl).Result()
}

// Close implements RevocationStore. The Redis client is owned by main.
func (r *redisRevocation) Close() error {
	return nil
}
