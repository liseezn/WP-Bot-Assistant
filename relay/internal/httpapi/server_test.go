package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

const (
	testVersion = "9.9.9-test"
	testCommit  = "abc1234"
)

var generatedRequestIDPattern = regexp.MustCompile(`^req_[0-9a-f]{32}$`)

type testEnv struct {
	store   *store.Store
	cfg     config.Config
	handler http.Handler
}

func newTestEnv(t *testing.T, metricsEnabled bool) *testEnv {
	t.Helper()

	env := map[string]string{
		"APP_ENV":        "test",
		"DATABASE_PATH":  filepath.Join(t.TempDir(), "wpbot.db"),
		"LOG_LEVEL":      "error",
		"ENCRYPTION_KEY": "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
	}
	if metricsEnabled {
		env["METRICS_ENABLED"] = "true"
	}
	cfg, err := config.Load(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("config.Load() error = %v", err)
	}

	st, err := store.Open(*cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("store.MigrateUp() error = %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	handler := New(st, *cfg, logger, BuildInfo{Version: testVersion, Commit: testCommit})
	return &testEnv{store: st, cfg: *cfg, handler: handler}
}

func (e *testEnv) do(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

type readyzBody struct {
	Status    string          `json:"status"`
	Checks    map[string]bool `json:"checks"`
	Version   string          `json:"version"`
	ErrorCode string          `json:"error_code"`
}

func decodeReadyz(t *testing.T, body io.Reader) readyzBody {
	t.Helper()
	var decoded readyzBody
	if err := json.NewDecoder(body).Decode(&decoded); err != nil {
		t.Fatalf("decode /readyz body: %v", err)
	}
	return decoded
}

func TestHealthz(t *testing.T) {
	env := newTestEnv(t, false)
	resp := env.do(t, "/healthz", nil)

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.Code)
	}
	if body := resp.Body.String(); body != "ok" {
		t.Fatalf("body = %q, want %q", body, "ok")
	}
	if got := resp.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", got)
	}
	if id := resp.Header().Get(RequestIDHeader); !generatedRequestIDPattern.MatchString(id) {
		t.Fatalf("X-Request-Id = %q, want generated req_<32 hex>", id)
	}
}

func TestHealthzDoesNotTouchDependencies(t *testing.T) {
	env := newTestEnv(t, false)
	if err := env.store.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	// 存活探针不查数据库：库关闭后仍必须返回 200 ok。
	resp := env.do(t, "/healthz", nil)
	if resp.Code != http.StatusOK || resp.Body.String() != "ok" {
		t.Fatalf("/healthz after store close = %d %q, want 200 ok", resp.Code, resp.Body.String())
	}
}

func TestReadyzReady(t *testing.T) {
	env := newTestEnv(t, false)
	resp := env.do(t, "/readyz", nil)

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", resp.Code, resp.Body.String())
	}
	if got := resp.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	body := decodeReadyz(t, resp.Body)
	if body.Status != "ready" {
		t.Fatalf("status field = %q, want ready", body.Status)
	}
	wantChecks := map[string]bool{"database": true, "migrations": true, "config": true}
	if len(body.Checks) != len(wantChecks) {
		t.Fatalf("checks = %v, want exactly %v", body.Checks, wantChecks)
	}
	for name, want := range wantChecks {
		if got, ok := body.Checks[name]; !ok || got != want {
			t.Fatalf("checks[%q] = %v (present=%v), want %v", name, got, ok, want)
		}
	}
	if body.Version != testVersion+"+"+testCommit {
		t.Fatalf("version = %q, want %q", body.Version, testVersion+"+"+testCommit)
	}
	if body.ErrorCode != "" {
		t.Fatalf("error_code = %q, want empty when ready", body.ErrorCode)
	}
}

func TestReadyzNotReadyWhenDatabaseClosed(t *testing.T) {
	env := newTestEnv(t, false)
	if err := env.store.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}

	resp := env.do(t, "/readyz", nil)
	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.Code)
	}
	body := decodeReadyz(t, resp.Body)
	if body.Status != "not_ready" {
		t.Fatalf("status field = %q, want not_ready", body.Status)
	}
	if body.Checks["database"] {
		t.Fatalf("checks.database = true, want false after close")
	}
	if !body.Checks["config"] {
		t.Fatalf("checks.config = false, want true (config unchanged)")
	}
	if body.ErrorCode == "" {
		t.Fatal("error_code is empty, want a stable code from the error catalogue")
	}
	// 响应体不得回显内部细节（SQL 文本、文件路径、驱动异常）。
	raw := resp.Body.String()
	for _, leak := range []string{"wpbot.db", "sql:", "SQLITE", "/tmp/"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("response body leaks internal detail %q: %s", leak, raw)
		}
	}
}

func TestRequestIDIsEchoedWhenValid(t *testing.T) {
	env := newTestEnv(t, false)
	const inbound = "req_01J8Z3K4M5N6P7Q8R9S0T1U2V3"
	resp := env.do(t, "/healthz", map[string]string{InboundRequestIDHeader: inbound})
	if got := resp.Header().Get(RequestIDHeader); got != inbound {
		t.Fatalf("X-Request-Id = %q, want echoed %q", got, inbound)
	}
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.Code)
	}
}

func TestRequestIDIsGeneratedWhenMissing(t *testing.T) {
	env := newTestEnv(t, false)
	first := env.do(t, "/healthz", nil).Header().Get(RequestIDHeader)
	second := env.do(t, "/healthz", nil).Header().Get(RequestIDHeader)

	if !generatedRequestIDPattern.MatchString(first) {
		t.Fatalf("X-Request-Id = %q, want req_<32 hex>", first)
	}
	if first == second {
		t.Fatalf("generated request IDs are identical (%q), want unique values", first)
	}
}

func TestRequestIDIsReplacedWhenInvalid(t *testing.T) {
	env := newTestEnv(t, true)
	longID := strings.Repeat("a", 65)
	for _, inbound := range []string{"bad id", "bad/id", "bad#id", longID, strings.Repeat("a", 64) + "!"} {
		resp := env.do(t, "/healthz", map[string]string{InboundRequestIDHeader: inbound})
		got := resp.Header().Get(RequestIDHeader)
		if got == inbound {
			t.Fatalf("invalid inbound ID %q was echoed back, want a new ID", inbound)
		}
		if !generatedRequestIDPattern.MatchString(got) {
			t.Fatalf("X-Request-Id = %q, want req_<32 hex>", got)
		}
	}
}

func TestUnknownPathStillCarriesRequestID(t *testing.T) {
	env := newTestEnv(t, false)
	resp := env.do(t, "/no-such-endpoint", nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.Code)
	}
	if id := resp.Header().Get(RequestIDHeader); !generatedRequestIDPattern.MatchString(id) {
		t.Fatalf("X-Request-Id = %q, want generated ID on 404", id)
	}
}

func TestMetricsEnabled(t *testing.T) {
	env := newTestEnv(t, true)
	resp := env.do(t, "/metrics", nil)

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.Code)
	}
	if got := resp.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", got)
	}
	body := resp.Body.String()
	for _, want := range []string{
		"wpbot_up 1",
		"wpbot_ready 1",
		`wpbot_build_info{version="` + testVersion + "+" + testCommit + `"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics body missing %q:\n%s", want, body)
		}
	}
}

func TestMetricsReadyTracksReadiness(t *testing.T) {
	env := newTestEnv(t, true)
	// 就绪状态来自最近一次 /readyz：先失败一次，再抓取指标。
	if err := env.store.Close(); err != nil {
		t.Fatalf("store.Close() error = %v", err)
	}
	if resp := env.do(t, "/readyz", nil); resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("/readyz status = %d, want 503", resp.Code)
	}
	resp := env.do(t, "/metrics", nil)
	if !strings.Contains(resp.Body.String(), "wpbot_ready 0") {
		t.Fatalf("/metrics body should report wpbot_ready 0:\n%s", resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), "wpbot_up 1") {
		t.Fatalf("/metrics body should still report wpbot_up 1:\n%s", resp.Body.String())
	}
}

func TestMetricsDisabledReturns404(t *testing.T) {
	env := newTestEnv(t, false)
	resp := env.do(t, "/metrics", nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 when METRICS_ENABLED=false", resp.Code)
	}
	if body := resp.Body.String(); strings.Contains(body, "wpbot_up") {
		t.Fatalf("/metrics body must be empty 404 page, got %q", body)
	}
}
