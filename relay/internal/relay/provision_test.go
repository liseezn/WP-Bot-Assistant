package relay

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// newProvisionFixture 准备一个已迁移的库、用户与加密器。
func newProvisionFixture(t *testing.T) (*store.Store, *secret.Cipher, store.User) {
	t.Helper()
	cfg := testConfig(t)
	st := openTestStore(t, cfg)
	cipher, err := secret.New(testKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}
	user, err := st.CreateUser(context.Background(), "安装测试用户")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	return st, cipher, user
}

func TestRegisterSiteSuccess(t *testing.T) {
	st, cipher, user := newProvisionFixture(t)
	fake := &fakeWP{
		health: wpclient.Health{OK: true, PluginVersion: "0.4.0"},
		site: wpclient.Site{
			Name: "示例站点", URL: "https://example.com", PluginVersion: "0.4.0",
			APIVersion: "wpbot/v1", Timezone: "Asia/Shanghai",
		},
	}
	cfg := testConfig(t)
	site, err := RegisterSite(context.Background(), st, cipher, cfg, discardLogger(),
		func(baseURL, username, appPassword, routeSecret string) (WPClient, error) {
			if strings.TrimRight(baseURL, "/") != "https://example.com" ||
				username != "wpbot" || appPassword != "app-pass" {
				t.Fatalf("factory = %q %q %q", baseURL, username, appPassword)
			}
			return fake, nil
		},
		RegisterSiteInput{
			BaseURL: "https://example.com", Name: "示例站点", Username: "wpbot",
			AppPassword: "app-pass", UserID: user.ID, Role: store.RoleOwner, Source: "setup",
		})
	if err != nil {
		t.Fatalf("RegisterSite() error = %v", err)
	}
	if site.ID <= 0 || strings.TrimRight(site.URL, "/") != "https://example.com" || site.Status != store.SiteStatusActive {
		t.Fatalf("site = %+v", site)
	}

	sites, err := st.ListSitesForUser(context.Background(), user.ID)
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites = %+v, %v", sites, err)
	}
	username, password, err := openCredential(cipher, site)
	if err != nil || username != "wpbot" || password != "app-pass" {
		t.Fatalf("credential = %q/%q, %v", username, password, err)
	}
	if countAudit(t, st, "site.registered", store.AuditResultSuccess) != 1 {
		t.Fatal("expected site.registered audit event")
	}
}

func TestRegisterSiteRejectsUnreachable(t *testing.T) {
	st, cipher, user := newProvisionFixture(t)
	fake := &fakeWP{healthErr: &wpclient.Error{Code: "SITE_UNREACHABLE", Message: "down"}}
	_, err := RegisterSite(context.Background(), st, cipher, testConfig(t), discardLogger(),
		func(string, string, string, string) (WPClient, error) { return fake, nil },
		RegisterSiteInput{
			BaseURL: "https://example.com", Name: "示例站点", Username: "wpbot",
			AppPassword: "app-pass", UserID: user.ID, Role: store.RoleOwner,
		})
	if err == nil {
		t.Fatal("RegisterSite() error = nil")
	}
	var provision *ProvisionError
	if !errors.As(err, &provision) || provision.Code != "SITE_UNREACHABLE" {
		t.Fatalf("error = %v, want SITE_UNREACHABLE", err)
	}
	if len(mustListSites(t, st, user.ID)) != 0 {
		t.Fatal("unreachable site must not be stored")
	}
}

func TestRegisterSiteValidation(t *testing.T) {
	st, cipher, user := newProvisionFixture(t)
	fake := &fakeWP{health: wpclient.Health{OK: true}}

	tests := []struct {
		name string
		in   RegisterSiteInput
		code string
	}{
		{
			name: "bad role",
			in: RegisterSiteInput{BaseURL: "https://example.com", Name: "x", Username: "u",
				AppPassword: "p", UserID: user.ID, Role: "superuser"},
			code: "INPUT_INVALID_TYPE",
		},
		{
			name: "missing password",
			in: RegisterSiteInput{BaseURL: "https://example.com", Name: "x", Username: "u",
				UserID: user.ID, Role: store.RoleOwner},
			code: "INPUT_MISSING_FIELD",
		},
		{
			name: "plain http",
			in: RegisterSiteInput{BaseURL: "http://example.com", Name: "x", Username: "u",
				AppPassword: "p", UserID: user.ID, Role: store.RoleOwner},
			code: "SITE_SSRF_BLOCKED",
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := RegisterSite(context.Background(), st, cipher, testConfig(t), discardLogger(),
				func(string, string, string, string) (WPClient, error) { return fake, nil }, testCase.in)
			var provision *ProvisionError
			if !errors.As(err, &provision) || provision.Code != testCase.code {
				t.Fatalf("error = %v, want %s", err, testCase.code)
			}
		})
	}
}

func mustListSites(t *testing.T, st *store.Store, userID int64) []store.Site {
	t.Helper()
	sites, err := st.ListSitesForUser(context.Background(), userID)
	if err != nil {
		t.Fatalf("ListSitesForUser() error = %v", err)
	}
	return sites
}
