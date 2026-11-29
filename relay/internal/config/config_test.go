package config

import (
	"errors"
	"strings"
	"testing"
)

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

func TestLoadMinimalValidSet(t *testing.T) {
	cfg, err := Load(envOf(map[string]string{
		"APP_ENV":       "dev",
		"DATABASE_PATH": "/tmp/wpbot/wpbot.db",
	}))
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	want := Config{
		AppEnv:          EnvDev,
		LogLevel:        LogLevelInfo,
		LogFormat:       LogFormatJSON,
		HTTPListenAddr:  "127.0.0.1:8080",
		DatabasePath:    "/tmp/wpbot/wpbot.db",
		DBBusyTimeoutMS: 5000,
		DBWALEnabled:    false,
		MetricsEnabled:  false,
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
			env: map[string]string{
				"APP_ENV": "prod", "LOG_LEVEL": "debug", "LOG_FORMAT": "text",
				"DATABASE_PATH": "/data/wpbot.db", "HTTP_LISTEN_ADDR": "127.0.0.1:18080",
			},
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if cfg.LogFormat != LogFormatText || cfg.LogLevel != LogLevelDebug {
					t.Fatalf("log config = %s/%s, want text/debug", cfg.LogFormat, cfg.LogLevel)
				}
				if cfg.HTTPListenAddr != "127.0.0.1:18080" {
					t.Fatalf("HTTPListenAddr = %q", cfg.HTTPListenAddr)
				}
			},
		},
		{
			name: "busy timeout lower bound",
			env: map[string]string{
				"APP_ENV": "test", "DATABASE_PATH": "/tmp/a.db", "DB_BUSY_TIMEOUT_MS": "1",
			},
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if cfg.DBBusyTimeoutMS != MinDBBusyTimeoutMS {
					t.Fatalf("DBBusyTimeoutMS = %d, want %d", cfg.DBBusyTimeoutMS, MinDBBusyTimeoutMS)
				}
			},
		},
		{
			name: "busy timeout upper bound",
			env: map[string]string{
				"APP_ENV": "test", "DATABASE_PATH": "/tmp/a.db", "DB_BUSY_TIMEOUT_MS": "60000",
			},
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if cfg.DBBusyTimeoutMS != MaxDBBusyTimeoutMS {
					t.Fatalf("DBBusyTimeoutMS = %d, want %d", cfg.DBBusyTimeoutMS, MaxDBBusyTimeoutMS)
				}
			},
		},
		{
			name: "booleans accept true false 1 0 case-insensitively",
			env: map[string]string{
				"APP_ENV": "dev", "DATABASE_PATH": "/tmp/a.db",
				"DB_WAL_ENABLED": "TRUE", "METRICS_ENABLED": "1",
			},
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if !cfg.DBWALEnabled || !cfg.MetricsEnabled {
					t.Fatalf("DBWALEnabled=%v MetricsEnabled=%v, want true/true", cfg.DBWALEnabled, cfg.MetricsEnabled)
				}
			},
		},
		{
			name: "booleans accept 0",
			env: map[string]string{
				"APP_ENV": "dev", "DATABASE_PATH": "/tmp/a.db", "METRICS_ENABLED": "0",
			},
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if cfg.MetricsEnabled {
					t.Fatal("MetricsEnabled = true, want false")
				}
			},
		},
		{
			name: "empty loopback port is allowed",
			env: map[string]string{
				"APP_ENV": "dev", "DATABASE_PATH": "/tmp/a.db", "HTTP_LISTEN_ADDR": ":18081",
			},
			check: func(t *testing.T, cfg *Config) {
				t.Helper()
				if cfg.HTTPListenAddr != ":18081" {
					t.Fatalf("HTTPListenAddr = %q", cfg.HTTPListenAddr)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(envOf(tt.env))
			if err != nil {
				t.Fatalf("Load() error = %v, want nil", err)
			}
			tt.check(t, cfg)
		})
	}
}

func TestLoadInvalid(t *testing.T) {
	base := map[string]string{"APP_ENV": "dev", "DATABASE_PATH": "/tmp/wpbot/wpbot.db"}

	tests := []struct {
		name      string
		overrides map[string]string
		variable  string
		// leaked 中的字符串不得出现在错误信息里（防止把配置值写进日志）。
		leaked []string
	}{
		{
			name:      "missing required APP_ENV",
			overrides: map[string]string{"APP_ENV": ""},
			variable:  "APP_ENV",
		},
		{
			name:      "missing required DATABASE_PATH",
			overrides: map[string]string{"DATABASE_PATH": ""},
			variable:  "DATABASE_PATH",
		},
		{
			name:      "APP_ENV outside whitelist",
			overrides: map[string]string{"APP_ENV": "production"},
			variable:  "APP_ENV",
			leaked:    []string{"production"},
		},
		{
			name:      "APP_ENV is case sensitive",
			overrides: map[string]string{"APP_ENV": "PROD"},
			variable:  "APP_ENV",
			leaked:    []string{"PROD"},
		},
		{
			name:      "invalid LOG_LEVEL",
			overrides: map[string]string{"LOG_LEVEL": "verbose"},
			variable:  "LOG_LEVEL",
			leaked:    []string{"verbose"},
		},
		{
			name:      "invalid LOG_FORMAT",
			overrides: map[string]string{"LOG_FORMAT": "yaml"},
			variable:  "LOG_FORMAT",
			leaked:    []string{"yaml"},
		},
		{
			name:      "HTTP_LISTEN_ADDR without port",
			overrides: map[string]string{"HTTP_LISTEN_ADDR": "127.0.0.1"},
			variable:  "HTTP_LISTEN_ADDR",
			leaked:    []string{"127.0.0.1"},
		},
		{
			name:      "HTTP_LISTEN_ADDR with out of range port",
			overrides: map[string]string{"HTTP_LISTEN_ADDR": "127.0.0.1:70000"},
			variable:  "HTTP_LISTEN_ADDR",
			leaked:    []string{"70000"},
		},
		{
			name:      "DB_BUSY_TIMEOUT_MS is not an integer",
			overrides: map[string]string{"DB_BUSY_TIMEOUT_MS": "abc"},
			variable:  "DB_BUSY_TIMEOUT_MS",
			leaked:    []string{"abc"},
		},
		{
			name:      "DB_BUSY_TIMEOUT_MS below range",
			overrides: map[string]string{"DB_BUSY_TIMEOUT_MS": "0"},
			variable:  "DB_BUSY_TIMEOUT_MS",
		},
		{
			name:      "DB_BUSY_TIMEOUT_MS above range",
			overrides: map[string]string{"DB_BUSY_TIMEOUT_MS": "60001"},
			variable:  "DB_BUSY_TIMEOUT_MS",
			leaked:    []string{"60001"},
		},
		{
			name:      "DB_WAL_ENABLED is not a boolean",
			overrides: map[string]string{"DB_WAL_ENABLED": "yes"},
			variable:  "DB_WAL_ENABLED",
			leaked:    []string{"yes"},
		},
		{
			name:      "METRICS_ENABLED is not a boolean",
			overrides: map[string]string{"METRICS_ENABLED": "enabled"},
			variable:  "METRICS_ENABLED",
			leaked:    []string{"enabled"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(envOf(cloneEnv(base, tt.overrides)))
			if err == nil {
				t.Fatalf("Load() = %+v, want error", cfg)
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("Load() error = %v, want errors.Is(ErrInvalid)", err)
			}
			if !strings.Contains(err.Error(), tt.variable) {
				t.Fatalf("Load() error = %q, want it to name %s", err, tt.variable)
			}
			for _, leaked := range tt.leaked {
				if strings.Contains(err.Error(), leaked) {
					t.Fatalf("Load() error = %q, must not contain the value %q", err, leaked)
				}
			}
		})
	}
}

func TestLoadReportsEveryProblemAtOnce(t *testing.T) {
	cfg, err := Load(envOf(map[string]string{"LOG_LEVEL": "verbose"}))
	if err == nil {
		t.Fatalf("Load() = %+v, want error", cfg)
	}
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("Load() error type = %T, want *ValidationError", err)
	}
	variables := make(map[string]bool, len(invalid.Problems))
	for _, problem := range invalid.Problems {
		variables[problem.Variable] = true
	}
	for _, want := range []string{"APP_ENV", "DATABASE_PATH", "LOG_LEVEL"} {
		if !variables[want] {
			t.Fatalf("problems = %+v, want variable %s", invalid.Problems, want)
		}
	}
}

func TestLoadNilGetenv(t *testing.T) {
	if _, err := Load(nil); err == nil {
		t.Fatal("Load(nil) error = nil, want error")
	}
}

func TestValidateOnZeroConfig(t *testing.T) {
	err := (&Config{}).Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want error")
	}
	for _, want := range []string{"APP_ENV", "DATABASE_PATH", "LOG_LEVEL", "LOG_FORMAT", "DB_BUSY_TIMEOUT_MS", "HTTP_LISTEN_ADDR"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("Validate() error = %q, want it to name %s", err, want)
		}
	}
}

func TestValidateAcceptsLoadedConfig(t *testing.T) {
	cfg, err := Load(envOf(map[string]string{"APP_ENV": "prod", "DATABASE_PATH": "/data/wpbot.db"}))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}
