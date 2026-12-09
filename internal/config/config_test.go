package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func clearEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"ADDR", "DEV_MODE", "JWT_SECRET", "CSRF_KEY",
		"ACCESS_TOKEN_TTL", "REFRESH_TOKEN_TTL", "SECURE_COOKIES",
		"TRUST_PROXY_HEADERS", "REDIS_URL", "REDIS_KEY_PREFIX", "CONFIG",
	} {
		t.Setenv(key, "")
	}
}

// withArgs replaces os.Args so pflag does not see the go test flags.
func withArgs(t *testing.T, args ...string) {
	t.Helper()
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	os.Args = args
}

// inTempDir isolates the config search paths from the checkout and the
// developer's home directory.
func inTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	t.Setenv("HOME", dir)
	return dir
}

func TestLoadDevelopmentDefaults(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ADDR", "localhost:8080")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.DevMode {
		t.Error("DevMode = false, want true for a loopback address")
	}
	if !bytes.Equal(cfg.JWTSecret, DevelopmentJWTSecret) {
		t.Error("development JWT secret not used")
	}
	if !bytes.Equal(cfg.CSRFKey, DevelopmentCSRFKey) {
		t.Error("development CSRF key not used")
	}
	if cfg.SecureCookies {
		t.Error("SecureCookies = true, want false in development")
	}
	if cfg.AccessTokenTTL != DefaultAccessTokenTTL || cfg.RefreshTokenTTL != DefaultRefreshTokenTTL {
		t.Errorf("TTLs = %v/%v, want defaults", cfg.AccessTokenTTL, cfg.RefreshTokenTTL)
	}
	if cfg.RedisKeyPrefix != DefaultRedisKeyPrefix {
		t.Errorf("RedisKeyPrefix = %q, want %q", cfg.RedisKeyPrefix, DefaultRedisKeyPrefix)
	}
	if cfg.MongoURL != "" || cfg.MongoDatabase != DefaultMongoDatabase {
		t.Errorf("Mongo = %q/%q, want empty/%q", cfg.MongoURL, cfg.MongoDatabase, DefaultMongoDatabase)
	}
	if !cfg.MetricsEnabled || cfg.MetricsAddr != DefaultMetricsAddr {
		t.Errorf("Metrics = %v/%q, want true/%q", cfg.MetricsEnabled, cfg.MetricsAddr, DefaultMetricsAddr)
	}
	if cfg.TracerEnabled || cfg.TracerInsecure || cfg.TracerEndpoint != DefaultTracerEndpoint {
		t.Errorf("Tracer = %v/%v/%q, want false/false/%q",
			cfg.TracerEnabled, cfg.TracerInsecure, cfg.TracerEndpoint, DefaultTracerEndpoint)
	}
	if !cfg.CompressEnabled {
		t.Error("CompressEnabled = false, want true by default")
	}
	if cfg.PprofEnabled || cfg.PprofUsername != "" || cfg.PprofPassword != "" {
		t.Errorf("Pprof = %v/%q/%q, want disabled", cfg.PprofEnabled, cfg.PprofUsername, cfg.PprofPassword)
	}
	if cfg.RateLimitPublicRate != DefaultPublicRateLimit ||
		cfg.RateLimitAuthRate != DefaultAuthRateLimit ||
		cfg.RateLimitPublicWindow != DefaultRateWindow ||
		cfg.RateLimitAuthWindow != DefaultRateWindow {
		t.Errorf("RateLimit = %d/%d/%v/%v, want defaults",
			cfg.RateLimitPublicRate, cfg.RateLimitAuthRate,
			cfg.RateLimitPublicWindow, cfg.RateLimitAuthWindow)
	}
}

func TestLoadLoopbackAddresses(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)

	for _, addr := range []string{"localhost:8080", "127.0.0.1:8080", "[::1]:8080"} {
		t.Setenv("ADDR", addr)

		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load(%q): %v", addr, err)
		}
		if !cfg.DevMode {
			t.Errorf("DevMode = false for %q", addr)
		}
	}
}

func TestLoadProductionRequiresSecrets(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ADDR", "0.0.0.0:8080")

	_, err := Load()
	if err == nil {
		t.Fatal("Load succeeded without production secrets")
	}
	if !strings.Contains(err.Error(), "JWT_SECRET is required") {
		t.Fatalf("error = %q, want a JWT_SECRET requirement", err)
	}
}

func TestLoadProductionWithSecrets(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ADDR", "0.0.0.0:8080")
	t.Setenv("JWT_SECRET", testSecret)
	t.Setenv("CSRF_KEY", testSecret)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DevMode {
		t.Error("DevMode = true, want false outside a loopback address")
	}
	if !cfg.SecureCookies {
		t.Error("SecureCookies = false, want true outside development")
	}
}

func TestLoadRejectsDevelopmentSecretsOutsideDevMode(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ADDR", "0.0.0.0:8080")
	t.Setenv("JWT_SECRET", string(DevelopmentJWTSecret))
	t.Setenv("CSRF_KEY", string(DevelopmentCSRFKey))

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "development value") {
		t.Fatalf("error = %v, want a development-secret rejection", err)
	}
}

func TestLoadDevModeOverride(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ADDR", "0.0.0.0:8080")
	t.Setenv("DEV_MODE", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.DevMode {
		t.Error("DevMode = false, want true from DEV_MODE")
	}
	if cfg.SecureCookies {
		t.Error("SecureCookies = true, want false in development")
	}
}

func TestLoadProductionOverrideOnLoopback(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ADDR", "localhost:8080")
	t.Setenv("DEV_MODE", "false")

	if _, err := Load(); err == nil {
		t.Fatal("Load succeeded without secrets despite DEV_MODE=false")
	}
}

func TestLoadSecureCookiesOverride(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ADDR", "0.0.0.0:8080")
	t.Setenv("JWT_SECRET", testSecret)
	t.Setenv("CSRF_KEY", testSecret)
	t.Setenv("SECURE_COOKIES", "false")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SecureCookies {
		t.Error("SecureCookies = true, want the explicit false override")
	}
}

func TestLoadRejectsInvalidBoolean(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("DEV_MODE", "not-a-bool")

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "server.dev_mode") {
		t.Fatalf("error = %v, want an invalid server.dev_mode value", err)
	}
}

func TestLoadTTLs(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ACCESS_TOKEN_TTL", "5m")
	t.Setenv("REFRESH_TOKEN_TTL", "1h")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AccessTokenTTL != 5*time.Minute || cfg.RefreshTokenTTL != time.Hour {
		t.Fatalf("TTLs = %v/%v", cfg.AccessTokenTTL, cfg.RefreshTokenTTL)
	}
}

func TestLoadRejectsNonPositiveTTLs(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("ACCESS_TOKEN_TTL", "0s")

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "must be positive") {
		t.Fatalf("error = %v, want a positive TTL requirement", err)
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	cases := map[string]bool{
		"localhost:8080": true,
		"127.0.0.1:8080": true,
		"[::1]:8080":     true,
		"127.0.0.1":      true,
		"0.0.0.0:8080":   false,
		":8080":          false,
		"example.com":    false,
	}
	for addr, want := range cases {
		if got := isLoopbackAddr(addr); got != want {
			t.Errorf("isLoopbackAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestLoadProxyAndRedis(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)
	t.Setenv("TRUST_PROXY_HEADERS", "true")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("REDIS_KEY_PREFIX", "test:")
	t.Setenv("MONGO_URL", "mongodb://localhost:27017/?replicaSet=rs0")
	t.Setenv("MONGO_DATABASE", "testdb")
	t.Setenv("METRICS_ADDR", "127.0.0.1:9091")
	t.Setenv("TRACER_ENABLED", "true")
	t.Setenv("TRACER_ENDPOINT", "collector:4317")
	t.Setenv("TRACER_INSECURE", "false")
	t.Setenv("RATE_LIMIT_PUBLIC_RATE", "10")
	t.Setenv("RATE_LIMIT_AUTH_RATE", "3")
	t.Setenv("PPROF_ENABLED", "true")
	t.Setenv("PPROF_USERNAME", "profile")
	t.Setenv("PPROF_PASSWORD", "profilepass")
	t.Setenv("COMPRESS_ENABLED", "false")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.TrustProxyHeaders {
		t.Error("TrustProxyHeaders = false, want true")
	}
	if cfg.RedisURL != "redis://localhost:6379/0" {
		t.Errorf("RedisURL = %q", cfg.RedisURL)
	}
	if cfg.RedisKeyPrefix != "test:" {
		t.Errorf("RedisKeyPrefix = %q", cfg.RedisKeyPrefix)
	}
	if cfg.MongoURL != "mongodb://localhost:27017/?replicaSet=rs0" || cfg.MongoDatabase != "testdb" {
		t.Errorf("Mongo = %q/%q", cfg.MongoURL, cfg.MongoDatabase)
	}
	if cfg.MetricsAddr != "127.0.0.1:9091" {
		t.Errorf("MetricsAddr = %q", cfg.MetricsAddr)
	}
	if !cfg.TracerEnabled || cfg.TracerInsecure || cfg.TracerEndpoint != "collector:4317" {
		t.Errorf("Tracer = %v/%v/%q", cfg.TracerEnabled, cfg.TracerInsecure, cfg.TracerEndpoint)
	}
	if cfg.RateLimitPublicRate != 10 || cfg.RateLimitAuthRate != 3 {
		t.Errorf("RateLimit = %d/%d", cfg.RateLimitPublicRate, cfg.RateLimitAuthRate)
	}
	if cfg.CompressEnabled {
		t.Error("CompressEnabled = true, want false from COMPRESS_ENABLED")
	}
	if !cfg.PprofEnabled || cfg.PprofUsername != "profile" || cfg.PprofPassword != "profilepass" {
		t.Errorf("Pprof = %v/%q/%q", cfg.PprofEnabled, cfg.PprofUsername, cfg.PprofPassword)
	}
}

func TestLoadConfigFile(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)

	content := `[server]
addr = "127.0.0.1:9091"
trust_proxy_headers = true
compress_enabled = false

[auth]
access_token_ttl = "5m"
refresh_token_ttl = "2h"

[redis]
url = "redis://localhost:6379/1"
key_prefix = "file:"

[mongo]
url = "mongodb://localhost:27017/?replicaSet=rs0"
database = "filedb"

[metrics]
addr = "127.0.0.1:9092"

[tracer]
enabled = true
endpoint = "file-collector:4317"
insecure = false

[rate_limit]
public_rate = 42
public_window = "2m"
auth_rate = 7
auth_window = "30s"

[pprof]
enabled = true
username = "admin"
password = "filepass"
`
	if err := os.WriteFile("config.toml", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9091" {
		t.Errorf("Addr = %q", cfg.Addr)
	}
	if !cfg.DevMode {
		t.Error("DevMode = false, want inferred true for a loopback address")
	}
	if !cfg.TrustProxyHeaders {
		t.Error("TrustProxyHeaders = false, want true from the file")
	}
	if cfg.AccessTokenTTL != 5*time.Minute || cfg.RefreshTokenTTL != 2*time.Hour {
		t.Errorf("TTLs = %v/%v", cfg.AccessTokenTTL, cfg.RefreshTokenTTL)
	}
	if cfg.RedisURL != "redis://localhost:6379/1" || cfg.RedisKeyPrefix != "file:" {
		t.Errorf("Redis = %q/%q", cfg.RedisURL, cfg.RedisKeyPrefix)
	}
	if cfg.MongoURL != "mongodb://localhost:27017/?replicaSet=rs0" || cfg.MongoDatabase != "filedb" {
		t.Errorf("Mongo = %q/%q", cfg.MongoURL, cfg.MongoDatabase)
	}
	if cfg.CompressEnabled {
		t.Error("CompressEnabled = true, want false from the file")
	}
	if cfg.MetricsAddr != "127.0.0.1:9092" {
		t.Errorf("MetricsAddr = %q", cfg.MetricsAddr)
	}
	if !cfg.TracerEnabled || cfg.TracerInsecure || cfg.TracerEndpoint != "file-collector:4317" {
		t.Errorf("Tracer = %v/%v/%q", cfg.TracerEnabled, cfg.TracerInsecure, cfg.TracerEndpoint)
	}
	if cfg.RateLimitPublicRate != 42 || cfg.RateLimitPublicWindow != 2*time.Minute ||
		cfg.RateLimitAuthRate != 7 || cfg.RateLimitAuthWindow != 30*time.Second {
		t.Errorf("RateLimit = %d/%v/%d/%v", cfg.RateLimitPublicRate, cfg.RateLimitPublicWindow,
			cfg.RateLimitAuthRate, cfg.RateLimitAuthWindow)
	}
	if !cfg.PprofEnabled || cfg.PprofUsername != "admin" || cfg.PprofPassword != "filepass" {
		t.Errorf("Pprof = %v/%q/%q", cfg.PprofEnabled, cfg.PprofUsername, cfg.PprofPassword)
	}
}

func TestLoadConfigFileDevMode(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		devMode string
		wantDev bool
	}{
		{"false on loopback", "127.0.0.1:8080", "false", false},
		{"true on all interfaces", "0.0.0.0:8080", "true", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			withArgs(t, "test")
			inTempDir(t)

			content := "[server]\naddr = \"" + tc.addr + "\"\ndev_mode = " + tc.devMode + "\n"
			if err := os.WriteFile("config.toml", []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			cfg, err := Load()
			if tc.wantDev {
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
			} else if err == nil {
				t.Fatal("Load succeeded with dev_mode=false and no secrets")
			}
			if err == nil && cfg.DevMode != tc.wantDev {
				t.Errorf("DevMode = %v, want %v", cfg.DevMode, tc.wantDev)
			}
		})
	}
}

func TestLoadConfigFileSecureCookies(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	inTempDir(t)

	content := `[server]
addr = "localhost:8080"
secure_cookies = true
`
	if err := os.WriteFile("config.toml", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.SecureCookies {
		t.Error("SecureCookies = false, want true from the file")
	}
}

func TestLoadShippedConfigFiles(t *testing.T) {
	tests := []struct {
		name    string
		devMode bool
	}{
		{"config.example.toml", false},
		{"config.docker.toml", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			path, err := filepath.Abs(filepath.Join("../..", tc.name))
			if err != nil {
				t.Fatal(err)
			}
			withArgs(t, "test", "--config", path)
			if tc.devMode {
				t.Setenv("DEV_MODE", "true")
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Addr == "" {
				t.Error("Addr is empty")
			}
		})
	}
}

func TestLoadConfigFromEnv(t *testing.T) {
	clearEnv(t)
	withArgs(t, "test")
	dir := inTempDir(t)

	path := filepath.Join(dir, "custom.toml")
	if err := os.WriteFile(path, []byte("[server]\naddr = \"127.0.0.1:7777\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG", path)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:7777" {
		t.Errorf("Addr = %q, want the CONFIG file value", cfg.Addr)
	}
}

func TestLoadFlagConfigOverridesEnv(t *testing.T) {
	clearEnv(t)
	dir := inTempDir(t)
	withArgs(t, "test", "--config", filepath.Join(dir, "flag.toml"))

	for name, addr := range map[string]string{
		"env.toml":  "127.0.0.1:1111",
		"flag.toml": "127.0.0.2:2222",
	} {
		content := "[server]\naddr = \"" + addr + "\"\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CONFIG", filepath.Join(dir, "env.toml"))

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != "127.0.0.2:2222" {
		t.Errorf("Addr = %q, want the --config file value", cfg.Addr)
	}
}

func TestLoadRejectsNonTOMLConfig(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  addr: :8080\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withArgs(t, "test", "--config", path)

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), ".toml") {
		t.Fatalf("error = %v, want a .toml requirement", err)
	}
}

func TestLoadMissingExplicitConfig(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "missing.toml")
	withArgs(t, "test", "--config", path)

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "read config file") {
		t.Fatalf("error = %v, want a read failure", err)
	}
}

func TestLoadPriorityFlagOverEnvOverFile(t *testing.T) {
	clearEnv(t)
	inTempDir(t)
	withArgs(t, "test", "--addr", "127.0.0.3:3333")

	if err := os.WriteFile(
		"config.toml",
		[]byte("[server]\naddr = \"127.0.0.1:1111\"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADDR", "127.0.0.2:2222")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != "127.0.0.3:3333" {
		t.Errorf("Addr = %q, want the flag value", cfg.Addr)
	}
}

func TestLoadEnvOverridesFile(t *testing.T) {
	clearEnv(t)
	inTempDir(t)
	withArgs(t, "test")

	if err := os.WriteFile(
		"config.toml",
		[]byte("[server]\naddr = \"127.0.0.1:1111\"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADDR", "127.0.0.2:2222")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != "127.0.0.2:2222" {
		t.Errorf("Addr = %q, want the environment value", cfg.Addr)
	}
}

func TestLoadInvalidConfigFile(t *testing.T) {
	clearEnv(t)
	inTempDir(t)
	withArgs(t, "test")

	if err := os.WriteFile("config.toml", []byte("not = [valid"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "read config file") {
		t.Fatalf("error = %v, want a read failure", err)
	}
}
