package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// runUp 是容器入口：首次生成加密密钥文件、应用迁移，然后启动服务。
//
// 目标是让镜像「一条命令可启动」：compose 只设置 ENCRYPTION_KEY_FILE 路径，
// 首次启动自动生成 32 字节密钥（0600），不需要用户预先跑 CLI。
func runUp(args []string, stdout, stderr io.Writer) int {
	if code, ok := parseNoArgs("up", args, stderr); !ok {
		return code
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		bootLogger(stderr).Error("config validation failed",
			"service", "boot", "error_code", codeConfigInvalid, "details", configDetails(err))
		return exitFailure
	}
	logger := newLogger(stderr, cfg)

	if err := ensureEncryptionKeyFile(cfg, logger); err != nil {
		logger.Error("initialize encryption key failed",
			"event", eventStartFailed, "error_code", codeConfigInvalid, "details", err.Error())
		return exitFailure
	}

	// 迁移日志写 stdout（容器日志统一采集），随后交给 serve。
	if code := runMigrate([]string{"up"}, stdout, stderr); code != 0 {
		return code
	}
	return runServe(nil, stdout, stderr)
}

// ensureEncryptionKeyFile 在 ENCRYPTION_KEY_FILE 指向的文件缺失时生成密钥。
//
// 使用 base64(std) 的 32 字节随机值，与 secret.LoadKey 的格式一致；
// 目录 0700、文件 0600，原子写入避免半写文件被当成有效密钥。
func ensureEncryptionKeyFile(cfg *config.Config, logger *slog.Logger) error {
	path := cfg.EncryptionKeyFile
	if path == "" {
		return nil
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat encryption key file: %w", err)
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate encryption key: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create key directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".encryption-key-*")
	if err != nil {
		return fmt.Errorf("create key file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod key file: %w", err)
	}
	if _, err := tmp.WriteString(encoded + "\n"); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write key file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close key file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("install key file: %w", err)
	}
	logger.Info("encryption key generated",
		"event", "db.encryption_key_created",
		"key_file", path,
	)
	return nil
}

// countUsers 返回用户总数（用于判断是否需要首次安装向导）。
func countUsers(st *store.Store) (int, error) {
	var count int
	err := st.DB().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}

// listenPortOf 从监听地址提取端口，用于日志里的 setup URL。
func listenPortOf(addr string) string {
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			return addr[i:]
		}
	}
	return addr
}
