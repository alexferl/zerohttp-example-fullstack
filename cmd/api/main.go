// Command api serves the JSON API and the embedded Solid SPA.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alexferl/zerohttp-example-fullstack/internal/api"
	"github.com/alexferl/zerohttp-example-fullstack/internal/config"
)

const shutdownTimeout = 10 * time.Second

func main() {
	cfg, err := config.Load()
	if err != nil {
		if errors.Is(err, config.ErrHelp) {
			return
		}
		log.Fatalf("config: %v", err)
	}

	if cfg.DevMode {
		log.Print("development mode: using development secrets and seeding the demo account")
	} else if !cfg.SecureCookies {
		log.Print("warning: FULLSTACK_SERVER_SECURE_COOKIES is false outside development; auth cookies may be sent over plain HTTP")
	}
	if cfg.TrustProxyHeaders {
		log.Print("warning: FULLSTACK_SERVER_TRUST_PROXY_HEADERS=true; enable this only behind a trusted reverse proxy")
	}

	opts, closeDeps, err := newDependencies(context.Background(), cfg)
	if err != nil {
		log.Fatalf("dependencies: %v", err)
	}
	if closeDeps != nil {
		if cfg.MongoURL != "" {
			log.Print("MongoDB-backed data store enabled")
		}
		if cfg.RedisURL != "" {
			log.Print("Redis-backed token revocation and rate limiting enabled")
		}
		if cfg.TracerEnabled {
			log.Printf("tracing enabled (service=%s, OTLP/gRPC %s, insecure=%t)",
				cfg.TracerServiceName, cfg.TracerEndpoint, cfg.TracerInsecure)
		}
	}
	if cfg.MetricsEnabled {
		log.Printf("Prometheus metrics enabled on %s/metrics", cfg.MetricsAddr)
	}
	if cfg.PprofEnabled {
		log.Print("pprof profiling enabled on /debug/pprof")
	}

	app, err := api.NewWithOptions(cfg, opts)
	if err != nil {
		if closeDeps != nil {
			err = errors.Join(err, closeDeps())
		}
		log.Fatalf("api: %v", err)
	}

	startErr := make(chan error, 1)
	go func() { startErr <- app.Start() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	var runErr error
	select {
	case runErr = <-startErr:
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		runErr = app.Shutdown(shutdownCtx)
		cancel()
	}
	stop()

	if closeDeps != nil {
		runErr = errors.Join(runErr, closeDeps())
	}
	if runErr != nil {
		log.Fatal(runErr)
	}
}
