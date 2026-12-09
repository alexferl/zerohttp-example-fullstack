// Command api serves the JSON API and the embedded Solid SPA.
package main

import (
	"context"
	"log"

	"github.com/alexferl/zerohttp-example-fullstack/internal/api"
	"github.com/alexferl/zerohttp-example-fullstack/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	if cfg.DevMode {
		log.Print("development mode: using development secrets and seeding the demo account")
	} else if !cfg.SecureCookies {
		log.Print("warning: SECURE_COOKIES is false outside development; auth cookies may be sent over plain HTTP")
	}
	if cfg.TrustProxyHeaders {
		log.Print("warning: TRUST_PROXY_HEADERS=true; enable this only behind a trusted reverse proxy")
	}

	opts, closeDeps, err := newDependencies(context.Background(), cfg)
	if err != nil {
		log.Fatalf("dependencies: %v", err)
	}
	if closeDeps != nil {
		defer func() { _ = closeDeps() }()
		if cfg.MongoURL != "" {
			log.Print("MongoDB-backed data store enabled")
		}
		if cfg.RedisURL != "" {
			log.Print("Redis-backed token revocation and rate limiting enabled")
		}
		if cfg.TracerEnabled {
			log.Printf("OpenTelemetry tracing enabled (OTLP/gRPC %s, insecure=%t)", cfg.TracerEndpoint, cfg.TracerInsecure)
		}
	}
	if cfg.MetricsEnabled {
		log.Printf("Prometheus metrics enabled on %s/metrics", cfg.MetricsAddr)
	}
	if cfg.PprofEnabled {
		log.Print("pprof profiling enabled on /debug/pprof")
	}

	app := api.NewWithOptions(cfg, opts)
	if err := app.Start(); err != nil {
		log.Fatal(err)
	}
}
