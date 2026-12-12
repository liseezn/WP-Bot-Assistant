package admin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/adminauth"
	"github.com/liseezn/wp-bot-assistant/relay/internal/bindingcode"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/settings"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

const adminTestKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

type adminFixture struct {
	store   *store.Store
	auth    *adminauth.Service
	manager *settings.Manager
	control *fakeController
	server  *httptest.Server
	userID  int64
	version string
}

type fakeController struct {
	running           bool
	lastErr           string
	startErr          error
	credentialExpired bool
}

func (f *fakeController) Start(context.Context) error {
	if f.startErr != nil {
		return f.startErr
	}
	f.running = true
	return nil
}

func (f *fakeController) Stop(context.Context) error { f.running = false; return nil }
func (f *fakeController) Running() bool              { return f.running }
func (f *fakeController) LastError() string          { return f.lastErr }
func (f *fakeController) CredentialExpired() bool    { return f.credentialExpired }

func newAdminFixture(t *testing.T, password string) *adminFixture {
	t.Helper()
	cfg := config.Config{
		AppEnv: config.EnvTest, DatabasePath: filepath.Join(t.TempDir(), "wpbot.db"), DBBusyTimeoutMS: 5000,
		RateLimitPerMinute: 30, ConfirmationTTLSeconds: 300, DedupRetentionHours: 72,
		WPHTTPTimeoutMS: 15000, WPPerPageMax: 50, SiteEventPollSeconds: 60,
	}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	user, err := st.CreateUser(context.Background(), "站长")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	cipher, err := secret.New(adminTestKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}
	manager, err := settings.New(cfg, st, cipher, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("settings.New() error = %v", err)
	}
	auth, err := adminauth.New(adminauth.Options{Store: st, Iterations: 1000})
	if err != nil {
		t.Fatalf("adminauth.New() error = %v", err)
	}
	if password != "" {
		if err := auth.SetPassword(context.Background(), user.ID, password); err != nil {
			t.Fatalf("SetPassword() error = %v", err)
		}
	}
	control := &fakeController{}
	handler, err := New(Options{Store: st, Auth: auth, Manager: manager,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:   "1.0.3-test",
		StartedAt: time.Now().Add(-2 * time.Hour),
		IlinkLogin: func(ctx context.Context, onQR func(scanURL, qrCode string)) error {
			onQR("https://example.com/qr.png", "raw-qr")
			return nil
		},
		IlinkCredentialRef: filepath.Join(t.TempDir(), "ilink-token.json"),
		IlinkController:    control,
		SiteCheck: func(ctx context.Context, siteID int64) (SiteCheckResult, error) {
			return SiteCheckResult{Status: store.SiteStatusActive, PluginVersion: "0.5.0"}, nil
		},
		Reconcile: func(ctx context.Context, taskID int64) (ReconcileResult, error) {
			return ReconcileResult{Outcome: "succeeded", Detail: "文章已是发布状态"}, nil
		},
		AITest: func(ctx context.Context, prompt string) (string, int64, error) {
			return "test-model", 42, nil
		},
		Timings: func() []MessageTiming {
			return []MessageTiming{{RequestID: "req_test", Outcome: "success", DurationMS: 12, At: "2026-12-02T00:00:00Z"}}
		},
		Logs: func() []LogEntry {
			return []LogEntry{{Ts: "2026-12-03T00:00:00Z", Level: "INFO", Message: "hello"}}
		},
	})
	if err != nil {
		t.Fatalf("admin.New() error = %v", err)
	}
	server := httptest.NewServer(handler.Handler())
	t.Cleanup(server.Close)
	return &adminFixture{store: st, auth: auth, manager: manager, control: control, server: server, userID: user.ID, version: "1.0.3-test"}
}

func (f *adminFixture) request(t *testing.T, method, path string, body any, cookie, csrf string) (*http.Response, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, f.server.URL+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		request.AddCookie(&http.Cookie{Name: adminauth.SessionCookieName, Value: cookie})
	}
	if csrf != "" {
		request.Header.Set(adminauth.CSRFHeader, csrf)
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

func sessionCookie(t *testing.T, response *http.Response) string {
	t.Helper()
	for _, cookie := range response.Cookies() {
		if cookie.Name == adminauth.SessionCookieName {
			return cookie.Value
		}
	}
	return ""
}

func TestLoginSessionLogout(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")

	response, payload := f.request(t, http.MethodGet, "/admin/api/session", nil, "", "")
	if response.StatusCode != http.StatusOK || payload["authenticated"] != false || payload["has_credential"] != true {
		t.Fatalf("session = %d %v", response.StatusCode, payload)
	}

	response, _ = f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "wrong-password-123"}, "", "")
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d", response.StatusCode)
	}

	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d %v", response.StatusCode, loginPayload)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)
	if cookie == "" || csrf == "" {
		t.Fatalf("cookie=%q csrf=%q", cookie, csrf)
	}

	_, sessionPayload := f.request(t, http.MethodGet, "/admin/api/session", nil, cookie, "")
	if sessionPayload["authenticated"] != true {
		t.Fatalf("session payload = %v", sessionPayload)
	}
	user, _ := sessionPayload["user"].(map[string]any)
	if user["name"] != "站长" {
		t.Fatalf("user = %v", user)
	}

	if response, _ := f.request(t, http.MethodPost, "/admin/api/logout", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("logout without csrf = %d, want 403", response.StatusCode)
	}
	if response, _ := f.request(t, http.MethodPost, "/admin/api/logout", map[string]any{}, cookie, csrf); response.StatusCode != http.StatusOK {
		t.Fatalf("logout = %d", response.StatusCode)
	}
	if _, payload := f.request(t, http.MethodGet, "/admin/api/session", nil, cookie, ""); payload["authenticated"] != false {
		t.Fatalf("session after logout = %v", payload)
	}
}

func TestLoginRateLimited(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	for i := 0; i < 10; i++ {
		response, _ := f.request(t, http.MethodPost, "/admin/api/login",
			map[string]any{"username": "站长", "password": "wrong-password-123"}, "", "")
		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d", i+1, response.StatusCode)
		}
	}
	response, payload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("rate limited status = %d %v", response.StatusCode, payload)
	}
}

func TestAdminPageSecurityHeaders(t *testing.T) {
	f := newAdminFixture(t, "")
	response, _ := f.request(t, http.MethodGet, "/admin", nil, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d", response.StatusCode)
	}
	if got := response.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if got := response.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := response.Header.Get("Content-Security-Policy"); !strings.Contains(got, "frame-ancestors 'none'") {
		t.Fatalf("CSP = %q", got)
	}
}

func TestNoCredentialState(t *testing.T) {
	f := newAdminFixture(t, "")
	_, payload := f.request(t, http.MethodGet, "/admin/api/session", nil, "", "")
	if payload["has_credential"] != false {
		t.Fatalf("payload = %v", payload)
	}
	if response, _ := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "whatever-password"}, "", ""); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login without credential = %d", response.StatusCode)
	}
}

func TestSettingsAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	response, payload := f.request(t, http.MethodGet, "/admin/api/settings", nil, cookie, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("get settings = %d %v", response.StatusCode, payload)
	}
	values, _ := payload["values"].(map[string]any)
	if values["rate_limit.per_minute"] != float64(30) {
		t.Fatalf("values = %v", values)
	}
	if values["ai.api_key"] != "" {
		t.Fatalf("secret must be masked: %v", values)
	}

	if response, _ := f.request(t, http.MethodPut, "/admin/api/settings",
		map[string]any{"values": map[string]any{"rate_limit.per_minute": 10}}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("put without csrf = %d, want 403", response.StatusCode)
	}

	response, payload = f.request(t, http.MethodPut, "/admin/api/settings",
		map[string]any{"values": map[string]any{"rate_limit.per_minute": 10, "confirmation.ttl_seconds": 120}},
		cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("put settings = %d %v", response.StatusCode, payload)
	}
	if f.manager.Runtime().RateLimitPerMinute != 10 || f.manager.Runtime().ConfirmationTTLSeconds != 120 {
		t.Fatalf("runtime = %+v", f.manager.Runtime())
	}

	var count int
	if err := f.store.DB().QueryRow(
		`SELECT COUNT(*) FROM audit_events WHERE event_type = 'settings.updated'`).Scan(&count); err != nil {
		t.Fatalf("query audit: %v", err)
	}
	if count != 1 {
		t.Fatalf("settings.updated audit = %d", count)
	}

	// 非法值不生效。
	if response, _ := f.request(t, http.MethodPut, "/admin/api/settings",
		map[string]any{"values": map[string]any{"rate_limit.per_minute": 0}}, cookie, csrf); response.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid put = %d, want 400", response.StatusCode)
	}
	if f.manager.Runtime().RateLimitPerMinute != 10 {
		t.Fatal("invalid update must not change runtime")
	}
}

func TestIlinkLoginAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	if response, _ := f.request(t, http.MethodGet, "/admin/api/ilink/status", nil, "", ""); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status without auth = %d", response.StatusCode)
	}
	response, payload := f.request(t, http.MethodGet, "/admin/api/ilink/status", nil, cookie, "")
	if response.StatusCode != http.StatusOK || payload["credential_exists"] != false || payload["enabled"] != false {
		t.Fatalf("status = %d %v", response.StatusCode, payload)
	}

	if response, _ := f.request(t, http.MethodPost, "/admin/api/ilink/login", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("login without csrf = %d, want 403", response.StatusCode)
	}
	response, payload = f.request(t, http.MethodPost, "/admin/api/ilink/login", map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("start login = %d %v", response.StatusCode, payload)
	}
	sessionID, _ := payload["session_id"].(string)
	if sessionID == "" || payload["scan_url"] != "https://example.com/qr.png" {
		t.Fatalf("payload = %v", payload)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		response, payload = f.request(t, http.MethodGet, "/admin/api/ilink/login/"+sessionID, nil, cookie, "")
		if response.StatusCode != http.StatusOK {
			t.Fatalf("poll = %d", response.StatusCode)
		}
		if payload["status"] == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("poll timeout: %v", payload)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 二维码由 Relay 本地渲染，不依赖微信网页能否当图片使用。
	request, err := http.NewRequest(http.MethodGet, f.server.URL+"/admin/api/ilink/qr/"+sessionID, nil)
	if err != nil {
		t.Fatalf("new qr request: %v", err)
	}
	request.AddCookie(&http.Cookie{Name: adminauth.SessionCookieName, Value: cookie})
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
		t.Fatalf("not a PNG: %x", png[:min(8, len(png))])
	}
	if qrResponse, _ := f.request(t, http.MethodGet, "/admin/api/ilink/qr/"+sessionID, nil, "", ""); qrResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("qr without auth = %d", qrResponse.StatusCode)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestPairingCodeAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	if response, _ := f.request(t, http.MethodPost, "/admin/api/pairing-code", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("pairing without csrf = %d, want 403", response.StatusCode)
	}
	response, payload := f.request(t, http.MethodPost, "/admin/api/pairing-code",
		map[string]any{"ttl_seconds": 600}, cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("pairing = %d %v", response.StatusCode, payload)
	}
	code, _ := payload["pairing_code"].(string)
	if len(code) != 11 || code[5] != '-' {
		t.Fatalf("code = %q", code)
	}
	encoded, _ := payload["pairing_string"].(string)
	if !strings.HasPrefix(encoded, "wpbot1:") {
		t.Fatalf("pairing string = %q", encoded)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(encoded, "wpbot1:"))
	if err != nil {
		t.Fatalf("decode pairing string: %v", err)
	}
	var parsed map[string]string
	if err := json.Unmarshal(decoded, &parsed); err != nil {
		t.Fatalf("unmarshal pairing string: %v", err)
	}
	if parsed["c"] != code || !strings.HasPrefix(parsed["u"], "http://127.0.0.1:") {
		t.Fatalf("parsed = %v", parsed)
	}
	if exists, err := f.store.SettingExists(context.Background(), "pairing.code"); err != nil || exists {
		// 仅仅是确认没有把配对码写进 app_settings。
		t.Fatalf("unexpected setting: %v %v", exists, err)
	}
}

func TestIlinkStartStopAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	if response, _ := f.request(t, http.MethodPost, "/admin/api/ilink/start", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("start without csrf = %d", response.StatusCode)
	}
	response, payload := f.request(t, http.MethodPost, "/admin/api/ilink/start", map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK || payload["running"] != true {
		t.Fatalf("start = %d %v", response.StatusCode, payload)
	}
	if !f.control.running {
		t.Fatal("controller not started")
	}
	_, statusPayload := f.request(t, http.MethodGet, "/admin/api/ilink/status", nil, cookie, "")
	if statusPayload["running"] != true || statusPayload["controllable"] != true {
		t.Fatalf("status = %v", statusPayload)
	}

	response, payload = f.request(t, http.MethodPost, "/admin/api/ilink/stop", map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK || payload["running"] != false {
		t.Fatalf("stop = %d %v", response.StatusCode, payload)
	}
	if f.control.running {
		t.Fatal("controller still running")
	}

	f.control.startErr = errors.New("credential missing")
	if response, _ := f.request(t, http.MethodPost, "/admin/api/ilink/start", map[string]any{}, cookie, csrf); response.StatusCode != http.StatusBadGateway {
		t.Fatalf("start failure = %d, want 502", response.StatusCode)
	}
}

func TestIlinkQRContentPrefersOfficialURL(t *testing.T) {
	if got := ilinkQRContent("https://liteapp.weixin.qq.com/q/x", "raw"); got != "https://liteapp.weixin.qq.com/q/x" {
		t.Fatalf("content = %q", got)
	}
	if got := ilinkQRContent("", "raw"); got != "raw" {
		t.Fatalf("fallback = %q", got)
	}
}

func TestBindingCodeAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	if response, _ := f.request(t, http.MethodPost, "/admin/api/binding-code", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("binding without csrf = %d", response.StatusCode)
	}
	response, payload := f.request(t, http.MethodPost, "/admin/api/binding-code",
		map[string]any{"ttl_seconds": 600}, cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("binding = %d %v", response.StatusCode, payload)
	}
	code, _ := payload["binding_code"].(string)
	if len(code) != 9 || code[4] != '-' {
		t.Fatalf("code = %q", code)
	}
	if payload["user_id"] != float64(f.userID) {
		t.Fatalf("user_id = %v", payload["user_id"])
	}
	var count int
	if err := f.store.DB().QueryRow(
		`SELECT COUNT(*) FROM binding_codes WHERE code_hash = ?`, bindingcode.Hash(code)).Scan(&count); err != nil {
		t.Fatalf("query binding code: %v", err)
	}
	if count != 1 {
		t.Fatalf("binding code rows = %d", count)
	}
	if response, _ := f.request(t, http.MethodPost, "/admin/api/binding-code",
		map[string]any{"user_id": 9999}, cookie, csrf); response.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown user = %d, want 400", response.StatusCode)
	}
}

func TestSitesTimingsAITestAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	// 空列表。
	_, payload := f.request(t, http.MethodGet, "/admin/api/sites", nil, cookie, "")
	if len(payload["sites"].([]any)) != 0 {
		t.Fatalf("sites = %v", payload)
	}

	if _, err := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://example.com", Name: "示例站点", CredentialRef: "v1:secret", Status: store.SiteStatusActive,
	}); err != nil {
		t.Fatalf("CreateSite() error = %v", err)
	}
	_, payload = f.request(t, http.MethodGet, "/admin/api/sites", nil, cookie, "")
	sites, _ := payload["sites"].([]any)
	if len(sites) != 1 {
		t.Fatalf("sites = %v", payload)
	}
	site := sites[0].(map[string]any)
	if site["url"] != "https://example.com" || site["credential_ref"] != nil {
		t.Fatalf("site = %v", site)
	}

	_, timingsPayload := f.request(t, http.MethodGet, "/admin/api/timings", nil, cookie, "")
	if timings, _ := timingsPayload["timings"].([]any); len(timings) != 1 {
		t.Fatalf("timings = %v", timingsPayload)
	}

	if response, _ := f.request(t, http.MethodPost, "/admin/api/ai/test", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("ai test without csrf = %d", response.StatusCode)
	}
	response, payload = f.request(t, http.MethodPost, "/admin/api/ai/test", map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK || payload["ok"] != true || payload["model"] != "test-model" {
		t.Fatalf("ai test = %d %v", response.StatusCode, payload)
	}
}

func TestSiteCheckStatusTasksAuditAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	site, err := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://example.com", Name: "示例站点", CredentialRef: "v1:x", Status: store.SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite() error = %v", err)
	}
	if response, _ := f.request(t, http.MethodPost, "/admin/api/sites/"+strconv.FormatInt(site.ID, 10)+"/check", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("check without csrf = %d", response.StatusCode)
	}
	response, payload := f.request(t, http.MethodPost, "/admin/api/sites/"+strconv.FormatInt(site.ID, 10)+"/check", map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK || payload["ok"] != true {
		t.Fatalf("check = %d %v", response.StatusCode, payload)
	}

	response, payload = f.request(t, http.MethodPost, "/admin/api/sites/"+strconv.FormatInt(site.ID, 10)+"/status",
		map[string]any{"status": "disabled"}, cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d %v", response.StatusCode, payload)
	}
	updated, err := f.store.GetSite(context.Background(), site.ID)
	if err != nil || updated.Status != store.SiteStatusDisabled {
		t.Fatalf("site status = %+v, %v", updated, err)
	}

	_, tasks := f.request(t, http.MethodGet, "/admin/api/tasks", nil, cookie, "")
	if _, ok := tasks["tasks"].([]any); !ok {
		t.Fatalf("tasks = %v", tasks)
	}
	_, audit := f.request(t, http.MethodGet, "/admin/api/audit", nil, cookie, "")
	if records, ok := audit["audit"].([]any); !ok || len(records) == 0 {
		t.Fatalf("audit = %v", audit)
	}
}

func TestSiteUpdateDeleteAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	site, err := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://example.com", Name: "旧名", CredentialRef: "v1:x", Status: store.SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite() error = %v", err)
	}

	if response, _ := f.request(t, http.MethodPatch, "/admin/api/sites/"+strconv.FormatInt(site.ID, 10),
		map[string]any{"name": "新名", "note": "备注"}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("patch without csrf = %d", response.StatusCode)
	}
	response, payload := f.request(t, http.MethodPatch, "/admin/api/sites/"+strconv.FormatInt(site.ID, 10),
		map[string]any{"name": "新名", "note": "备注"}, cookie, csrf)
	if response.StatusCode != http.StatusOK || payload["ok"] != true {
		t.Fatalf("patch = %d %v", response.StatusCode, payload)
	}
	updated, err := f.store.GetSite(context.Background(), site.ID)
	if err != nil || updated.Name != "新名" || updated.Note != "备注" {
		t.Fatalf("site = %+v, %v", updated, err)
	}

	if response, _ := f.request(t, http.MethodDelete, "/admin/api/sites/"+strconv.FormatInt(site.ID, 10), map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("delete without csrf = %d", response.StatusCode)
	}
	response, payload = f.request(t, http.MethodDelete, "/admin/api/sites/"+strconv.FormatInt(site.ID, 10), map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK || payload["ok"] != true {
		t.Fatalf("delete = %d %v", response.StatusCode, payload)
	}
	if response, _ := f.request(t, http.MethodDelete, "/admin/api/sites/"+strconv.FormatInt(site.ID, 10), map[string]any{}, cookie, csrf); response.StatusCode != http.StatusNotFound {
		t.Fatalf("delete again = %d", response.StatusCode)
	}
}

func TestUsersPrincipalsTaskRetryAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	account, err := f.store.EnsureChannelAccount(context.Background(), "ilink", "default")
	if err != nil {
		t.Fatalf("EnsureChannelAccount() error = %v", err)
	}
	if _, err := f.store.BindPrincipal(context.Background(), account.ID, "wx_admin", f.userID); err != nil {
		t.Fatalf("BindPrincipal() error = %v", err)
	}

	_, users := f.request(t, http.MethodGet, "/admin/api/users", nil, cookie, "")
	if len(users["users"].([]any)) < 1 {
		t.Fatalf("users = %v", users)
	}
	_, principals := f.request(t, http.MethodGet, "/admin/api/principals", nil, cookie, "")
	rows, _ := principals["principals"].([]any)
	if len(rows) != 1 {
		t.Fatalf("principals = %v", principals)
	}
	pid := int64(rows[0].(map[string]any)["id"].(float64))

	if response, _ := f.request(t, http.MethodPost, "/admin/api/principals/"+strconv.FormatInt(pid, 10)+"/revoke", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("revoke without csrf = %d", response.StatusCode)
	}
	if response, _ := f.request(t, http.MethodPost, "/admin/api/principals/"+strconv.FormatInt(pid, 10)+"/revoke", map[string]any{}, cookie, csrf); response.StatusCode != http.StatusOK {
		t.Fatalf("revoke = %d", response.StatusCode)
	}

	// task retry
	site, _ := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://example.com", Name: "站点", CredentialRef: "v1:x", Status: store.SiteStatusActive,
	})
	task, _, _ := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: site.ID, UserID: f.userID, Action: "post.publish",
		PayloadJSON: "{}", PayloadHash: "h", IdempotencyKey: "k",
	})
	if _, err := f.store.DB().ExecContext(context.Background(), `UPDATE tasks SET status='failed' WHERE id=?`, task.ID); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	if response, _ := f.request(t, http.MethodPost, "/admin/api/tasks/"+strconv.FormatInt(task.ID, 10)+"/retry", map[string]any{}, cookie, ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("retry without csrf = %d", response.StatusCode)
	}
	response, payload := f.request(t, http.MethodPost, "/admin/api/tasks/"+strconv.FormatInt(task.ID, 10)+"/retry", map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK || payload["ok"] != true {
		t.Fatalf("retry = %d %v", response.StatusCode, payload)
	}
}

func TestUserContentPreferencesAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	path := "/admin/api/users/" + strconv.FormatInt(f.userID, 10)
	response, payload := f.request(t, http.MethodPatch, path, map[string]any{
		"default_post_status": "pending",
		"default_language":    "zh-CN",
		"writing_style":       "简洁",
	}, cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("patch = %d payload=%v", response.StatusCode, payload)
	}
	if payload["default_post_status"] != "pending" || payload["writing_style"] != "简洁" {
		t.Fatalf("payload = %v", payload)
	}

	response, _ = f.request(t, http.MethodPatch, path, map[string]any{"default_post_status": "publish"}, cookie, csrf)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid status = %d, want 400", response.StatusCode)
	}

	_, list := f.request(t, http.MethodGet, "/admin/api/users", nil, cookie, "")
	users, _ := list["users"].([]any)
	first, _ := users[0].(map[string]any)
	if first["default_post_status"] != "pending" {
		t.Fatalf("users payload = %v", first)
	}
}

func TestTasksAPIReturnsSteps(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	_ = loginPayload

	site, err := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://steps-api.example.com", Name: "步骤站", RouteSecret: "abcdefghij", CredentialRef: "cred",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	created, _, err := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: site.ID, UserID: f.userID, Action: "post.create",
		PayloadJSON: `{}`, PayloadHash: "hash", IdempotencyKey: "idem-steps-api", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := f.store.CreateTaskSteps(context.Background(), created.ID, []store.TaskStepInput{
		{StepType: "generate_content"}, {StepType: "create_post"}, {StepType: "set_seo"},
	}); err != nil {
		t.Fatalf("CreateTaskSteps: %v", err)
	}
	steps, _ := f.store.ListTaskSteps(context.Background(), created.ID)
	if err := f.store.UpdateTaskStep(context.Background(), steps[1].ID, store.TaskStepFailed, "", "WP_UPSTREAM_ERROR"); err != nil {
		t.Fatalf("UpdateTaskStep: %v", err)
	}

	_, payload := f.request(t, http.MethodGet, "/admin/api/tasks", nil, cookie, "")
	tasks, _ := payload["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("tasks = %v", payload)
	}
	first, _ := tasks[0].(map[string]any)
	if first["failed_step"] != "create_post" {
		t.Fatalf("failed_step = %v", first["failed_step"])
	}
	stepList, _ := first["steps"].([]any)
	if len(stepList) != 3 {
		t.Fatalf("steps = %v", first["steps"])
	}
}

func TestTaskCancelAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	site, err := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://cancel-api.example.com", Name: "取消站", RouteSecret: "abcdefghij", CredentialRef: "cred",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	created, _, err := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: site.ID, UserID: f.userID, Action: "post.publish",
		PayloadJSON: `{"post_id":1}`, PayloadHash: "hash", IdempotencyKey: "idem-cancel-api", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	path := "/admin/api/tasks/" + strconv.FormatInt(created.ID, 10) + "/cancel"
	response, payload := f.request(t, http.MethodPost, path, map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("cancel = %d payload=%v", response.StatusCode, payload)
	}
	updated, _ := f.store.GetTask(context.Background(), created.ID)
	if updated.Status != store.TaskStatusCancelled {
		t.Fatalf("status = %q", updated.Status)
	}
	// 已取消失败：再次取消返回 409。
	response, _ = f.request(t, http.MethodPost, path, map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("cancel twice = %d, want 409", response.StatusCode)
	}
}

func TestTaskReconcileAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	site, err := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://reconcile.example.com", Name: "核对站", RouteSecret: "abcdefghij", CredentialRef: "cred",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	created, _, err := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: site.ID, UserID: f.userID, Action: "post.publish",
		PayloadJSON: `{"post_id":42}`, PayloadHash: "hash", IdempotencyKey: "idem-reconcile-api", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := f.store.MarkTaskReconciliation(context.Background(), created.ID, "TASK_TIMEOUT"); err != nil {
		t.Fatalf("MarkTaskReconciliation: %v", err)
	}

	path := "/admin/api/tasks/" + strconv.FormatInt(created.ID, 10) + "/reconcile"
	response, payload := f.request(t, http.MethodPost, path, map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("reconcile = %d payload=%v", response.StatusCode, payload)
	}
	if payload["outcome"] != "succeeded" {
		t.Fatalf("payload = %v", payload)
	}

	retryPath := "/admin/api/tasks/" + strconv.FormatInt(created.ID, 10) + "/retry"
	response, _ = f.request(t, http.MethodPost, retryPath, map[string]any{}, cookie, csrf)
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("retry on needs_reconciliation = %d, want 409", response.StatusCode)
	}
}

func TestSiteForceDeleteAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	site, err := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://dead.example.com", Name: "坏站", RouteSecret: "abcdefghij", CredentialRef: "cred",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, _, err := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: site.ID, UserID: f.userID, Action: "post.publish",
		PayloadJSON: `{}`, PayloadHash: "hash", IdempotencyKey: "idem-force-api", MaxAttempts: 3,
	}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	path := "/admin/api/sites/" + strconv.FormatInt(site.ID, 10)
	response, _ = f.request(t, http.MethodDelete, path, nil, cookie, csrf)
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("plain delete = %d, want 409", response.StatusCode)
	}
	response, _ = f.request(t, http.MethodDelete, path+"?force=1", nil, cookie, csrf)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("force delete = %d", response.StatusCode)
	}
	if _, err := f.store.GetSite(context.Background(), site.ID); err == nil {
		t.Fatal("site still exists after force delete")
	}
}

func TestUserAutoConfirmAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	csrf, _ := loginPayload["csrf"].(string)

	path := "/admin/api/users/" + strconv.FormatInt(f.userID, 10)
	_, payload := f.request(t, http.MethodPatch, path, map[string]any{"auto_confirm": true}, cookie, csrf)
	if auto, _ := payload["auto_confirm"].(bool); !auto {
		t.Fatalf("patch payload = %v", payload)
	}

	_, list := f.request(t, http.MethodGet, "/admin/api/users", nil, cookie, "")
	users, _ := list["users"].([]any)
	if len(users) != 1 {
		t.Fatalf("users = %v", list)
	}
	first, _ := users[0].(map[string]any)
	if enabled, _ := first["auto_confirm"].(bool); !enabled {
		t.Fatalf("user auto_confirm = %v", first["auto_confirm"])
	}
}

func TestAdminStaticAssets(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	for _, name := range []string{"react.production.min.js", "react-dom.production.min.js", "lucide.min.js", "admin_app.js"} {
		response, _ := f.request(t, http.MethodGet, "/admin/static/"+name, nil, "", "")
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET /admin/static/%s = %d", name, response.StatusCode)
		}
	}
}

func TestLogsAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	_ = loginPayload

	_, payload := f.request(t, http.MethodGet, "/admin/api/logs", nil, cookie, "")
	logs, _ := payload["logs"].([]any)
	if len(logs) != 1 {
		t.Fatalf("logs = %v", payload)
	}
}

func TestSystemInfoAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, loginPayload := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)
	_ = loginPayload

	site, err := f.store.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://system.example.com", Name: "系统站", RouteSecret: "abcdefghij", CredentialRef: "cred",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	response, payload := f.request(t, http.MethodGet, "/admin/api/system", nil, cookie, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("system = %d payload=%v", response.StatusCode, payload)
	}
	if payload["relay_version"] != f.version {
		t.Fatalf("relay_version = %v", payload["relay_version"])
	}
	if payload["go_version"] == "" || payload["os_arch"] == "" {
		t.Fatalf("runtime info missing: %v", payload)
	}
	schema, _ := payload["schema"].(map[string]any)
	if schema["applied"] == nil || schema["expected"] == nil {
		t.Fatalf("schema = %v", schema)
	}
	sites, _ := payload["sites"].([]any)
	if len(sites) != 1 {
		t.Fatalf("sites = %v", payload["sites"])
	}
	first, _ := sites[0].(map[string]any)
	if first["id"] == nil || first["name"] != site.Name {
		t.Fatalf("site payload = %v", first)
	}
}

func TestQuoteDiagnosticsAPI(t *testing.T) {
	f := newAdminFixture(t, "test-password-123")
	response, _ := f.request(t, http.MethodPost, "/admin/api/login",
		map[string]any{"username": "站长", "password": "test-password-123"}, "", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", response.StatusCode)
	}
	cookie := sessionCookie(t, response)

	response, payload := f.request(t, http.MethodGet, "/admin/api/diagnostics/quote", nil, cookie, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("diagnostics = %d payload=%v", response.StatusCode, payload)
	}
	if payload["version"] != f.version {
		t.Fatalf("version = %v", payload["version"])
	}
	if _, ok := payload["entries"]; !ok {
		t.Fatalf("entries missing: %v", payload)
	}
	if payload["note"] == "" {
		t.Fatal("note missing")
	}
}
