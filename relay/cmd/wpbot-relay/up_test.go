package main

import (
	"encoding/base64"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
)

func discardUpLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestEnsureEncryptionKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets", "encryption.key")
	cfg := &config.Config{EncryptionKeyFile: path}

	if err := ensureEncryptionKeyFile(cfg, discardUpLogger()); err != nil {
		t.Fatalf("ensureEncryptionKeyFile() error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(trimSpace(string(data))))
	if err != nil || len(decoded) != 32 {
		t.Fatalf("key decode = %d bytes, %v", len(decoded), err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode = %v, %v", info, err)
	}

	// 已存在时不覆盖。
	first := string(data)
	if err := ensureEncryptionKeyFile(cfg, discardUpLogger()); err != nil {
		t.Fatalf("second ensureEncryptionKeyFile() error = %v", err)
	}
	again, _ := os.ReadFile(path)
	if string(again) != first {
		t.Fatal("existing key file must not be overwritten")
	}

	// 内联密钥时不做任何事。
	if err := ensureEncryptionKeyFile(&config.Config{EncryptionKey: "inline"}, discardUpLogger()); err != nil {
		t.Fatalf("inline key ensureEncryptionKeyFile() error = %v", err)
	}
}

func trimSpace(value string) string {
	for len(value) > 0 && (value[len(value)-1] == '\n' || value[len(value)-1] == '\r' || value[len(value)-1] == ' ') {
		value = value[:len(value)-1]
	}
	return value
}
