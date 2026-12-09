// Package config loads application configuration from a TOML file,
// environment variables, and command-line flags.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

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
	// outside development and may be overridden with SECURE_COOKIES or
	// [server].secure_cookies.
	SecureCookies bool

	// CompressEnabled registers the response compression middleware. Disable it
	// when a reverse proxy or load balancer in front of the app already
	// compresses responses.
	CompressEnabled bool

	// DevMode enables development conveniences: the committed development
	// secrets and the seeded demo account. It defaults to true when Addr is a
	// loopback address and false otherwise. Set DEV_MODE or [server].dev_mode
	// to override.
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
	Addr              string `mapstructure:"addr"`
	TrustProxyHeaders bool   `mapstructure:"trust_proxy_headers"`
}

type authConfig struct {
	JWTSecret       string        `mapstructure:"jwt_secret"`
	CSRFKey         string        `mapstructure:"csrf_key"`
	AccessTokenTTL  time.Duration `mapstructure:"access_token_ttl"`
	RefreshTokenTTL time.Duration `mapstructure:"refresh_token_ttl"`
}

type redisConfig struct {
	URL       string `mapstructure:"url"`
	KeyPrefix string `mapstructure:"key_prefix"`
}

type mongoConfig struct {
	URL      string `mapstructure:"url"`
	Database string `mapstructure:"database"`
}

type metricsConfig struct {
	Enabled bool   `mapstructure:"enabled"`
	Addr    string `mapstructure:"addr"`
}

type tracerConfig struct {
	Enabled  bool   `mapstructure:"enabled"`
	Endpoint string `mapstructure:"endpoint"`
	Insecure bool   `mapstructure:"insecure"`
}

type rateLimitConfig struct {
	PublicRate   int           `mapstructure:"public_rate"`
	PublicWindow time.Duration `mapstructure:"public_window"`
	AuthRate     int           `mapstructure:"auth_rate"`
	AuthWindow   time.Duration `mapstructure:"auth_window"`
}

type pprofConfig struct {
	Enabled  bool   `mapstructure:"enabled"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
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
	DefaultAddr            = "localhost:8080"
	DefaultAccessTokenTTL  = 15 * time.Minute
	DefaultRefreshTokenTTL = 7 * 24 * time.Hour
	DefaultRedisKeyPrefix  = "zerohttp-example-fullstack:"
	DefaultMongoDatabase   = "zerohttp-example-fullstack"
	DefaultMetricsAddr     = "localhost:9090"
	DefaultTracerEndpoint  = "localhost:4317"
	DefaultPublicRateLimit = 600
	DefaultAuthRateLimit   = 60
	DefaultRateWindow      = time.Minute
)

// Environment variable names. They deliberately stay unprefixed to match the
// container examples; the TOML keys are nested under [server], [auth], and
// [redis].
var envBindings = map[string]string{
	"server.addr":                "ADDR",
	"server.dev_mode":            "DEV_MODE",
	"server.secure_cookies":      "SECURE_COOKIES",
	"server.trust_proxy_headers": "TRUST_PROXY_HEADERS",
	"server.compress_enabled":    "COMPRESS_ENABLED",
	"auth.jwt_secret":            "JWT_SECRET",
	"auth.csrf_key":              "CSRF_KEY",
	"auth.access_token_ttl":      "ACCESS_TOKEN_TTL",
	"auth.refresh_token_ttl":     "REFRESH_TOKEN_TTL",
	"redis.url":                  "REDIS_URL",
	"redis.key_prefix":           "REDIS_KEY_PREFIX",
	"mongo.url":                  "MONGO_URL",
	"mongo.database":             "MONGO_DATABASE",
	"metrics.enabled":            "METRICS_ENABLED",
	"metrics.addr":               "METRICS_ADDR",
	"tracer.enabled":             "TRACER_ENABLED",
	"tracer.endpoint":            "TRACER_ENDPOINT",
	"tracer.insecure":            "TRACER_INSECURE",
	"rate_limit.public_rate":     "RATE_LIMIT_PUBLIC_RATE",
	"rate_limit.public_window":   "RATE_LIMIT_PUBLIC_WINDOW",
	"rate_limit.auth_rate":       "RATE_LIMIT_AUTH_RATE",
	"rate_limit.auth_window":     "RATE_LIMIT_AUTH_WINDOW",
	"pprof.enabled":              "PPROF_ENABLED",
	"pprof.username":             "PPROF_USERNAME",
	"pprof.password":             "PPROF_PASSWORD",
}

// Load reads configuration from a TOML file, environment variables, and
// command-line flags, in that order of increasing priority.
//
// The config file is selected by --config, then CONFIG, then a config.toml
// found in ., /etc/zerohttp-example-fullstack/, or $HOME/.config/zerohttp-example-fullstack.
//
// Environment variables:
//
//	ADDR                server address (default "localhost:8080")
//	DEV_MODE            enable development secrets and demo account; defaults
//	                    to true for loopback addresses, false otherwise
//	JWT_SECRET          HS256 signing key, at least 32 bytes; required when
//	                    DEV_MODE is false
//	CSRF_KEY            CSRF HMAC key, at least 32 bytes; required when
//	                    DEV_MODE is false
//	ACCESS_TOKEN_TTL    access token lifetime (default "15m")
//	REFRESH_TOKEN_TTL   refresh token lifetime (default "168h")
//	SECURE_COOKIES      set the Secure flag on cookies (default: true outside
//	                    development, false in development)
//	COMPRESS_ENABLED    compress responses; set false when a proxy does it
//	                    (default true)
//	TRUST_PROXY_HEADERS key rate limits by X-Forwarded-For (default false;
//	                    only enable behind a trusted proxy)
//	REDIS_URL           enable Redis-backed revocation and rate limiting
//	REDIS_KEY_PREFIX    prefix for Redis keys (default "zerohttp-example-fullstack:")
//	MONGO_URL           enable the MongoDB data store
//	MONGO_DATABASE      MongoDB database name (default "zerohttp-example-fullstack")
//	METRICS_ENABLED     enable Prometheus metrics (default true)
//	METRICS_ADDR        dedicated metrics listener (default "localhost:9090")
//	TRACER_ENABLED      enable OpenTelemetry tracing (default false)
//	TRACER_ENDPOINT     OTLP/gRPC collector address (default "localhost:4317")
//	TRACER_INSECURE     disable TLS for the OTLP/gRPC connection (default true)
//	RATE_LIMIT_PUBLIC_RATE    requests per window to /api/ (default 120)
//	RATE_LIMIT_PUBLIC_WINDOW  window for the public tier (default "1m")
//	RATE_LIMIT_AUTH_RATE      requests per window to credential endpoints (default 20)
//	RATE_LIMIT_AUTH_WINDOW    window for the credential tier (default "1m")
//	PPROF_ENABLED             expose /debug/pprof (default false)
//	PPROF_USERNAME            pprof basic auth username (default "pprof")
//	PPROF_PASSWORD            pprof basic auth password (auto-generated by default)
func Load() (Config, error) {
	fs := pflag.NewFlagSet("zerohttp-example-fullstack", pflag.ContinueOnError)
	configPath := fs.String("config", "", "path to config file (default: ./config.toml)")
	addr := fs.String("addr", DefaultAddr, "HTTP server address")
	devMode := fs.Bool("dev-mode", false, "enable development mode")
	jwtSecret := fs.String("jwt-secret", "", "HS256 signing key")
	csrfKey := fs.String("csrf-key", "", "CSRF HMAC key")
	accessTTL := fs.Duration("access-token-ttl", DefaultAccessTokenTTL, "access token lifetime")
	refreshTTL := fs.Duration("refresh-token-ttl", DefaultRefreshTokenTTL, "refresh token lifetime")
	secureCookies := fs.Bool("secure-cookies", false, "set the Secure flag on cookies")
	trustProxyHeaders := fs.Bool("trust-proxy-headers", false, "key rate limits by X-Forwarded-For")
	compressEnabled := fs.Bool("compress-enabled", true, "compress responses (disable when a proxy already does)")
	redisURL := fs.String("redis-url", "", "Redis URL for shared revocation and rate limiting")
	redisKeyPrefix := fs.String("redis-key-prefix", DefaultRedisKeyPrefix, "prefix for Redis keys")
	mongoURL := fs.String("mongo-url", "", "MongoDB URL; enables the MongoDB data store")
	mongoDatabase := fs.String("mongo-database", DefaultMongoDatabase, "MongoDB database name")
	metricsEnabled := fs.Bool("metrics-enabled", true, "enable Prometheus metrics")
	metricsAddr := fs.String("metrics-addr", DefaultMetricsAddr, "dedicated metrics listener address")
	tracerEnabled := fs.Bool("tracer-enabled", false, "enable OpenTelemetry tracing")
	tracerEndpoint := fs.String("tracer-endpoint", DefaultTracerEndpoint, "OTLP/gRPC collector address")
	tracerInsecure := fs.Bool("tracer-insecure", false, "disable TLS for OTLP/gRPC")
	publicRate := fs.Int("rate-limit-public-rate", DefaultPublicRateLimit, "requests per window to /api/ (0 uses the default)")
	publicWindow := fs.Duration("rate-limit-public-window", DefaultRateWindow, "public rate limit window")
	authRate := fs.Int("rate-limit-auth-rate", DefaultAuthRateLimit, "requests per window to credential endpoints")
	authWindow := fs.Duration("rate-limit-auth-window", DefaultRateWindow, "credential rate limit window")
	pprofEnabled := fs.Bool("pprof-enabled", false, "expose /debug/pprof")
	pprofUsername := fs.String("pprof-username", "", "pprof basic auth username")
	pprofPassword := fs.String("pprof-password", "", "pprof basic auth password")

	if err := fs.Parse(os.Args[1:]); err != nil {
		return Config{}, fmt.Errorf("parse flags: %w", err)
	}

	path := *configPath
	if path == "" {
		path = os.Getenv("CONFIG")
	}

	v := viper.New()
	v.SetConfigType("toml")
	v.SetDefault("server.addr", DefaultAddr)
	v.SetDefault("auth.access_token_ttl", DefaultAccessTokenTTL)
	v.SetDefault("auth.refresh_token_ttl", DefaultRefreshTokenTTL)
	v.SetDefault("redis.key_prefix", DefaultRedisKeyPrefix)
	v.SetDefault("mongo.database", DefaultMongoDatabase)
	v.SetDefault("metrics.addr", DefaultMetricsAddr)
	v.SetDefault("tracer.endpoint", DefaultTracerEndpoint)
	v.SetDefault("rate_limit.public_rate", DefaultPublicRateLimit)
	v.SetDefault("rate_limit.public_window", DefaultRateWindow)
	v.SetDefault("rate_limit.auth_rate", DefaultAuthRateLimit)
	v.SetDefault("rate_limit.auth_window", DefaultRateWindow)
	v.SetDefault("pprof.enabled", false)

	if path != "" {
		if ext := strings.ToLower(filepath.Ext(path)); ext != ".toml" {
			return Config{}, fmt.Errorf("config file %q must have a .toml extension", path)
		}
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			return Config{}, fmt.Errorf("read config file %q: %w", path, err)
		}
	} else {
		v.SetConfigName("config")
		v.AddConfigPath(".")
		v.AddConfigPath("/etc/zerohttp-example-fullstack/")
		v.AddConfigPath("$HOME/.config/zerohttp-example-fullstack")
		if err := v.ReadInConfig(); err != nil {
			if _, ok := errors.AsType[viper.ConfigFileNotFoundError](err); !ok {
				return Config{}, fmt.Errorf("read config file: %w", err)
			}
		}
	}

	for key, env := range envBindings {
		if err := v.BindEnv(key, env); err != nil {
			return Config{}, fmt.Errorf("bind %s to %s: %w", key, env, err)
		}
	}

	var fc fileConfig
	if err := v.Unmarshal(&fc); err != nil {
		return Config{}, fmt.Errorf("unmarshal config: %w", err)
	}

	cfg := Config{
		Addr:                  fc.Server.Addr,
		JWTSecret:             []byte(fc.Auth.JWTSecret),
		CSRFKey:               []byte(fc.Auth.CSRFKey),
		AccessTokenTTL:        fc.Auth.AccessTokenTTL,
		RefreshTokenTTL:       fc.Auth.RefreshTokenTTL,
		TrustProxyHeaders:     fc.Server.TrustProxyHeaders,
		RedisURL:              fc.Redis.URL,
		RedisKeyPrefix:        fc.Redis.KeyPrefix,
		MongoURL:              fc.Mongo.URL,
		MongoDatabase:         fc.Mongo.Database,
		MetricsAddr:           fc.Metrics.Addr,
		TracerEndpoint:        fc.Tracer.Endpoint,
		TracerInsecure:        fc.Tracer.Insecure,
		RateLimitPublicRate:   fc.RateLimit.PublicRate,
		RateLimitPublicWindow: fc.RateLimit.PublicWindow,
		RateLimitAuthRate:     fc.RateLimit.AuthRate,
		RateLimitAuthWindow:   fc.RateLimit.AuthWindow,
		PprofUsername:         fc.Pprof.Username,
		PprofPassword:         fc.Pprof.Password,
	}
	if fs.Changed("addr") {
		cfg.Addr = *addr
	}
	if fs.Changed("jwt-secret") {
		cfg.JWTSecret = []byte(*jwtSecret)
	}
	if fs.Changed("csrf-key") {
		cfg.CSRFKey = []byte(*csrfKey)
	}
	if fs.Changed("access-token-ttl") {
		cfg.AccessTokenTTL = *accessTTL
	}
	if fs.Changed("refresh-token-ttl") {
		cfg.RefreshTokenTTL = *refreshTTL
	}
	if fs.Changed("trust-proxy-headers") {
		cfg.TrustProxyHeaders = *trustProxyHeaders
	}
	if fs.Changed("redis-url") {
		cfg.RedisURL = *redisURL
	}
	if fs.Changed("redis-key-prefix") {
		cfg.RedisKeyPrefix = *redisKeyPrefix
	}
	if fs.Changed("mongo-url") {
		cfg.MongoURL = *mongoURL
	}
	if fs.Changed("mongo-database") {
		cfg.MongoDatabase = *mongoDatabase
	}
	if fs.Changed("metrics-addr") {
		cfg.MetricsAddr = *metricsAddr
	}
	if fs.Changed("tracer-endpoint") {
		cfg.TracerEndpoint = *tracerEndpoint
	}
	if fs.Changed("tracer-insecure") {
		cfg.TracerInsecure = *tracerInsecure
	}
	if fs.Changed("rate-limit-public-rate") {
		cfg.RateLimitPublicRate = *publicRate
	}
	if fs.Changed("rate-limit-public-window") {
		cfg.RateLimitPublicWindow = *publicWindow
	}
	if fs.Changed("rate-limit-auth-rate") {
		cfg.RateLimitAuthRate = *authRate
	}
	if fs.Changed("rate-limit-auth-window") {
		cfg.RateLimitAuthWindow = *authWindow
	}
	if fs.Changed("pprof-username") {
		cfg.PprofUsername = *pprofUsername
	}
	if fs.Changed("pprof-password") {
		cfg.PprofPassword = *pprofPassword
	}

	var err error
	cfg.PprofEnabled, err = boolSetting(v, "pprof.enabled", false)
	if err != nil {
		return Config{}, err
	}
	if fs.Changed("pprof-enabled") {
		cfg.PprofEnabled = *pprofEnabled
	}

	cfg.MetricsEnabled, err = boolSetting(v, "metrics.enabled", true)
	if err != nil {
		return Config{}, err
	}
	if fs.Changed("metrics-enabled") {
		cfg.MetricsEnabled = *metricsEnabled
	}

	cfg.TracerEnabled, err = boolSetting(v, "tracer.enabled", false)
	if err != nil {
		return Config{}, err
	}
	if fs.Changed("tracer-enabled") {
		cfg.TracerEnabled = *tracerEnabled
	}

	cfg.DevMode, err = boolSetting(v, "server.dev_mode", isLoopbackAddr(cfg.Addr))
	if err != nil {
		return Config{}, err
	}
	if fs.Changed("dev-mode") {
		cfg.DevMode = *devMode
	}

	cfg.SecureCookies, err = boolSetting(v, "server.secure_cookies", !cfg.DevMode)
	if err != nil {
		return Config{}, err
	}
	if fs.Changed("secure-cookies") {
		cfg.SecureCookies = *secureCookies
	}

	cfg.CompressEnabled, err = boolSetting(v, "server.compress_enabled", true)
	if err != nil {
		return Config{}, err
	}
	if fs.Changed("compress-enabled") {
		cfg.CompressEnabled = *compressEnabled
	}

	if cfg.DevMode {
		if len(cfg.JWTSecret) == 0 {
			cfg.JWTSecret = DevelopmentJWTSecret
		}
		if len(cfg.CSRFKey) == 0 {
			cfg.CSRFKey = DevelopmentCSRFKey
		}
	} else {
		if len(cfg.JWTSecret) == 0 {
			return Config{}, fmt.Errorf("JWT_SECRET is required when DEV_MODE is false (set it, or set DEV_MODE=true for local development)")
		}
		if bytes.Equal(cfg.JWTSecret, DevelopmentJWTSecret) {
			return Config{}, fmt.Errorf("JWT_SECRET must not be the development value when DEV_MODE is false")
		}
		if len(cfg.CSRFKey) == 0 {
			return Config{}, fmt.Errorf("CSRF_KEY is required when DEV_MODE is false (set it, or set DEV_MODE=true for local development)")
		}
		if bytes.Equal(cfg.CSRFKey, DevelopmentCSRFKey) {
			return Config{}, fmt.Errorf("CSRF_KEY must not be the development value when DEV_MODE is false")
		}
	}

	if cfg.AccessTokenTTL <= 0 {
		return Config{}, fmt.Errorf("ACCESS_TOKEN_TTL must be positive, got %s", cfg.AccessTokenTTL)
	}
	if cfg.RefreshTokenTTL <= 0 {
		return Config{}, fmt.Errorf("REFRESH_TOKEN_TTL must be positive, got %s", cfg.RefreshTokenTTL)
	}
	if len(cfg.JWTSecret) < 32 {
		return Config{}, fmt.Errorf("JWT_SECRET must be at least 32 bytes, got %d", len(cfg.JWTSecret))
	}
	if len(cfg.CSRFKey) < 32 {
		return Config{}, fmt.Errorf("CSRF_KEY must be at least 32 bytes, got %d", len(cfg.CSRFKey))
	}

	return cfg, nil
}

// boolSetting reads an optional boolean setting. It returns fallback when the
// key is absent, and validates values coming from the environment.
func boolSetting(v *viper.Viper, key string, fallback bool) (bool, error) {
	if !v.IsSet(key) {
		return fallback, nil
	}
	b, err := strconv.ParseBool(v.GetString(key))
	if err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	return b, nil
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
