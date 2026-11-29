package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

type fakeInbound struct {
	calls   int
	lastReq InboundRequest
	reply   InboundResponse
}

func (f *fakeInbound) HandleInbound(_ context.Context, req InboundRequest) InboundResponse {
	f.calls++
	f.lastReq = req
	return f.reply
}

func newDevHandler(t *testing.T, appEnv, listenAddr string, inbound InboundHandler) http.Handler {
	t.Helper()
	cfg := config.Config{
		AppEnv:          appEnv,
		HTTPListenAddr:  listenAddr,
		DatabasePath:    filepath.Join(t.TempDir(), "wpbot.db"),
		DBBusyTimeoutMS: 5000,
	}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewWithInbound(st, cfg, nil, BuildInfo{Version: "test"}, inbound)
}

func postDevMessage(t *testing.T, handler http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/dev/message", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestDevMessageEndpoint(t *testing.T) {
	inbound := &fakeInbound{reply: InboundResponse{
		RequestID: "req_0123456789abcdef0123456789abcdef",
		Segments:  []string{"支持的命令：", "站点 — 查看站点连接与版本"},
	}}
	handler := newDevHandler(t, config.EnvDev, "127.0.0.1:18080", inbound)

	rec := postDevMessage(t, handler, `{"external_user_id":"wx_1","external_message_id":"m1","text":"帮助"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if inbound.calls != 1 {
		t.Fatalf("handler calls = %d, want 1", inbound.calls)
	}
	if inbound.lastReq.ExternalUserID != "wx_1" || inbound.lastReq.ExternalMessageID != "m1" {
		t.Fatalf("inbound request = %+v", inbound.lastReq)
	}
	var resp InboundResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.RequestID != "req_0123456789abcdef0123456789abcdef" || len(resp.Segments) != 2 {
		t.Fatalf("response = %+v", resp)
	}
	if got := rec.Header().Get("X-Request-Id"); got == "" {
		t.Fatal("X-Request-Id header missing")
	}
}

func TestDevEndpointOnlyInDevAndLoopback(t *testing.T) {
	inbound := &fakeInbound{}
	body := `{"external_user_id":"wx_1","external_message_id":"m1","text":"帮助"}`

	cases := []struct {
		name   string
		env    string
		listen string
		want   int
	}{
		{name: "prod", env: config.EnvProd, listen: "127.0.0.1:18080", want: http.StatusNotFound},
		{name: "test env", env: config.EnvTest, listen: "127.0.0.1:18080", want: http.StatusNotFound},
		{name: "public listen", env: config.EnvDev, listen: "0.0.0.0:18080", want: http.StatusNotFound},
		{name: "dev loopback", env: config.EnvDev, listen: "127.0.0.1:18080", want: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := newDevHandler(t, tc.env, tc.listen, inbound)
			rec := postDevMessage(t, handler, body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestDevEndpointRejectsInvalidRequests(t *testing.T) {
	inbound := &fakeInbound{}
	handler := newDevHandler(t, config.EnvDev, "127.0.0.1:18080", inbound)

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "missing fields",
			body:       `{"text":"帮助"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INPUT_MISSING_FIELD",
		},
		{
			name:       "unknown field",
			body:       `{"external_user_id":"wx_1","external_message_id":"m1","text":"帮助","extra":1}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INPUT_INVALID_TYPE",
		},
		{
			name:       "broken json",
			body:       `{"external_user_id":`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INPUT_INVALID_TYPE",
		},
		{
			name:       "text too long",
			body:       `{"external_user_id":"wx_1","external_message_id":"m1","text":"` + strings.Repeat("字", 4001) + `"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INPUT_TOO_LONG",
		},
		{
			name:       "body too large",
			body:       `{"external_user_id":"wx_1","external_message_id":"m1","text":"` + strings.Repeat("a", 70<<10) + `"}`,
			wantStatus: http.StatusRequestEntityTooLarge,
			wantCode:   "INPUT_TOO_LONG",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := postDevMessage(t, handler, tc.body)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode error body: %v", err)
			}
			if body.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q", body.Code, tc.wantCode)
			}
		})
	}
	if inbound.calls != 0 {
		t.Fatalf("inbound handler calls = %d, want 0", inbound.calls)
	}
}

func TestDevEndpointRejectsNonPost(t *testing.T) {
	handler := newDevHandler(t, config.EnvDev, "127.0.0.1:18080", &fakeInbound{})
	req := httptest.NewRequest(http.MethodGet, "/dev/message", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
