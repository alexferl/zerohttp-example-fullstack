package main

import (
	"context"
	"errors"

	redisratelimit "go.zerohttp.dev/contrib/middleware/ratelimit/redis/v2"
	zctracer "go.zerohttp.dev/contrib/middleware/tracer/otel/v2"

	"go.zerohttp.dev/example-fullstack/internal/api"
	"go.zerohttp.dev/example-fullstack/internal/auth"
	"go.zerohttp.dev/example-fullstack/internal/config"
	"go.zerohttp.dev/example-fullstack/internal/store"
)

// newDependencies wires the optional Redis-backed stores, the MongoDB data
// store, and the OpenTelemetry tracer. Without FULLSTACK_REDIS_URL,
// FULLSTACK_MONGO_URL, or FULLSTACK_TRACER_ENABLED they stay in-process or
// disabled. The returned close function owns the Redis client, the MongoDB
// client, and the tracer exporter; it is nil when none of them is configured.
func newDependencies(ctx context.Context, cfg config.Config) (api.Options, func() error, error) {
	opts := api.Options{}
	var closers []func() error

	closeAll := func() error {
		var errs []error
		for _, close := range closers {
			errs = append(errs, close())
		}
		return errors.Join(errs...)
	}
	// fail closes anything already opened before returning the error.
	fail := func(err error) (api.Options, func() error, error) {
		_ = closeAll()
		return api.Options{}, nil, err
	}

	if cfg.MongoURL != "" {
		mongo, err := store.NewMongo(ctx, cfg.MongoURL, cfg.MongoDatabase)
		if err != nil {
			return fail(err)
		}
		opts.DataStore = mongo
		closers = append(closers, func() error {
			return mongo.Close(context.WithoutCancel(ctx))
		})
	}

	if cfg.TracerEnabled {
		tracerImpl, shutdown, err := zctracer.NewGRPCDefault(
			ctx, cfg.TracerServiceName, cfg.TracerEndpoint, cfg.TracerInsecure,
		)
		if err != nil {
			return fail(err)
		}
		opts.Tracer = tracerImpl
		closers = append(closers, func() error {
			shutdown()
			return nil
		})
	}

	if cfg.RedisURL != "" {
		client, err := auth.NewRedisClient(cfg.RedisURL)
		if err != nil {
			return fail(err)
		}

		opts.PublicRateLimitStore = redisratelimit.New(client, redisratelimit.Config{
			KeyPrefix: cfg.RedisKeyPrefix + "ratelimit:api:",
		})
		opts.RateLimitStore = redisratelimit.New(client, redisratelimit.Config{
			KeyPrefix: cfg.RedisKeyPrefix + "ratelimit:auth:",
		})
		opts.Revocation = auth.NewRedisRevocation(client, cfg.RedisKeyPrefix)
		opts.RedisPing = func(ctx context.Context) error {
			return client.Ping(ctx).Err()
		}
		closers = append(closers, client.Close)
	}

	if len(closers) == 0 {
		return opts, nil, nil
	}
	return opts, closeAll, nil
}
