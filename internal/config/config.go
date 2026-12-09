// Package config loads application configuration from a TOML file,
// environment variables, and command-line flags.
package config

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	zcconfig "github.com/alexferl/zerohttp-contrib/config"
)

// AppName is the application name. It drives the environment prefix, the
// config file search paths, the tracing service name, and the OpenAPI title.
const AppName = "fullstack"

// ErrHelp is returned by Load when the user passes --help or -h.
var ErrHelp = zcconfig.ErrHelp

// Config holds the server configuration.
type Config struct {
	// Addr is the address the HTTP server listens on.
	Addr string

	// JWTSecret is the HS256 signing key. It must be at least 32 bytes.
	JWTSecret []byte

	// CSRFKey is the HMAC key used to sign CSRF tokens. It must be at least
	// 32 bytes and stay stable across restarts.
	CSRFKey []byte

	// AccessTokenTTL is the lifetime of an access token.
	AccessTokenTTL time.Duration

	// RefreshTokenTTL is the lifetime of a refresh token.
	RefreshTokenTTL time.Duration

	// SecureCookies sets the Secure flag on auth cookies. It defaults to true
	// outside development and may be overridden with
	// FULLSTACK_SERVER_SECURE_COOKIES or [server].secure_cookies.
	SecureCookies bool

	// CompressEnabled registers the response compression middleware. Disable it
	// when a reverse proxy or load balancer in front of the app already
	// compresses responses.
	CompressEnabled bool

	// DevMode enables development conveniences: the committed development
	// secrets and the seeded demo account. It defaults to true when Addr is a
	// loopback address and false otherwise. Set FULLSTACK_SERVER_DEV_MODE or
	// [server].dev_mode to override.
	DevMode bool

	// TrustProxyHeaders makes the rate limiter key requests by the first
	// X-Forwarded-For address. Only enable this when a trusted reverse proxy
	// overwrites that header; otherwise clients can spoof it.
	TrustProxyHeaders bool

	// RedisURL enables Redis-backed token revocation and rate limiting. When
	// empty, both use in-process memory.
	RedisURL string

	// RedisKeyPrefix is prepended to Redis keys.
	RedisKeyPrefix string

	// MongoURL selects the MongoDB-backed data store. When empty, the server
	// uses the in-memory store.
	MongoURL string

	// MongoDatabase is the database name used with MongoURL.
	MongoDatabase string

	// MetricsEnabled enables Prometheus metrics. When enabled, an additional
	// listener on MetricsAddr serves /metrics.
	MetricsEnabled bool

	// MetricsAddr is the address for the dedicated metrics listener.
	MetricsAddr string

	// TracerEnabled enables OpenTelemetry tracing exported over OTLP/gRPC.
	TracerEnabled bool

	// TracerServiceName is the service.name reported to the tracing backend.
	TracerServiceName string

	// TracerEndpoint is the OTLP/gRPC collector address.
	TracerEndpoint string

	// TracerInsecure disables TLS for the OTLP/gRPC connection.
	TracerInsecure bool

	// RateLimitPublicRate and RateLimitPublicWindow bound requests to /api/ per
	// client key. Zero uses the default; a negative rate disables the public
	// tier.
	RateLimitPublicRate   int
	RateLimitPublicWindow time.Duration

	// RateLimitAuthRate and RateLimitAuthWindow bound credential-endpoint
	// requests per client key. A non-positive rate uses the default.
	RateLimitAuthRate   int
	RateLimitAuthWindow time.Duration

	// PprofEnabled exposes the Go runtime profiling endpoints under
	// /debug/pprof. Basic auth is on by default; when PprofPassword is empty a
	// password is generated at startup.
	PprofEnabled  bool
	PprofUsername string
	PprofPassword string
}

// fileConfig mirrors the nested TOML structure.
type fileConfig struct {
	Server    serverConfig    `mapstructure:"server"`
	Auth      authConfig      `mapstructure:"auth"`
	Redis     redisConfig     `mapstructure:"redis"`
	Mongo     mongoConfig     `mapstructure:"mongo"`
	Metrics   metricsConfig   `mapstructure:"metrics"`
	Tracer    tracerConfig    `mapstructure:"tracer"`
	RateLimit rateLimitConfig `mapstructure:"rate_limit"`
	Pprof     pprofConfig     `mapstructure:"pprof"`
}

type serverConfig struct {
	Addr              string `mapstructure:"addr" flag:"addr" usage:"HTTP server address"`
	DevMode           bool   `mapstructure:"dev_mode" flag:"dev-mode" usage:"enable development mode"`
	SecureCookies     bool   `mapstructure:"secure_cookies" flag:"secure-cookies" usage:"set the Secure flag on cookies"`
	CompressEnabled   bool   `mapstructure:"compress_enabled" flag:"compress-enabled" usage:"compress responses (disable when a proxy already does)"`
	TrustProxyHeaders bool   `mapstructure:"trust_proxy_headers" flag:"trust-proxy-headers" usage:"key rate limits by X-Forwarded-For"`
}

type authConfig struct {
	JWTSecret       string        `mapstructure:"jwt_secret" flag:"jwt-secret" usage:"HS256 signing key"`
	CSRFKey         string        `mapstructure:"csrf_key" flag:"csrf-key" usage:"CSRF HMAC key"`
	AccessTokenTTL  time.Duration `mapstructure:"access_token_ttl" flag:"access-token-ttl" usage:"access token lifetime"`
	RefreshTokenTTL time.Duration `mapstructure:"refresh_token_ttl" flag:"refresh-token-ttl" usage:"refresh token lifetime"`
}

type redisConfig struct {
	URL       string `mapstructure:"url" flag:"redis-url" usage:"Redis URL for shared revocation and rate limiting"`
	KeyPrefix string `mapstructure:"key_prefix" flag:"redis-key-prefix" usage:"prefix for Redis keys"`
}

type mongoConfig struct {
	URL      string `mapstructure:"url" flag:"mongo-url" usage:"MongoDB URL; enables the MongoDB data store"`
	Database string `mapstructure:"database" flag:"mongo-database" usage:"MongoDB database name"`
}

type metricsConfig struct {
	Enabled bool   `mapstructure:"enabled" flag:"metrics-enabled" usage:"enable Prometheus metrics"`
	Addr    string `mapstructure:"addr" flag:"metrics-addr" usage:"dedicated metrics listener address"`
}

type tracerConfig struct {
	Enabled     bool   `mapstructure:"enabled" flag:"tracer-enabled" usage:"enable OpenTelemetry tracing"`
	ServiceName string `mapstructure:"service_name" flag:"tracer-service-name" usage:"OpenTelemetry service name"`
	Endpoint    string `mapstructure:"endpoint" flag:"tracer-endpoint" usage:"OTLP/gRPC collector address"`
	Insecure    bool   `mapstructure:"insecure" flag:"tracer-insecure" usage:"disable TLS for OTLP/gRPC"`
}

type rateLimitConfig struct {
	PublicRate   int           `mapstructure:"public_rate" flag:"rate-limit-public-rate" usage:"requests per window to /api/ (0 uses the default)"`
	PublicWindow time.Duration `mapstructure:"public_window" flag:"rate-limit-public-window" usage:"public rate limit window"`
	AuthRate     int           `mapstructure:"auth_rate" flag:"rate-limit-auth-rate" usage:"requests per window to credential endpoints"`
	AuthWindow   time.Duration `mapstructure:"auth_window" flag:"rate-limit-auth-window" usage:"credential rate limit window"`
}

type pprofConfig struct {
	Enabled  bool   `mapstructure:"enabled" flag:"pprof-enabled" usage:"expose /debug/pprof"`
	Username string `mapstructure:"username" flag:"pprof-username" usage:"pprof basic auth username"`
	Password string `mapstructure:"password" flag:"pprof-password" usage:"pprof basic auth password"`
}

// DevelopmentJWTSecret and DevelopmentCSRFKey are used in development when the
// corresponding environment variables are unset. Outside development the
// server refuses to start with them.
var (
	DevelopmentJWTSecret = []byte("development-jwt-secret-change-me-please")
	DevelopmentCSRFKey   = []byte("development-csrf-key-change-me-please")
)

// Default token lifetimes and settings.
const (
	DefaultAddr              = "localhost:8080"
	DefaultAccessTokenTTL    = 15 * time.Minute
	DefaultRefreshTokenTTL   = 7 * 24 * time.Hour
	DefaultRedisKeyPrefix    = "zerohttp-example-fullstack:"
	DefaultMongoDatabase     = "zerohttp-example-fullstack"
	DefaultMetricsAddr       = "localhost:9090"
	DefaultTracerServiceName = AppName
	DefaultTracerEndpoint    = "localhost:4317"
	DefaultPublicRateLimit   = 600
	DefaultAuthRateLimit     = 60
	DefaultRateWindow        = time.Minute
)

// Load reads configuration from a TOML file, environment variables, and
// command-line flags, in that order of increasing priority.
//
// The config file is selected by --config, then FULLSTACK_CONFIG, then a
// config.toml found in ., /etc/fullstack/, or $HOME/.config/fullstack.
//
// Environment variables use the FULLSTACK_ prefix and the dotted config path
// with dots replaced by underscores, for example FULLSTACK_SERVER_ADDR.
func Load() (Config, error) {
	fc := defaultFileConfig()

	loader := zcconfig.New(AppName)
	if err := loader.Register(&fc); err != nil {
		return Config{}, fmt.Errorf("register config: %w", err)
	}
	if err := loader.Load(); err != nil {
		return Config{}, err
	}
	if err := loader.Unmarshal(&fc); err != nil {
		return Config{}, err
	}

	cfg := Config{
		Addr:                  fc.Server.Addr,
		JWTSecret:             []byte(fc.Auth.JWTSecret),
		CSRFKey:               []byte(fc.Auth.CSRFKey),
		AccessTokenTTL:        fc.Auth.AccessTokenTTL,
		RefreshTokenTTL:       fc.Auth.RefreshTokenTTL,
		SecureCookies:         fc.Server.SecureCookies,
		CompressEnabled:       fc.Server.CompressEnabled,
		DevMode:               fc.Server.DevMode,
		TrustProxyHeaders:     fc.Server.TrustProxyHeaders,
		RedisURL:              fc.Redis.URL,
		RedisKeyPrefix:        fc.Redis.KeyPrefix,
		MongoURL:              fc.Mongo.URL,
		MongoDatabase:         fc.Mongo.Database,
		MetricsEnabled:        fc.Metrics.Enabled,
		MetricsAddr:           fc.Metrics.Addr,
		TracerEnabled:         fc.Tracer.Enabled,
		TracerServiceName:     fc.Tracer.ServiceName,
		TracerEndpoint:        fc.Tracer.Endpoint,
		TracerInsecure:        fc.Tracer.Insecure,
		RateLimitPublicRate:   fc.RateLimit.PublicRate,
		RateLimitPublicWindow: fc.RateLimit.PublicWindow,
		RateLimitAuthRate:     fc.RateLimit.AuthRate,
		RateLimitAuthWindow:   fc.RateLimit.AuthWindow,
		PprofEnabled:          fc.Pprof.Enabled,
		PprofUsername:         fc.Pprof.Username,
		PprofPassword:         fc.Pprof.Password,
	}

	// dev_mode and secure_cookies have computed defaults, so resolve them
	// only when a flag, environment variable, or file did not set them.
	cfg.DevMode = resolveBool(loader, "dev-mode", "server.dev_mode", isLoopbackAddr(cfg.Addr))
	cfg.SecureCookies = resolveBool(loader, "secure-cookies", "server.secure_cookies", !cfg.DevMode)

	if cfg.DevMode {
		if len(cfg.JWTSecret) == 0 {
			cfg.JWTSecret = DevelopmentJWTSecret
		}
		if len(cfg.CSRFKey) == 0 {
			cfg.CSRFKey = DevelopmentCSRFKey
		}
	} else {
		if len(cfg.JWTSecret) == 0 {
			return Config{}, fmt.Errorf("FULLSTACK_AUTH_JWT_SECRET is required when FULLSTACK_SERVER_DEV_MODE is false (set it, or set FULLSTACK_SERVER_DEV_MODE=true for local development)")
		}
		if bytes.Equal(cfg.JWTSecret, DevelopmentJWTSecret) {
			return Config{}, fmt.Errorf("FULLSTACK_AUTH_JWT_SECRET must not be the development value when FULLSTACK_SERVER_DEV_MODE is false")
		}
		if len(cfg.CSRFKey) == 0 {
			return Config{}, fmt.Errorf("FULLSTACK_AUTH_CSRF_KEY is required when FULLSTACK_SERVER_DEV_MODE is false (set it, or set FULLSTACK_SERVER_DEV_MODE=true for local development)")
		}
		if bytes.Equal(cfg.CSRFKey, DevelopmentCSRFKey) {
			return Config{}, fmt.Errorf("FULLSTACK_AUTH_CSRF_KEY must not be the development value when FULLSTACK_SERVER_DEV_MODE is false")
		}
	}

	if cfg.AccessTokenTTL <= 0 {
		return Config{}, fmt.Errorf("FULLSTACK_AUTH_ACCESS_TOKEN_TTL must be positive, got %s", cfg.AccessTokenTTL)
	}
	if cfg.RefreshTokenTTL <= 0 {
		return Config{}, fmt.Errorf("FULLSTACK_AUTH_REFRESH_TOKEN_TTL must be positive, got %s", cfg.RefreshTokenTTL)
	}
	if len(cfg.JWTSecret) < 32 {
		return Config{}, fmt.Errorf("FULLSTACK_AUTH_JWT_SECRET must be at least 32 bytes, got %d", len(cfg.JWTSecret))
	}
	if len(cfg.CSRFKey) < 32 {
		return Config{}, fmt.Errorf("FULLSTACK_AUTH_CSRF_KEY must be at least 32 bytes, got %d", len(cfg.CSRFKey))
	}

	return cfg, nil
}

func defaultFileConfig() fileConfig {
	return fileConfig{
		Server: serverConfig{
			Addr:            DefaultAddr,
			CompressEnabled: true,
		},
		Auth: authConfig{
			AccessTokenTTL:  DefaultAccessTokenTTL,
			RefreshTokenTTL: DefaultRefreshTokenTTL,
		},
		Redis: redisConfig{KeyPrefix: DefaultRedisKeyPrefix},
		Mongo: mongoConfig{Database: DefaultMongoDatabase},
		Metrics: metricsConfig{
			Enabled: true,
			Addr:    DefaultMetricsAddr,
		},
		Tracer: tracerConfig{
			ServiceName: DefaultTracerServiceName,
			Endpoint:    DefaultTracerEndpoint,
		},
		RateLimit: rateLimitConfig{
			PublicRate:   DefaultPublicRateLimit,
			PublicWindow: DefaultRateWindow,
			AuthRate:     DefaultAuthRateLimit,
			AuthWindow:   DefaultRateWindow,
		},
	}
}

// resolveBool returns an explicitly configured boolean, or fallback when the
// flag, environment variable, and config file all leave it unset.
func resolveBool(loader *zcconfig.Loader, flag, key string, fallback bool) bool {
	if loader.FlagSet().Changed(flag) ||
		os.Getenv(loader.EnvName(key)) != "" ||
		loader.Viper().InConfig(key) {
		return loader.GetBool(key)
	}
	return fallback
}

// isLoopbackAddr reports whether addr points at a loopback interface. It
// accepts addresses with or without a port.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
