package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
)

// openMigratedStore 在临时目录中打开全新数据库并应用全部迁移。
// 每个测试使用独立目录，测试之间不共享状态。
func openMigratedStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(config.Config{
		DatabasePath:    filepath.Join(t.TempDir(), "test.db"),
		DBBusyTimeoutMS: 5000,
	})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	return st
}

// requireTimestamp 校验时间文本符合数据库统一格式（UTC ISO-8601，毫秒 + Z）。
func requireTimestamp(t *testing.T, field, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(timestampLayout, value)
	if err != nil {
		t.Fatalf("%s = %q, want UTC ISO-8601 with millisecond precision: %v", field, value, err)
	}
	return parsed
}

// countRows 执行只含常量的计数查询，用于断言「没有重复行 / 没有落库」。
func countRows(t *testing.T, st *Store, query string, args ...any) int {
	t.Helper()
	var count int
	if err := st.DB().QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return count
}

// mustCreateUser 创建测试用户，失败即终止当前测试。
func mustCreateUser(t *testing.T, st *Store, displayName string) User {
	t.Helper()
	user, err := st.CreateUser(context.Background(), displayName)
	if err != nil {
		t.Fatalf("CreateUser(%q) error = %v", displayName, err)
	}
	return user
}

// mustEnsureChannelAccount 确保测试通道账号存在，失败即终止当前测试。
func mustEnsureChannelAccount(t *testing.T, st *Store, provider, externalAccountID string) ChannelAccount {
	t.Helper()
	account, err := st.EnsureChannelAccount(context.Background(), provider, externalAccountID)
	if err != nil {
		t.Fatalf("EnsureChannelAccount(%q, %q) error = %v", provider, externalAccountID, err)
	}
	return account
}

// ptr 返回 v 的指针，用于填充仓储层的可空字段。
func ptr[T any](v T) *T {
	return &v
}
