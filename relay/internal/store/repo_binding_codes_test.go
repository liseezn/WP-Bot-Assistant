package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// openBindingTestStore 打开并迁移一个临时数据库。
func openBindingTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(testConfig(t))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	return st
}

// bindingTestTime 返回相对当前时间的绑定码过期时间。
func bindingTestTime(t *testing.T, offset time.Duration) string {
	t.Helper()
	return time.Now().UTC().Add(offset).Format(timestampLayout)
}

func TestBindingCodeLifecycle(t *testing.T) {
	st := openBindingTestStore(t)
	ctx := context.Background()

	user, err := st.CreateUser(ctx, "绑定测试用户")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	account, err := st.EnsureChannelAccount(ctx, "ilink", "default")
	if err != nil {
		t.Fatalf("EnsureChannelAccount() error = %v", err)
	}

	code, err := st.CreateBindingCode(ctx, CreateBindingCodeInput{
		UserID:    user.ID,
		CodeHash:  "hash-one",
		ExpiresAt: bindingTestTime(t, 10*time.Minute),
	})
	if err != nil {
		t.Fatalf("CreateBindingCode() error = %v", err)
	}
	if code.Status != BindingCodeStatusPending {
		t.Fatalf("status = %q", code.Status)
	}

	boundUser, principal, err := st.ConsumeBindingCode(
		ctx, "hash-one", account.ID, "wx_new_1", nowTimestamp())
	if err != nil {
		t.Fatalf("ConsumeBindingCode() error = %v", err)
	}
	if boundUser.ID != user.ID || boundUser.DisplayName != "绑定测试用户" {
		t.Fatalf("bound user = %+v", boundUser)
	}
	if principal.UserID != user.ID || principal.Status != PrincipalStatusActive {
		t.Fatalf("principal = %+v", principal)
	}

	// 一码一用：再次消费返回 ErrBindingCodeConsumed。
	if _, _, err := st.ConsumeBindingCode(ctx, "hash-one", account.ID, "wx_new_2", nowTimestamp()); !errors.Is(err, ErrBindingCodeConsumed) {
		t.Fatalf("second consume error = %v, want ErrBindingCodeConsumed", err)
	}

	// 未知哈希与畸形输入都按 not found 处理。
	if _, _, err := st.ConsumeBindingCode(ctx, "hash-unknown", account.ID, "wx_new_3", nowTimestamp()); !errors.Is(err, ErrBindingCodeNotFound) {
		t.Fatalf("unknown code error = %v", err)
	}
}

func TestBindingCodeRegenerateRevokesPrevious(t *testing.T) {
	st := openBindingTestStore(t)
	ctx := context.Background()

	user, err := st.CreateUser(ctx, "重新生成用户")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	account, _ := st.EnsureChannelAccount(ctx, "ilink", "default")

	if _, err := st.CreateBindingCode(ctx, CreateBindingCodeInput{
		UserID: user.ID, CodeHash: "hash-old", ExpiresAt: bindingTestTime(t, 10*time.Minute),
	}); err != nil {
		t.Fatalf("CreateBindingCode(old) error = %v", err)
	}
	if _, err := st.CreateBindingCode(ctx, CreateBindingCodeInput{
		UserID: user.ID, CodeHash: "hash-new", ExpiresAt: bindingTestTime(t, 10*time.Minute),
	}); err != nil {
		t.Fatalf("CreateBindingCode(new) error = %v", err)
	}

	if _, _, err := st.ConsumeBindingCode(ctx, "hash-old", account.ID, "wx_old", nowTimestamp()); !errors.Is(err, ErrBindingCodeRevoked) {
		t.Fatalf("old code error = %v, want ErrBindingCodeRevoked", err)
	}
	if _, _, err := st.ConsumeBindingCode(ctx, "hash-new", account.ID, "wx_new", nowTimestamp()); err != nil {
		t.Fatalf("new code error = %v", err)
	}
}

func TestBindingCodeExpired(t *testing.T) {
	st := openBindingTestStore(t)
	ctx := context.Background()

	user, _ := st.CreateUser(ctx, "过期用户")
	account, _ := st.EnsureChannelAccount(ctx, "ilink", "default")

	if _, err := st.CreateBindingCode(ctx, CreateBindingCodeInput{
		UserID: user.ID, CodeHash: "hash-expired", ExpiresAt: bindingTestTime(t, -time.Minute),
	}); err != nil {
		t.Fatalf("CreateBindingCode() error = %v", err)
	}
	if _, _, err := st.ConsumeBindingCode(ctx, "hash-expired", account.ID, "wx_expired", nowTimestamp()); !errors.Is(err, ErrBindingCodeExpired) {
		t.Fatalf("error = %v, want ErrBindingCodeExpired", err)
	}

	var status string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT status FROM binding_codes WHERE code_hash = ?`, "hash-expired").Scan(&status); err != nil {
		t.Fatalf("query status: %v", err)
	}
	if status != BindingCodeStatusExpired {
		t.Fatalf("status = %q, want expired", status)
	}
}

func TestBindingCodeRejectsRebindToOtherUser(t *testing.T) {
	st := openBindingTestStore(t)
	ctx := context.Background()

	first, _ := st.CreateUser(ctx, "用户甲")
	second, _ := st.CreateUser(ctx, "用户乙")
	account, _ := st.EnsureChannelAccount(ctx, "ilink", "default")

	if _, err := st.CreateBindingCode(ctx, CreateBindingCodeInput{
		UserID: first.ID, CodeHash: "hash-first", ExpiresAt: bindingTestTime(t, 10*time.Minute),
	}); err != nil {
		t.Fatalf("CreateBindingCode(first) error = %v", err)
	}
	if _, _, err := st.ConsumeBindingCode(ctx, "hash-first", account.ID, "wx_shared", nowTimestamp()); err != nil {
		t.Fatalf("ConsumeBindingCode(first) error = %v", err)
	}

	if _, err := st.CreateBindingCode(ctx, CreateBindingCodeInput{
		UserID: second.ID, CodeHash: "hash-second", ExpiresAt: bindingTestTime(t, 10*time.Minute),
	}); err != nil {
		t.Fatalf("CreateBindingCode(second) error = %v", err)
	}
	if _, _, err := st.ConsumeBindingCode(ctx, "hash-second", account.ID, "wx_shared", nowTimestamp()); !errors.Is(err, ErrPrincipalAlreadyBound) {
		t.Fatalf("rebind error = %v, want ErrPrincipalAlreadyBound", err)
	}

	// 失败不改绑：身份仍然属于用户甲。
	principal, found, err := st.FindPrincipal(ctx, account.ID, "wx_shared")
	if err != nil || !found || principal.UserID != first.ID {
		t.Fatalf("principal = %+v, found=%t, err=%v", principal, found, err)
	}
}

func TestRevokePrincipal(t *testing.T) {
	st := openBindingTestStore(t)
	ctx := context.Background()

	user, _ := st.CreateUser(ctx, "解绑用户")
	account, _ := st.EnsureChannelAccount(ctx, "ilink", "default")
	if _, err := st.BindPrincipal(ctx, account.ID, "wx_revoke", user.ID); err != nil {
		t.Fatalf("BindPrincipal() error = %v", err)
	}

	principal, changed, err := st.RevokePrincipal(ctx, account.ID, "wx_revoke")
	if err != nil || !changed {
		t.Fatalf("RevokePrincipal() = (%+v, %t, %v)", principal, changed, err)
	}
	if principal.Status != PrincipalStatusRevoked || principal.RevokedAt == nil {
		t.Fatalf("principal = %+v", principal)
	}

	// 幂等：再次撤销返回 changed=false。
	if _, changed, err := st.RevokePrincipal(ctx, account.ID, "wx_revoke"); err != nil || changed {
		t.Fatalf("second revoke changed=%t err=%v", changed, err)
	}

	if _, _, err := st.RevokePrincipal(ctx, account.ID, "wx_missing"); !errors.Is(err, ErrPrincipalNotFound) {
		t.Fatalf("missing principal error = %v", err)
	}
}
