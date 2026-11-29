package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/adminauth"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

type adminFixture struct {
	store  *store.Store
	auth   *adminauth.Service
	server *httptest.Server
	userID int64
}

func newAdminFixture(t *testing.T, password string) *adminFixture {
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
	user, err := st.CreateUser(context.Background(), "站长")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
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
	handler, err := New(Options{Store: st, Auth: auth,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("admin.New() error = %v", err)
	}
	server := httptest.NewServer(handler.Handler())
	t.Cleanup(server.Close)
	return &adminFixture{store: st, auth: auth, server: server, userID: user.ID}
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
