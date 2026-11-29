package store

import (
	"context"
	"testing"
	"time"
)

func TestEnsureChannelAccountIsIdempotent(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	first, err := st.EnsureChannelAccount(ctx, "ilink", "acct-1")
	if err != nil {
		t.Fatalf("first EnsureChannelAccount() error = %v", err)
	}
	if first.ID <= 0 {
		t.Fatalf("ID = %d, want positive", first.ID)
	}
	if first.Provider != "ilink" || first.ExternalAccountID != "acct-1" {
		t.Fatalf("account = %+v, want provider ilink with external id acct-1", first)
	}
	if first.CredentialRef != "" {
		t.Fatalf("CredentialRef = %q, want empty string", first.CredentialRef)
	}
	if first.Status != ChannelAccountStatusActive {
		t.Fatalf("Status = %q, want %q", first.Status, ChannelAccountStatusActive)
	}
	if first.LastSeenAt == nil {
		t.Fatal("LastSeenAt = nil, want a timestamp on first insert")
	}
	firstSeen := requireTimestamp(t, "last_seen_at", *first.LastSeenAt)
	requireTimestamp(t, "created_at", first.CreatedAt)
	requireTimestamp(t, "updated_at", first.UpdatedAt)

	// 毫秒精度：等待跨毫秒，确保第二次调用的 last_seen_at 必然变化。
	time.Sleep(5 * time.Millisecond)

	second, err := st.EnsureChannelAccount(ctx, "ilink", "acct-1")
	if err != nil {
		t.Fatalf("second EnsureChannelAccount() error = %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("second ID = %d, want %d (upsert must not insert a new row)", second.ID, first.ID)
	}
	if second.CreatedAt != first.CreatedAt {
		t.Fatalf("CreatedAt = %q, want unchanged %q", second.CreatedAt, first.CreatedAt)
	}
	if second.LastSeenAt == nil {
		t.Fatal("LastSeenAt = nil after second call")
	}
	if !requireTimestamp(t, "last_seen_at", *second.LastSeenAt).After(firstSeen) {
		t.Fatalf("last_seen_at = %q, want later than %q", *second.LastSeenAt, *first.LastSeenAt)
	}
	if second.Status != ChannelAccountStatusActive {
		t.Fatalf("Status = %q, want status preserved", second.Status)
	}

	if got := countRows(t, st, `SELECT COUNT(*) FROM channel_accounts`); got != 1 {
		t.Fatalf("channel_accounts rows = %d, want 1", got)
	}

	// 不同 external_account_id 必须是不同账号。
	other, err := st.EnsureChannelAccount(ctx, "ilink", "acct-2")
	if err != nil {
		t.Fatalf("EnsureChannelAccount(acct-2) error = %v", err)
	}
	if other.ID == first.ID {
		t.Fatalf("distinct external accounts share ID %d", first.ID)
	}
}

func TestEnsureChannelAccountKeepsStatus(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	account := mustEnsureChannelAccount(t, st, "ilink", "acct-status")
	if _, err := st.DB().ExecContext(ctx,
		`UPDATE channel_accounts SET status = ? WHERE id = ?`, ChannelAccountStatusRevoked, account.ID); err != nil {
		t.Fatalf("prepare revoked account: %v", err)
	}

	refreshed, err := st.EnsureChannelAccount(ctx, "ilink", "acct-status")
	if err != nil {
		t.Fatalf("EnsureChannelAccount() error = %v", err)
	}
	if refreshed.Status != ChannelAccountStatusRevoked {
		t.Fatalf("Status = %q, want %q preserved (a successful receipt must not revive a revoked account)",
			refreshed.Status, ChannelAccountStatusRevoked)
	}
}

func TestBindPrincipalIsIdempotentAndFindPrincipal(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "Bob")
	account := mustEnsureChannelAccount(t, st, "ilink", "acct-bind")

	// 未命中：返回零值、false、nil，便于调用方按「默认拒绝」处理。
	missing, found, err := st.FindPrincipal(ctx, account.ID, "wx-unknown")
	if err != nil {
		t.Fatalf("FindPrincipal() error = %v", err)
	}
	if found {
		t.Fatal("FindPrincipal() found = true, want false for unknown external user")
	}
	if missing != (Principal{}) {
		t.Fatalf("FindPrincipal() = %+v, want zero Principal", missing)
	}

	first, err := st.BindPrincipal(ctx, account.ID, "wx-1", user.ID)
	if err != nil {
		t.Fatalf("first BindPrincipal() error = %v", err)
	}
	if first.ID <= 0 {
		t.Fatalf("ID = %d, want positive", first.ID)
	}
	if first.UserID != user.ID || first.ChannelAccountID != account.ID || first.ExternalUserID != "wx-1" {
		t.Fatalf("principal = %+v, want user %d account %d external wx-1", first, user.ID, account.ID)
	}
	if first.Status != PrincipalStatusActive {
		t.Fatalf("Status = %q, want %q", first.Status, PrincipalStatusActive)
	}
	if first.BoundAt == "" {
		t.Fatal("BoundAt = empty, want binding timestamp")
	}
	firstBound := requireTimestamp(t, "bound_at", first.BoundAt)
	if first.RevokedAt != nil {
		t.Fatalf("RevokedAt = %v, want nil", *first.RevokedAt)
	}
	requireTimestamp(t, "created_at", first.CreatedAt)
	requireTimestamp(t, "updated_at", first.UpdatedAt)

	// 重复绑定（同账号、同外部身份）必须幂等：同一行、bound_at 刷新、revoked_at 保持 NULL。
	if _, err := st.DB().ExecContext(ctx,
		`UPDATE principals SET status = ?, revoked_at = ? WHERE id = ?`,
		PrincipalStatusRevoked, nowTimestamp(), first.ID); err != nil {
		t.Fatalf("prepare revoked principal: %v", err)
	}
	time.Sleep(5 * time.Millisecond)

	second, err := st.BindPrincipal(ctx, account.ID, "wx-1", user.ID)
	if err != nil {
		t.Fatalf("second BindPrincipal() error = %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("second ID = %d, want %d (rebind must update the same row)", second.ID, first.ID)
	}
	if second.Status != PrincipalStatusActive {
		t.Fatalf("Status = %q, want %q", second.Status, PrincipalStatusActive)
	}
	if second.RevokedAt != nil {
		t.Fatalf("RevokedAt = %v, want nil after rebind", *second.RevokedAt)
	}
	if !requireTimestamp(t, "bound_at", second.BoundAt).After(firstBound) {
		t.Fatalf("bound_at = %q, want refreshed after %q", second.BoundAt, first.BoundAt)
	}

	if got := countRows(t, st, `SELECT COUNT(*) FROM principals`); got != 1 {
		t.Fatalf("principals rows = %d, want 1", got)
	}

	// 绑定不存在的用户必须报错，且不得写入绑定行。
	if _, err := st.BindPrincipal(ctx, account.ID, "wx-missing", 999999); err == nil {
		t.Fatal("BindPrincipal() error = nil, want error for unknown user")
	}
	if _, found, err := st.FindPrincipal(ctx, account.ID, "wx-missing"); err != nil || found {
		t.Fatalf("FindPrincipal(wx-missing) = (found=%v, err=%v), want no row", found, err)
	}
}
