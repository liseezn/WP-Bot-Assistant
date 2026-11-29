package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/bindingcode"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

func TestRunBindCodeAndUnbind(t *testing.T) {
	setTestEnv(t)

	var stdout, stderr bytes.Buffer
	if code := runMigrate([]string{"up"}, &stdout, &stderr); code != 0 {
		t.Fatalf("migrate up code = %d, stderr = %s", code, stderr.String())
	}
	stdout.Reset()
	if code := runUser([]string{"add", "--name", "绑定测试用户"}, &stdout, &stderr); code != 0 {
		t.Fatalf("user add code = %d, stderr = %s", code, stderr.String())
	}

	// 生成绑定码：stdout 只出现一次明文码。
	stdout.Reset()
	stderr.Reset()
	if code := runBind([]string{"code", "--user-id", "1", "--ttl", "300"}, &stdout, &stderr); code != 0 {
		t.Fatalf("bind code code = %d, stderr = %s", code, stderr.String())
	}
	output := strings.TrimSpace(stdout.String())
	if !strings.Contains(output, "binding_code=") || !strings.Contains(output, "expires_at=") {
		t.Fatalf("stdout = %q", output)
	}
	if strings.Contains(stderr.String(), "binding_code=") {
		t.Fatalf("plaintext code leaked into logs: %s", stderr.String())
	}
	raw := output[strings.Index(output, "binding_code=")+len("binding_code="):]
	raw = strings.Fields(raw)[0]

	// 库里只有哈希，没有明文。
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		t.Fatalf("config.Load() error = %v", err)
	}
	st, err := store.Open(*cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	defer func() { _ = st.Close() }()

	var (
		status string
		userID int64
	)
	if err := st.DB().QueryRowContext(context.Background(),
		`SELECT status, user_id FROM binding_codes WHERE code_hash = ?`,
		bindingcode.Hash(raw)).Scan(&status, &userID); err != nil {
		t.Fatalf("query binding code: %v", err)
	}
	if status != store.BindingCodeStatusPending || userID != 1 {
		t.Fatalf("binding code status=%q user=%d", status, userID)
	}
	var plaintextRows int
	if err := st.DB().QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM binding_codes WHERE code_hash = ?`, strings.ToUpper(strings.ReplaceAll(raw, "-", ""))).Scan(&plaintextRows); err != nil {
		t.Fatalf("query plaintext: %v", err)
	}
	if plaintextRows != 0 {
		t.Fatal("binding code must be stored as a hash only")
	}

	// 非法参数。
	if code := runBind([]string{"code", "--user-id", "1", "--ttl", "10"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("bad ttl code = %d, want %d", code, exitUsage)
	}
	if code := runBind([]string{"code"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("missing user code = %d, want %d", code, exitUsage)
	}

	// 直接绑定后再解绑。
	stdout.Reset()
	if code := runBind([]string{"--external-user-id", "wx_cli", "--user-id", "1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("bind code = %d, stderr = %s", code, stderr.String())
	}
	stdout.Reset()
	if code := runUnbind([]string{"--external-user-id", "wx_cli"}, &stdout, &stderr); code != 0 {
		t.Fatalf("unbind code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "changed=true") {
		t.Fatalf("unbind stdout = %q", stdout.String())
	}
	account, err := st.EnsureChannelAccount(context.Background(), "ilink", "default")
	if err != nil {
		t.Fatalf("EnsureChannelAccount() error = %v", err)
	}
	principal, found, err := st.FindPrincipal(context.Background(), account.ID, "wx_cli")
	if err != nil || !found {
		t.Fatalf("FindPrincipal() found=%t err=%v", found, err)
	}
	if principal.Status != store.PrincipalStatusRevoked {
		t.Fatalf("principal status = %q, want revoked", principal.Status)
	}
}
