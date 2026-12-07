package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/bindingcode"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

const setupTestKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

type setupFixture struct {
	server *Server
	store  *store.Store
	token  string
	http   *httptest.Server
	dir    string
}

func newSetupFixture(t *testing.T, login LoginFunc) *setupFixture {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		AppEnv:                   config.EnvTest,
		DatabasePath:             filepath.Join(dir, "wpbot.db"),
		DBBusyTimeoutMS:          5000,
		WPHTTPTimeoutMS:          2000,
		WPMaxBodyBytes:           262144,
		WPPerPageMax:             50,
		SSRFAllowPrivateNetworks: false,
	}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	cipher, err := secret.New(setupTestKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}
	tokenFile := filepath.Join(dir, "setup-token")
	if _, err := EnsureTokenFile(tokenFile, time.Now); err != nil {
		t.Fatalf("EnsureTokenFile() error = %v", err)
	}
	tokenBytes, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatalf("read token: %v", err)
	}
	server, err := New(Options{
		Store:               st,
		Cipher:              cipher,
		Config:              cfg,
		Logger:              discardSetupLogger(),
		TokenFile:           tokenFile,
		IlinkCredentialFile: filepath.Join(dir, "ilink-token.json"),
		Login:               login,
		Now:                 func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if !server.Enabled() {
		t.Fatal("setup must be enabled after EnsureTokenFile")
	}
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	t.Cleanup(server.Close)
	return &setupFixture{
		server: server, store: st, token: strings.TrimSpace(string(tokenBytes)),
		http: httpServer, dir: dir,
	}
}

func discardSetupLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func (f *setupFixture) do(t *testing.T, method, path string, body any, token string) (*http.Response, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, f.http.URL+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("X-Setup-Token", token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	payload := map[string]any{}
	_ = json.NewDecoder(response.Body).Decode(&payload)
	return response, payload
}

func TestEnsureTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "setup-token")
	created, err := EnsureTokenFile(path, time.Now)
	if err != nil || !created {
		t.Fatalf("EnsureTokenFile() = %t, %v", created, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	if created, err := EnsureTokenFile(path, time.Now); err != nil || created {
		t.Fatalf("second EnsureTokenFile() = %t, %v", created, err)
	}
}

func TestDisabledWithoutToken(t *testing.T) {
	server, err := New(Options{
		Store:               openSetupStore(t),
		Cipher:              mustCipher(t),
		TokenFile:           filepath.Join(t.TempDir(), "missing-token"),
		IlinkCredentialFile: filepath.Join(t.TempDir(), "token.json"),
		Logger:              discardSetupLogger(),
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if server.Enabled() {
		t.Fatal("setup must be disabled without a token file")
	}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	response, err := http.Get(httpServer.URL + "/setup/api/status")
	if err != nil {
		t.Fatalf("GET status: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	var payload map[string]any
	_ = json.NewDecoder(response.Body).Decode(&payload)
	if payload["enabled"] != false {
		t.Fatalf("status = %v", payload)
	}
}

func TestStatusAndTokenEnforcement(t *testing.T) {
	f := newSetupFixture(t, nil)

	response, payload := f.do(t, http.MethodGet, "/setup/api/status", nil, "")
	if response.StatusCode != http.StatusOK || payload["enabled"] != true {
		t.Fatalf("status = %d %v", response.StatusCode, payload)
	}
	if payload["users"] != float64(0) || payload["sites"] != float64(0) {
		t.Fatalf("counts = %v", payload)
	}

	response, _ = f.do(t, http.MethodPost, "/setup/api/admin", map[string]any{"name": "x", "password": "test-password-123"}, "")
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", response.StatusCode)
	}
	response, _ = f.do(t, http.MethodPost, "/setup/api/admin", map[string]any{"name": "x", "password": "test-password-123"}, "wrong")
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", response.StatusCode)
	}
}

func TestAdminSiteBindingFlow(t *testing.T) {
	f := newSetupFixture(t, nil)
	admin, payload := f.do(t, http.MethodPost, "/setup/api/admin", map[string]any{"name": "站长", "password": "test-password-123"}, f.token)
	if admin.StatusCode != http.StatusOK {
		t.Fatalf("admin status = %d %v", admin.StatusCode, payload)
	}
	if payload["user_id"] != float64(1) {
		t.Fatalf("admin = %v", payload)
	}
	if _, err := f.store.GetAdminCredentialByUserID(context.Background(), 1); err != nil {
		t.Fatalf("admin credential not saved: %v", err)
	}
	// 重复创建必须冲突。
	if response, _ := f.do(t, http.MethodPost, "/setup/api/admin", map[string]any{"name": "又一位", "password": "test-password-123"}, f.token); response.StatusCode != http.StatusConflict {
		t.Fatalf("second admin status = %d, want 409", response.StatusCode)
	}

	siteServer, err := New(Options{
		Store: f.store, Cipher: mustCipher(t), Config: config.Config{
			WPHTTPTimeoutMS: 2000,
		},
		Logger:              discardSetupLogger(),
		TokenFile:           filepath.Join(f.dir, "setup-token"),
		IlinkCredentialFile: filepath.Join(f.dir, "ilink-token.json"),
		Login:               nil,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	siteServer.clientFactory = func(string, string, string, string) (relay.WPClient, error) {
		return &fakeWP{
			health: wpclient.Health{OK: true, WPVersion: "6.8.2"},
			site: wpclient.Site{
				Name: "示例站点", URL: "https://example.com", PluginVersion: "0.4.0",
				APIVersion: "wpbot/v1", Timezone: "Asia/Shanghai",
			},
		}, nil
	}
	siteHTTP := httptest.NewServer(siteServer.Handler())
	defer siteHTTP.Close()

	body := map[string]any{
		"url": "https://example.com", "name": "示例站点", "username": "wpbot",
		"app_password": "app-pass", "user_id": 1, "role": "owner",
	}
	request, _ := http.NewRequest(http.MethodPost, siteHTTP.URL+"/setup/api/site", marshalBody(t, body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Setup-Token", f.token)
	siteResponse, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("site request: %v", err)
	}
	defer func() { _ = siteResponse.Body.Close() }()
	sitePayload := map[string]any{}
	_ = json.NewDecoder(siteResponse.Body).Decode(&sitePayload)
	if siteResponse.StatusCode != http.StatusOK || sitePayload["site_id"] != float64(1) {
		t.Fatalf("site = %d %v", siteResponse.StatusCode, sitePayload)
	}

	response, bindPayload := f.do(t, http.MethodPost, "/setup/api/binding-code",
		map[string]any{"user_id": 1, "ttl_seconds": 300}, f.token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("binding status = %d %v", response.StatusCode, bindPayload)
	}
	code, _ := bindPayload["binding_code"].(string)
	if code == "" || !strings.Contains(code, "-") {
		t.Fatalf("binding code = %q", code)
	}
	var count int
	if err := f.store.DB().QueryRow(
		`SELECT COUNT(*) FROM binding_codes WHERE code_hash = ?`, bindingcode.Hash(code)).Scan(&count); err != nil {
		t.Fatalf("query binding code: %v", err)
	}
	if count != 1 {
		t.Fatalf("binding code rows = %d", count)
	}
}

func TestSiteUnreachable(t *testing.T) {
	f := newSetupFixture(t, nil)
	if response, _ := f.do(t, http.MethodPost, "/setup/api/admin", map[string]any{"name": "站长", "password": "test-password-123"}, f.token); response.StatusCode != http.StatusOK {
		t.Fatalf("admin status = %d", response.StatusCode)
	}
	server, err := New(Options{
		Store: f.store, Cipher: mustCipher(t), Config: config.Config{WPHTTPTimeoutMS: 2000},
		Logger:              discardSetupLogger(),
		TokenFile:           filepath.Join(f.dir, "setup-token"),
		IlinkCredentialFile: filepath.Join(f.dir, "ilink-token.json"),
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	server.clientFactory = func(string, string, string, string) (relay.WPClient, error) {
		return &fakeWP{err: &wpclient.Error{Code: "SITE_UNREACHABLE", Message: "down"}}, nil
	}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	request, _ := http.NewRequest(http.MethodPost, httpServer.URL+"/setup/api/site", marshalBody(t, map[string]any{
		"url": "https://example.com", "name": "示例站点", "username": "wpbot",
		"app_password": "p", "user_id": 1, "role": "owner",
	}))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Setup-Token", f.token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("site request: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", response.StatusCode)
	}
}

func TestIlinkLoginSession(t *testing.T) {
	login := func(ctx context.Context, onQR func(scanURL, qrCode string)) error {
		onQR("https://example.com/qr.png", "raw-qr")
		return nil
	}
	f := newSetupFixture(t, login)
	response, payload := f.do(t, http.MethodPost, "/setup/api/ilink/login", map[string]any{}, f.token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d %v", response.StatusCode, payload)
	}
	sessionID, _ := payload["session_id"].(string)
	if sessionID == "" || payload["scan_url"] != "https://example.com/qr.png" {
		t.Fatalf("login payload = %v", payload)
	}
	// 轮询等待 goroutine 记录成功。
	deadline := time.Now().Add(2 * time.Second)
	for {
		response, statusPayload := f.do(t, http.MethodGet, "/setup/api/ilink/login/"+sessionID, nil, "")
		if response.StatusCode != http.StatusOK {
			t.Fatalf("poll status = %d", response.StatusCode)
		}
		if statusPayload["status"] == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("login did not succeed: %v", statusPayload)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 二维码由 Relay 本地渲染；img 无法带 X-Setup-Token，前端用 fetch+blob。
	request, err := http.NewRequest(http.MethodGet, f.http.URL+"/setup/api/ilink/qr/"+sessionID, nil)
	if err != nil {
		t.Fatalf("new qr request: %v", err)
	}
	request.Header.Set("X-Setup-Token", f.token)
	qrResponse, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("qr request: %v", err)
	}
	defer func() { _ = qrResponse.Body.Close() }()
	png, _ := io.ReadAll(qrResponse.Body)
	if qrResponse.StatusCode != http.StatusOK || qrResponse.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("qr = %d %s", qrResponse.StatusCode, qrResponse.Header.Get("Content-Type"))
	}
	if len(png) < 8 || png[0] != 0x89 || string(png[1:4]) != "PNG" {
		t.Fatal("qr is not a PNG")
	}
	without, err := http.Get(f.http.URL + "/setup/api/ilink/qr/" + sessionID)
	if err != nil {
		t.Fatalf("qr without token: %v", err)
	}
	defer func() { _ = without.Body.Close() }()
	if without.StatusCode != http.StatusUnauthorized {
		t.Fatalf("qr without token = %d", without.StatusCode)
	}
}

func TestCompleteSetup(t *testing.T) {
	f := newSetupFixture(t, nil)
	if response, _ := f.do(t, http.MethodPost, "/setup/api/complete", map[string]any{}, f.token); response.StatusCode != http.StatusBadRequest {
		t.Fatalf("complete without admin = %d, want 400", response.StatusCode)
	}
	if response, _ := f.do(t, http.MethodPost, "/setup/api/admin", map[string]any{"name": "站长", "password": "test-password-123"}, f.token); response.StatusCode != http.StatusOK {
		t.Fatalf("admin status = %d", response.StatusCode)
	}
	response, payload := f.do(t, http.MethodPost, "/setup/api/complete", map[string]any{}, f.token)
	if response.StatusCode != http.StatusOK || payload["ok"] != true {
		t.Fatalf("complete = %d %v", response.StatusCode, payload)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "setup-token")); !os.IsNotExist(err) {
		t.Fatalf("token file should be removed: %v", err)
	}
	if f.server.Enabled() {
		t.Fatal("server must be disabled after completion")
	}
	if response, _ := f.do(t, http.MethodPost, "/setup/api/admin", map[string]any{"name": "x", "password": "test-password-123"}, f.token); response.StatusCode != http.StatusGone {
		t.Fatalf("post-complete status = %d, want 410", response.StatusCode)
	}
}

// fakeWP 只实现 Health/Site；其余方法由嵌入的 nil 接口满足（调用即 panic，但测试不会用到）。
type fakeWP struct {
	relay.WPClient
	health wpclient.Health
	site   wpclient.Site
	err    error
}

func (f *fakeWP) Health(context.Context) (wpclient.Health, error) { return f.health, f.err }
func (f *fakeWP) Site(context.Context) (wpclient.Site, error)     { return f.site, f.err }

func marshalBody(t *testing.T, body map[string]any) io.Reader {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return bytes.NewReader(encoded)
}

func openSetupStore(t *testing.T) *store.Store {
	t.Helper()
	cfg := config.Config{
		AppEnv: config.EnvTest, DatabasePath: filepath.Join(t.TempDir(), "wpbot.db"), DBBusyTimeoutMS: 5000,
	}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	return st
}

func mustCipher(t *testing.T) *secret.Cipher {
	t.Helper()
	cipher, err := secret.New(setupTestKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}
	return cipher
}

func TestSelfCheckReportsMissingSetup(t *testing.T) {
	f := newSetupFixture(t, nil)
	response, payload := f.do(t, http.MethodPost, "/setup/api/check", map[string]any{}, f.token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	checks, _ := payload["checks"].([]any)
	if len(checks) < 4 {
		t.Fatalf("checks = %v", payload["checks"])
	}
	if payload["ok"] != false {
		t.Fatalf("ok = %v, want false (nothing configured)", payload["ok"])
	}
	names := map[string]bool{}
	for _, item := range checks {
		entry, _ := item.(map[string]any)
		names[entry["name"].(string)] = entry["ok"].(bool)
	}
	if names["微信连接"] || names["WordPress 站点"] || names["AI"] {
		t.Fatalf("checks = %v", names)
	}
}

func TestAllChecksOK(t *testing.T) {
	if !allChecksOK([]setupCheck{{Name: "a", OK: true}, {Name: "b", OK: true}}) {
		t.Fatal("all ok expected")
	}
	if allChecksOK([]setupCheck{{Name: "a", OK: true}, {Name: "b", OK: false}}) {
		t.Fatal("should be false")
	}
}

func TestAIConfigSavesWithoutEchoingKey(t *testing.T) {
	var gotProvider, gotModel, gotKey string
	f := newSetupFixture(t, nil)
	if err := f.server.ConfigureSaveAIForTest(func(ctx context.Context, provider, baseURL, apiKey, model string) error {
		gotProvider, gotModel, gotKey = provider, model, apiKey
		return nil
	}); err != nil {
		t.Fatalf("ConfigureSaveAIForTest: %v", err)
	}
	response, payload := f.do(t, http.MethodPost, "/setup/api/ai", map[string]any{
		"provider": "deepseek", "base_url": "https://api.deepseek.com", "api_key": "sk-secret",
		"model": "deepseek-chat",
	}, f.token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d payload=%v", response.StatusCode, payload)
	}
	if gotProvider != "deepseek" || gotModel != "deepseek-chat" || gotKey != "sk-secret" {
		t.Fatalf("saved = %q %q %q", gotProvider, gotModel, gotKey)
	}
	for _, value := range payload {
		if text, ok := value.(string); ok && strings.Contains(text, "sk-secret") {
			t.Fatal("api key must not be echoed")
		}
	}

	response, _ = f.do(t, http.MethodPost, "/setup/api/ai", map[string]any{"provider": ""}, f.token)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing provider = %d", response.StatusCode)
	}
}

func TestAIConfigWithoutSaver(t *testing.T) {
	f := newSetupFixture(t, nil)
	response, _ := f.do(t, http.MethodPost, "/setup/api/ai", map[string]any{
		"provider": "deepseek", "model": "deepseek-chat",
	}, f.token)
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.StatusCode)
	}
}
