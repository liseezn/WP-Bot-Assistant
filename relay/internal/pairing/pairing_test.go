package pairing

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

const pairingTestKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

type fakeWP struct {
	relay.WPClient
	health wpclient.Health
	site   wpclient.Site
	err    error
}

func (f *fakeWP) Health(context.Context) (wpclient.Health, error) { return f.health, f.err }
func (f *fakeWP) Site(context.Context) (wpclient.Site, error)     { return f.site, f.err }

type fixture struct {
	handler *Handler
	server  *httptest.Server
	store   *store.Store
	cipher  *secret.Cipher
	userID  int64
}

func newFixture(t *testing.T, site wpclient.Site, clientErr error) *fixture {
	t.Helper()
	cfg := config.Config{
		AppEnv: config.EnvTest, DatabasePath: filepath.Join(t.TempDir(), "wpbot.db"),
		DBBusyTimeoutMS: 5000, WPHTTPTimeoutMS: 2000, WPMaxBodyBytes: 262144,
		WPPerPageMax: 50, RateLimitPerMinute: 30, ConfirmationTTLSeconds: 300,
		DedupRetentionHours: 72, SiteEventPollSeconds: 60,
	}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	cipher, err := secret.New(pairingTestKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}
	user, err := st.CreateUser(context.Background(), "站长")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	handler, err := New(Options{
		Store:  st,
		Cipher: cipher,
		Config: cfg,
		ClientFactory: func(baseURL, username, appPassword, routeSecret string) (relay.WPClient, error) {
			return &fakeWP{
				health: wpclient.Health{OK: true, WPVersion: "6.8.2"},
				site:   site,
				err:    clientErr,
			}, nil
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	server := httptest.NewServer(handler.Handler())
	t.Cleanup(server.Close)
	return &fixture{handler: handler, server: server, store: st, cipher: cipher, userID: user.ID}
}

func (f *fixture) createCode(t *testing.T, code string) {
	t.Helper()
	if _, err := f.store.CreatePairingCode(context.Background(), f.userID,
		HashCode(code), "2099-01-01T00:00:00.000Z"); err != nil {
		t.Fatalf("CreatePairingCode() error = %v", err)
	}
}

func (f *fixture) pair(t *testing.T, body map[string]any) (*http.Response, map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	response, err := http.Post(f.server.URL+"/pair", "application/json", bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	payload := map[string]any{}
	_ = json.NewDecoder(response.Body).Decode(&payload)
	return response, payload
}

func siteBody(code string) map[string]any {
	return map[string]any{
		"pairing_code":   code,
		"site_url":       "https://example.com",
		"site_name":      "示例站点",
		"wp_version":     "6.8.2",
		"plugin_version": "0.4.1",
		"username":       "wpbot",
		"app_password":   "app-password-value",
	}
}

func TestPairCreatesSiteOnce(t *testing.T) {
	f := newFixture(t, wpclient.Site{
		Name: "示例站点", URL: "https://example.com", PluginVersion: "0.4.1",
		APIVersion: "wpbot/v1", Timezone: "Asia/Shanghai",
	}, nil)
	f.createCode(t, "ABCDE-FGHIJ")

	response, payload := f.pair(t, siteBody("ABCDE-FGHIJ"))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("pair = %d %v", response.StatusCode, payload)
	}
	if payload["site_id"] != float64(1) || payload["relay_user_id"] != float64(f.userID) {
		t.Fatalf("payload = %v", payload)
	}
	if strings.Contains(string(mustJSON(t, payload)), "app-password-value") {
		t.Fatal("response must not echo the app password")
	}
	site, err := f.store.GetSite(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetSite() error = %v", err)
	}
	if site.Status != store.SiteStatusActive || strings.TrimRight(site.URL, "/") != "https://example.com" {
		t.Fatalf("site = %+v", site)
	}

	// 一次性：第二次必须失败。
	response, _ = f.pair(t, siteBody("ABCDE-FGHIJ"))
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("second pair = %d, want 401", response.StatusCode)
	}
}

func TestPairRejectsBadCodeAndUnreachable(t *testing.T) {
	f := newFixture(t, wpclient.Site{}, nil)
	if response, _ := f.pair(t, siteBody("NOPE-CODE1")); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad code = %d", response.StatusCode)
	}

	unreachable := newFixture(t, wpclient.Site{}, &wpclient.Error{
		Code: "SITE_UNREACHABLE", Message: "down",
	})
	unreachable.createCode(t, "ABCDE-FGHIJ")
	if response, payload := unreachable.pair(t, siteBody("ABCDE-FGHIJ")); response.StatusCode != http.StatusBadGateway {
		t.Fatalf("unreachable = %d %v", response.StatusCode, payload)
	}
}

func TestPairRateLimit(t *testing.T) {
	f := newFixture(t, wpclient.Site{}, nil)
	for i := 0; i < RateLimitPerWindow; i++ {
		if response, _ := f.pair(t, siteBody("NOPE-CODE1")); response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i+1, response.StatusCode)
		}
	}
	if response, _ := f.pair(t, siteBody("NOPE-CODE1")); response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("rate limited = %d, want 429", response.StatusCode)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return encoded
}
