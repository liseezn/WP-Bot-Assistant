package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// openBackupTestStore 打开一个已迁移的临时数据库。
func openBackupTestStore(t *testing.T) *Store {
	t.Helper()
	cfg := testConfig(t)
	st, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	return st
}

func TestBackupToCreatesConsistentSnapshot(t *testing.T) {
	st := openBackupTestStore(t)
	ctx := context.Background()

	if _, err := st.CreateUser(ctx, "备份测试用户"); err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	target := filepath.Join(t.TempDir(), "wpbot-backup.db")
	size, err := st.BackupTo(ctx, target)
	if err != nil {
		t.Fatalf("BackupTo() error = %v", err)
	}
	if size <= 0 {
		t.Fatalf("backup size = %d", size)
	}

	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v, want 0600", info.Mode().Perm())
	}

	// 快照必须可独立打开并包含已提交数据。
	backup, err := sql.Open("sqlite", target)
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer func() { _ = backup.Close() }()

	var users int
	if err := backup.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		t.Fatalf("query backup: %v", err)
	}
	if users != 1 {
		t.Fatalf("users in backup = %d, want 1", users)
	}
	var schemaVersion int
	if err := backup.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&schemaVersion); err != nil {
		t.Fatalf("query schema version: %v", err)
	}
	status, err := st.MigrateStatus(ctx)
	if err != nil {
		t.Fatalf("MigrateStatus() error = %v", err)
	}
	if expected := len(status.Applied); schemaVersion != expected {
		t.Fatalf("schema version = %d, want %d", schemaVersion, expected)
	}
}

func TestBackupToRejectsInvalidTargets(t *testing.T) {
	st := openBackupTestStore(t)
	ctx := context.Background()

	dir := t.TempDir()

	t.Run("relative path", func(t *testing.T) {
		if _, err := st.BackupTo(ctx, "relative.db"); err == nil {
			t.Fatal("BackupTo() error = nil, want error for relative path")
		}
	})

	t.Run("existing target", func(t *testing.T) {
		target := filepath.Join(dir, "existing.db")
		if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
			t.Fatalf("write target: %v", err)
		}
		if _, err := st.BackupTo(ctx, target); err == nil {
			t.Fatal("BackupTo() error = nil, want error for existing target")
		}
		content, err := os.ReadFile(target)
		if err != nil || string(content) != "keep" {
			t.Fatalf("existing target was modified: %q, %v", content, err)
		}
	})

	t.Run("missing parent", func(t *testing.T) {
		target := filepath.Join(dir, "missing", "backup.db")
		if _, err := st.BackupTo(ctx, target); err == nil {
			t.Fatal("BackupTo() error = nil, want error for missing directory")
		}
	})

	t.Run("parent is a file", func(t *testing.T) {
		file := filepath.Join(dir, "not-a-dir")
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}
		if _, err := st.BackupTo(ctx, filepath.Join(file, "backup.db")); err == nil {
			t.Fatal("BackupTo() error = nil, want error when parent is a file")
		}
	})
}
