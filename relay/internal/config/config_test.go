package config

import (
	"errors"
	"strings"
	"testing"
)

// testKey 是 docs 与测试共用的占位密钥：bytes(0..31) 的 base64(std)。
const testKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func envOf(pairs map[string]string) func(string) string {
	return func(key string) string { return pairs[key] }
}

func cloneEnv(base map[string]string, overrides map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overrides))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

func baseEnv() map[string]string {
	return map[string]string{
		"APP_ENV":        "dev",
		"DATABASE_PATH":  "/tmp/wpbot/wpbot.db",
		"ENCRYPTION_KEY": testKey,
	}
}

func TestLoadMinimalValidSet(t *testing.T) {
	cfg, err := Load(envOf(baseEnv()))
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	want := Config{
		AppEnv:                   EnvDev,
		LogLevel:                 LogLevelInfo,
		LogFormat:                LogFormatJSON,
		HTTPListenAddr:           "127.0.0.1:8080",
		DatabasePath:             "/tmp/wpbot/wpbot.db",
		DBBusyTimeoutMS:          5000,
		DBWALEnabled:             false,
		MetricsEnabled:           false,
		EncryptionKey:            testKey,
		EncryptionKeyFile:        "",
		WPHTTPTimeoutMS:          15000,
		WPMaxBodyBytes:           262144,
		WPPerPageMax:             50,
		SSRFAllowPrivateNetworks: false,
		DedupRetentionHours:      72,
		RateLimitPerMinute:       30,
		ConfirmationTTLSeconds:   300,
		TaskMaxAttempts:          5,
		TaskBackoffBaseMS:        2000,
		SiteEventPollSeconds:     60,
	}
	if *cfg != want {
		t.Fatalf("Load() = %+v, want %+v", *cfg, want)
	}
}

func TestLoadExplicitValues(t *testing.T) {
	tests := []struct {
		name  string
		env   map[string]string
		check func(t *testing.T, cfg *Config)
	}{
		{
			name: "text log format and debug level",
			env: cloneEnv(baseEnv(), map[string]string{
				"APP_ENV": "prod", "LOG_LEVEL": "debug", "LOG_FORMAT": "text",
				"HTTP_LISTEN_ADDR": "127.0.0.1:18080",
			}),
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if cfg.LogLevel != LogLevelDebug || cfg.LogFormat != LogFormatText {
					t.Fatalf("got level=%q format=%q", cfg.LogLevel, cfg.LogFormat)
				}
				if cfg.HTTPListenAddr != "127.0.0.1:18080" {
					t.Fatalf("listen = %q", cfg.HTTPListenAddr)
				}
			},
		},
		{
			name: "key file instead of inline key",
			env: map[string]string{
				"APP_ENV": "test", "DATABASE_PATH": "/data/wpbot.db",
				"ENCRYPTION_KEY_FILE": "/run/secrets/wpbot-encryption-key",
			},
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if cfg.EncryptionKey != "" || cfg.EncryptionKeyFile != "/run/secrets/wpbot-encryption-key" {
					t.Fatalf("got key=%q file=%q", cfg.EncryptionKey, cfg.EncryptionKeyFile)
				}
			},
		},
		{
			name: "wordpress and dedup tunables",
			env: cloneEnv(baseEnv(), map[string]string{
				"WP_HTTP_TIMEOUT_MS":          "30000",
				"WP_MAX_BODY_BYTES":           "1048576",
				"WP_PER_PAGE_MAX":             "20",
				"SSRF_ALLOW_PRIVATE_NETWORKS": "true",
				"DEDUP_RETENTION_HOURS":       "168",
				"RATE_LIMIT_PER_MINUTE":       "120",
				"CONFIRMATION_TTL_SECONDS":    "600",
				"TASK_MAX_ATTEMPTS":           "3",
				"TASK_BACKOFF_BASE_MS":        "500",
				"SITE_EVENTS_POLL_SECONDS":    "120",
			}),
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if cfg.WPHTTPTimeoutMS != 30000 || cfg.WPMaxBodyBytes != 1048576 || cfg.WPPerPageMax != 20 {
					t.Fatalf("wp settings = %+v", cfg)
				}
				if !cfg.SSRFAllowPrivateNetworks {
					t.Fatal("SSRFAllowPrivateNetworks = false, want true")
				}
				if cfg.DedupRetentionHours != 168 || cfg.RateLimitPerMinute != 120 {
					t.Fatalf("dedup/rate = %d/%d", cfg.DedupRetentionHours, cfg.RateLimitPerMinute)
				}
				if cfg.ConfirmationTTLSeconds != 600 || cfg.TaskMaxAttempts != 3 || cfg.TaskBackoffBaseMS != 500 {
					t.Fatalf("task settings = %+v", cfg)
				}
				if cfg.SiteEventPollSeconds != 120 {
					t.Fatalf("SiteEventPollSeconds = %d", cfg.SiteEventPollSeconds)
				}
			},
		},
		{
			name: "booleans accept 0 and 1",
			env: cloneEnv(baseEnv(), map[string]string{
				"DB_WAL_ENABLED": "1", "METRICS_ENABLED": "0", "SSRF_ALLOW_PRIVATE_NETWORKS": "1",
			}),
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if !cfg.DBWALEnabled || cfg.MetricsEnabled || !cfg.SSRFAllowPrivateNetworks {
					t.Fatalf("bool parsing wrong: %+v", cfg)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Load(envOf(tc.env))
			if err != nil {
				t.Fatalf("Load() error = %v, want nil", err)
			}
			tc.check(t, cfg)
		})
	}
}

func TestLoadInvalid(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantVar string
	}{
		{name: "missing app env", env: map[string]string{"DATABASE_PATH": "/x.db", "ENCRYPTION_KEY": testKey}, wantVar: "APP_ENV"},
		{name: "unknown app env", env: cloneEnv(baseEnv(), map[string]string{"APP_ENV": "production"}), wantVar: "APP_ENV"},
		{name: "missing database path", env: map[string]string{"APP_ENV": "dev", "ENCRYPTION_KEY": testKey}, wantVar: "DATABASE_PATH"},
		{name: "bad busy timeout", env: cloneEnv(baseEnv(), map[string]string{"DB_BUSY_TIMEOUT_MS": "0"}), wantVar: "DB_BUSY_TIMEOUT_MS"},
		{name: "bad bool", env: cloneEnv(baseEnv(), map[string]string{"DB_WAL_ENABLED": "yes"}), wantVar: "DB_WAL_ENABLED"},
		{name: "bad listen addr", env: cloneEnv(baseEnv(), map[string]string{"HTTP_LISTEN_ADDR": "127.0.0.1"}), wantVar: "HTTP_LISTEN_ADDR"},
		{name: "missing encryption key", env: map[string]string{"APP_ENV": "dev", "DATABASE_PATH": "/x.db"}, wantVar: "ENCRYPTION_KEY"},
		{name: "both encryption keys", env: cloneEnv(baseEnv(), map[string]string{"ENCRYPTION_KEY_FILE": "/run/secrets/key"}), wantVar: "ENCRYPTION_KEY"},
		{name: "encryption key not base64", env: cloneEnv(baseEnv(), map[string]string{"ENCRYPTION_KEY": "not-base64!!"}), wantVar: "ENCRYPTION_KEY"},
		{name: "encryption key wrong length", env: cloneEnv(baseEnv(), map[string]string{"ENCRYPTION_KEY": "QUJD"}), wantVar: "ENCRYPTION_KEY"},
		{name: "wp timeout too low", env: cloneEnv(baseEnv(), map[string]string{"WP_HTTP_TIMEOUT_MS": "10"}), wantVar: "WP_HTTP_TIMEOUT_MS"},
		{name: "wp body too large", env: cloneEnv(baseEnv(), map[string]string{"WP_MAX_BODY_BYTES": "99999999"}), wantVar: "WP_MAX_BODY_BYTES"},
		{name: "per page too large", env: cloneEnv(baseEnv(), map[string]string{"WP_PER_PAGE_MAX": "101"}), wantVar: "WP_PER_PAGE_MAX"},
		{name: "dedup retention zero", env: cloneEnv(baseEnv(), map[string]string{"DEDUP_RETENTION_HOURS": "0"}), wantVar: "DEDUP_RETENTION_HOURS"},
		{name: "rate limit zero", env: cloneEnv(baseEnv(), map[string]string{"RATE_LIMIT_PER_MINUTE": "0"}), wantVar: "RATE_LIMIT_PER_MINUTE"},
		{name: "confirmation ttl too small", env: cloneEnv(baseEnv(), map[string]string{"CONFIRMATION_TTL_SECONDS": "10"}), wantVar: "CONFIRMATION_TTL_SECONDS"},
		{name: "task attempts too large", env: cloneEnv(baseEnv(), map[string]string{"TASK_MAX_ATTEMPTS": "21"}), wantVar: "TASK_MAX_ATTEMPTS"},
		{name: "task backoff too small", env: cloneEnv(baseEnv(), map[string]string{"TASK_BACKOFF_BASE_MS": "10"}), wantVar: "TASK_BACKOFF_BASE_MS"},
		{name: "events poll too small", env: cloneEnv(baseEnv(), map[string]string{"SITE_EVENTS_POLL_SECONDS": "5"}), wantVar: "SITE_EVENTS_POLL_SECONDS"},
		{name: "non integer timeout", env: cloneEnv(baseEnv(), map[string]string{"WP_HTTP_TIMEOUT_MS": "15s"}), wantVar: "WP_HTTP_TIMEOUT_MS"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(envOf(tc.env))
			if err == nil {
				t.Fatal("Load() error = nil, want error")
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("errors.Is(err, ErrInvalid) = false, err = %v", err)
			}
			if !strings.Contains(err.Error(), tc.wantVar) {
				t.Fatalf("error %q does not mention %s", err.Error(), tc.wantVar)
			}
		})
	}
}

// 任何配置错误都不得携带密钥明文。
func TestLoadErrorsDoNotLeakSecrets(t *testing.T) {
	env := cloneEnv(baseEnv(), map[string]string{"ENCRYPTION_KEY_FILE": "/run/secrets/key"})
	_, err := Load(envOf(env))
	if err == nil {
		t.Fatal("Load() error = nil, want error")
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatalf("error message leaked the encryption key: %v", err)
	}
}

func TestLoadReportsEveryProblemAtOnce(t *testing.T) {
	_, err := Load(envOf(map[string]string{"APP_ENV": "nope"}))
	if err == nil {
		t.Fatal("Load() error = nil, want error")
	}
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("errors.As(*ValidationError) = false, err = %v", err)
	}
	const wantProblems = 3 // APP_ENV、DATABASE_PATH、ENCRYPTION_KEY 都缺失
	if len(invalid.Problems) != wantProblems {
		t.Fatalf("problems = %d, want %d: %+v", len(invalid.Problems), wantProblems, invalid.Problems)
	}
	for _, p := range invalid.Problems {
		if p.Reason == "" {
			t.Fatalf("problem %+v has empty reason", p)
		}
	}
}

func TestLoadNilGetenv(t *testing.T) {
	if _, err := Load(nil); err == nil {
		t.Fatal("Load(nil) error = nil, want error")
	}
}

func TestValidateOnZeroConfig(t *testing.T) {
	var cfg Config
	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want error")
	}
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("errors.Is(err, ErrInvalid) = false, err = %v", err)
	}
	msg := err.Error()
	for _, variable := range []string{"APP_ENV", "DATABASE_PATH", "ENCRYPTION_KEY", "HTTP_LISTEN_ADDR"} {
		if !strings.Contains(msg, variable) {
			t.Fatalf("error %q missing %s", msg, variable)
		}
	}
}

func TestValidateAcceptsLoadedConfig(t *testing.T) {
	cfg, err := Load(envOf(cloneEnv(baseEnv(), map[string]string{"APP_ENV": "prod"})))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}
