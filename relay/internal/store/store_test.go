package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
)

func testConfig(t *testing.T, mutate ...func(*config.Config)) config.Config {
	t.Helper()
	cfg := config.Config{
		AppEnv:          config.EnvTest,
		LogLevel:        config.LogLevelInfo,
		LogFormat:       config.LogFormatJSON,
		HTTPListenAddr:  "127.0.0.1:0",
		DatabasePath:    filepath.Join(t.TempDir(), "wpbot.db"),
		DBBusyTimeoutMS: 5000,
	}
	for _, fn := range mutate {
		fn(&cfg)
	}
	return cfg
}

func openTestStore(t *testing.T, mutate ...func(*config.Config)) *Store {
	t.Helper()
	st, err := Open(testConfig(t, mutate...))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestOpenCreatesDirectoryAndPragmas(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "nested", "data", "wpbot.db")
	st, err := Open(config.Config{DatabasePath: dbPath, DBBusyTimeoutMS: 4321})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if st.Path() != dbPath {
		t.Fatalf("Path() = %q, want %q", st.Path(), dbPath)
	}

	dirInfo, err := os.Stat(filepath.Dir(dbPath))
	if err != nil {
		t.Fatalf("stat database directory: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("database directory permission = %o, want 0700", perm)
	}

	fileInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat database file: %v", err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("database file permission = %o, want 0600", perm)
	}

	ctx := context.Background()
	var foreignKeys int
	if err := st.DB().QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d, want 1", foreignKeys)
	}

	var busyTimeout int
	if err := st.DB().QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("PRAGMA busy_timeout: %v", err)
	}
	if busyTimeout != 4321 {
		t.Fatalf("PRAGMA busy_timeout = %d, want 4321", busyTimeout)
	}

	var journalMode string
	if err := st.DB().QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if journalMode != "delete" {
		t.Fatalf("PRAGMA journal_mode = %q, want delete when DB_WAL_ENABLED is false", journalMode)
	}

	if err := st.Ping(ctx); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}
	if err := st.CheckWritable(ctx); err != nil {
		t.Fatalf("CheckWritable() error = %v", err)
	}
}

func TestOpenWithWAL(t *testing.T) {
	st := openTestStore(t, func(cfg *config.Config) { cfg.DBWALEnabled = true })

	var journalMode string
	if err := st.DB().QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("PRAGMA journal_mode = %q, want wal", journalMode)
	}
}

func TestOpenRequiresDatabasePath(t *testing.T) {
	if _, err := Open(config.Config{DBBusyTimeoutMS: 5000}); err == nil {
		t.Fatal("Open() error = nil, want error for empty DATABASE_PATH")
	}
}

func TestOpenRequiresPositiveBusyTimeout(t *testing.T) {
	cfg := testConfig(t)
	cfg.DBBusyTimeoutMS = 0
	if _, err := Open(cfg); err == nil {
		t.Fatal("Open() error = nil, want error for non-positive DB_BUSY_TIMEOUT_MS")
	}
}

func TestCheckWritableFailsAfterClose(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if err := st.CheckWritable(ctx); err == nil {
		t.Fatal("CheckWritable() error = nil, want error after Close")
	}
	if err := st.Ping(ctx); err == nil {
		t.Fatal("Ping() error = nil, want error after Close")
	}
	if _, _, err := st.SchemaVersion(ctx); err == nil {
		t.Fatal("SchemaVersion() error = nil, want error after Close")
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	st := openTestStore(t)
	if err := st.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second Close() error = %v, want nil", err)
	}
	var nilStore *Store
	if err := nilStore.Close(); err != nil {
		t.Fatalf("nil Store Close() error = %v, want nil", err)
	}
}

func TestOpenPropagatesDatabaseErrors(t *testing.T) {
	dir := t.TempDir()
	// 数据库路径指向一个已存在的目录时，SQLite 无法把它当文件打开。
	dbPath := filepath.Join(dir, "wpbot.db")
	if err := os.MkdirAll(dbPath, 0o700); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	_, err := Open(config.Config{DatabasePath: dbPath, DBBusyTimeoutMS: 5000})
	if err == nil {
		t.Fatal("Open() error = nil, want error when database path is a directory")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Open() error = %v, unexpected timeout", err)
	}
}
