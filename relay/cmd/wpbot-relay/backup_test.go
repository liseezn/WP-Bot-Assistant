package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testEncryptionKey 是 docs 与测试共用的占位密钥：bytes(0..31) 的 base64(std)。
const testEncryptionKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

// setTestEnv 设置最小可用配置，返回临时数据库路径。
func setTestEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "wpbot.db")
	t.Setenv("APP_ENV", "dev")
	t.Setenv("DATABASE_PATH", databasePath)
	t.Setenv("ENCRYPTION_KEY", testEncryptionKey)
	return databasePath
}

func TestRunBackupCreatesSnapshot(t *testing.T) {
	setTestEnv(t)

	var stdout, stderr bytes.Buffer
	if code := runMigrate([]string{"up"}, &stdout, &stderr); code != 0 {
		t.Fatalf("migrate up code = %d, stderr = %s", code, stderr.String())
	}

	target := filepath.Join(t.TempDir(), "snapshot.db")
	stdout.Reset()
	stderr.Reset()
	if code := runBackup([]string{"--to", target}, &stdout, &stderr); code != 0 {
		t.Fatalf("backup code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "backup="+target) {
		t.Fatalf("stdout = %q", stdout.String())
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v, want 0600", info.Mode().Perm())
	}

	// 覆盖已有备份必须失败，且不破坏原文件。
	stdout.Reset()
	stderr.Reset()
	if code := runBackup([]string{"--to", target}, &stdout, &stderr); code != exitFailure {
		t.Fatalf("backup over existing target code = %d, want %d", code, exitFailure)
	}
	if !strings.Contains(stderr.String(), "db.backup_failed") {
		t.Fatalf("stderr = %q", stderr.String())
	}

	// 缺少 --to 是用法错误。
	if code := runBackup(nil, &stdout, &stderr); code != exitUsage {
		t.Fatalf("backup without --to code = %d, want %d", code, exitUsage)
	}
}

func TestRunHealthcheck(t *testing.T) {
	setTestEnv(t)

	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("path = %q, want /healthz", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()
	t.Setenv("HTTP_LISTEN_ADDR", ok.Listener.Addr().String())

	var stdout, stderr bytes.Buffer
	if code := runHealthcheck(nil, &stdout, &stderr); code != 0 {
		t.Fatalf("healthcheck code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ok") {
		t.Fatalf("stdout = %q", stdout.String())
	}

	unhealthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unhealthy.Close()
	t.Setenv("HTTP_LISTEN_ADDR", unhealthy.Listener.Addr().String())

	stdout.Reset()
	stderr.Reset()
	if code := runHealthcheck(nil, &stdout, &stderr); code != exitFailure {
		t.Fatalf("unhealthy code = %d, want %d", code, exitFailure)
	}
	if !strings.Contains(stderr.String(), "admin.healthcheck_failed") {
		t.Fatalf("stderr = %q", stderr.String())
	}

	if code := runHealthcheck([]string{"extra"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("unexpected argument code = %d, want %d", code, exitUsage)
	}
}
