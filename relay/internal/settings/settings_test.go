package settings

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

const settingsTestKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func testBaseConfig(t *testing.T) config.Config {
	t.Helper()
	return config.Config{
		AppEnv:                   config.EnvTest,
		DatabasePath:             filepath.Join(t.TempDir(), "wpbot.db"),
		DBBusyTimeoutMS:          5000,
		RateLimitPerMinute:       30,
		ConfirmationTTLSeconds:   300,
		DedupRetentionHours:      72,
		WPHTTPTimeoutMS:          15000,
		WPPerPageMax:             50,
		SiteEventPollSeconds:     60,
		AIProvider:               config.AIProviderCompatible,
		AIBaseURL:                "https://gateway.example.com/v1",
		AIAPIKey:                 "",
		AIModel:                  "test-model",
		AITimeoutMS:              30000,
		AIMaxOutputTokens:        1024,
		SSRFAllowPrivateNetworks: false,
	}
}

func newSettingsManager(t *testing.T) (*Manager, *store.Store, *secret.Cipher, config.Config) {
	t.Helper()
	base := testBaseConfig(t)
	st, err := store.Open(base)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	cipher, err := secret.New(settingsTestKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}
	manager, err := New(base, st, cipher, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return manager, st, cipher, base
}

func rawJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return encoded
}

func TestSettingsDefaultsAndUpdate(t *testing.T) {
	manager, st, cipher, base := newSettingsManager(t)
	ctx := context.Background()

	if runtime := manager.Runtime(); runtime.RateLimitPerMinute != 30 || runtime.WPHTTPTimeoutMS != 15000 {
		t.Fatalf("defaults = %+v", runtime)
	}
	if values := manager.Values(); values[KeyAIAPIKey] != "" {
		t.Fatalf("secret must be masked: %v", values)
	}

	changes := map[string]json.RawMessage{
		KeyAIEnabled:              rawJSON(t, true),
		KeyAIAPIKey:               rawJSON(t, "sk-secret-value"),
		KeyRateLimitPerMinute:     rawJSON(t, 10),
		KeyConfirmationTTLSeconds: rawJSON(t, 120),
		KeyWPHTTPTimeoutMS:        rawJSON(t, 5000),
		KeySSRFAllowPrivate:       rawJSON(t, true),
	}
	updated, err := manager.Update(ctx, 0, changes)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if len(updated) != len(changes) {
		t.Fatalf("updated = %v", updated)
	}
	runtime := manager.Runtime()
	if !runtime.AIEnabled || runtime.AIAPIKey != "sk-secret-value" ||
		runtime.RateLimitPerMinute != 10 || runtime.ConfirmationTTLSeconds != 120 ||
		runtime.WPHTTPTimeoutMS != 5000 || !runtime.SSRFAllowPrivateNetworks {
		t.Fatalf("runtime = %+v", runtime)
	}

	// 密文入库：不能出现明文。
	rows, err := st.ListSettings(ctx)
	if err != nil {
		t.Fatalf("ListSettings() error = %v", err)
	}
	for _, row := range rows {
		if row.Key == KeyAIAPIKey {
			if !row.Secret || strings.Contains(row.Value, "sk-secret-value") {
				t.Fatalf("secret stored insecurely: %+v", row)
			}
			if _, err := cipher.Open(strings.Trim(row.Value, `"`)); err != nil {
				t.Fatalf("secret is not decryptable: %v", err)
			}
		}
	}

	// 重新加载仍然生效（持久化）。
	reloaded, err := New(base, st, cipher, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New(reload) error = %v", err)
	}
	if reloaded.Runtime().RateLimitPerMinute != 10 || reloaded.Runtime().AIAPIKey != "sk-secret-value" {
		t.Fatalf("reloaded runtime = %+v", reloaded.Runtime())
	}

	// 空字符串删除敏感覆盖，回落到环境变量（空）。
	if _, err := manager.Update(ctx, 0, map[string]json.RawMessage{
		KeyAIAPIKey:  rawJSON(t, ""),
		KeyAIEnabled: rawJSON(t, false),
	}); err != nil {
		t.Fatalf("Update(clear) error = %v", err)
	}
	if manager.Runtime().AIAPIKey != "" {
		t.Fatalf("secret not cleared: %+v", manager.Runtime())
	}
}

func TestSettingsRejectsInvalid(t *testing.T) {
	manager, _, _, _ := newSettingsManager(t)
	ctx := context.Background()

	cases := []struct {
		name  string
		patch map[string]json.RawMessage
	}{
		{name: "unknown key", patch: map[string]json.RawMessage{"unknown.key": rawJSON(t, 1)}},
		{name: "wrong type", patch: map[string]json.RawMessage{KeyRateLimitPerMinute: rawJSON(t, "30")}},
		{name: "out of range", patch: map[string]json.RawMessage{KeyRateLimitPerMinute: rawJSON(t, 0)}},
		{name: "ai without key", patch: map[string]json.RawMessage{KeyAIEnabled: rawJSON(t, true)}},
		{name: "http base url", patch: map[string]json.RawMessage{
			KeyAIEnabled: rawJSON(t, true), KeyAIAPIKey: rawJSON(t, "k"),
			KeyAIBaseURL: rawJSON(t, "http://example.com/v1"),
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := manager.Update(ctx, 0, testCase.patch); err == nil {
				t.Fatal("Update() error = nil")
			}
			// 校验失败不能写入任何覆盖。
			if len(manager.OverriddenKeys()) != 0 {
				t.Fatalf("overridden = %v", manager.OverriddenKeys())
			}
		})
	}
}

func TestSettingsSubscribers(t *testing.T) {
	manager, _, _, _ := newSettingsManager(t)
	var got []int
	manager.Subscribe(func(runtime config.Runtime) { got = append(got, runtime.RateLimitPerMinute) })
	if _, err := manager.Update(context.Background(), 0,
		map[string]json.RawMessage{KeyRateLimitPerMinute: rawJSON(t, 7)}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if len(got) != 1 || got[0] != 7 {
		t.Fatalf("subscriber calls = %v", got)
	}
}
