package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

func TestRunAdminSetPassword(t *testing.T) {
	setTestEnv(t)
	var stdout, stderr bytes.Buffer
	if code := runMigrate([]string{"up"}, &stdout, &stderr); code != 0 {
		t.Fatalf("migrate up code = %d, stderr = %s", code, stderr.String())
	}
	stdout.Reset()
	if code := runUser([]string{"add", "--name", "管理员"}, &stdout, &stderr); code != 0 {
		t.Fatalf("user add code = %d, stderr = %s", code, stderr.String())
	}

	passwordFile := filepath.Join(t.TempDir(), "admin.pass")
	if err := os.WriteFile(passwordFile, []byte("test-password-123\n"), 0o600); err != nil {
		t.Fatalf("write password: %v", err)
	}

	stdout.Reset()
	if code := runAdmin([]string{"set-password", "--user-id", "1", "--password-file", passwordFile},
		&stdout, &stderr); code != 0 {
		t.Fatalf("admin set-password code = %d, stderr = %s", code, stderr.String())
	}
	if !bytes.Contains(stdout.Bytes(), []byte("password=updated")) {
		t.Fatalf("stdout = %q", stdout.String())
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		t.Fatalf("config.Load() error = %v", err)
	}
	st, err := store.Open(*cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	defer func() { _ = st.Close() }()
	cred, err := st.GetAdminCredentialByUserID(context.Background(), 1)
	if err != nil {
		t.Fatalf("admin credential missing: %v", err)
	}
	if cred.Iterations < 1000 || cred.PasswordHash == "" || cred.Salt == "" {
		t.Fatalf("credential = %+v", cred)
	}

	weak := filepath.Join(t.TempDir(), "weak.pass")
	if err := os.WriteFile(weak, []byte("short\n"), 0o600); err != nil {
		t.Fatalf("write weak: %v", err)
	}
	if code := runAdmin([]string{"set-password", "--user-id", "1", "--password-file", weak},
		&stdout, &stderr); code != exitFailure {
		t.Fatalf("weak password code = %d, want %d", code, exitFailure)
	}
	if code := runAdmin([]string{"set-password"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("missing user id code = %d, want %d", code, exitUsage)
	}
}

func TestRunSiteGrantAndMembers(t *testing.T) {
	setTestEnv(t)
	var stdout, stderr bytes.Buffer
	if code := runMigrate([]string{"up"}, &stdout, &stderr); code != 0 {
		t.Fatalf("migrate up code = %d, stderr = %s", code, stderr.String())
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	st, err := store.Open(*cfg)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	user, err := st.CreateUser(context.Background(), "授权用户")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := st.CreateSite(context.Background(), store.CreateSiteInput{
		URL: "https://blog.example.com", Name: "博客", RouteSecret: "abcdefghij", CredentialRef: "cred",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	_ = st.Close()

	stdout.Reset()
	if code := runSite([]string{"grant", "--site-id", "1", "--user-id", "1", "--role", "owner"},
		&stdout, &stderr); code != 0 {
		t.Fatalf("site grant code = %d, stderr = %s", code, stderr.String())
	}
	stdout.Reset()
	if code := runSite([]string{"members", "--site-id", "1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("site members code = %d, stderr = %s", code, stderr.String())
	}
	if !bytes.Contains(stdout.Bytes(), []byte("role=owner")) {
		t.Fatalf("members stdout = %q", stdout.String())
	}
	_ = user
	_ = site
}
