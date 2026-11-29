package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// runBackup 生成数据库一致性快照（docs/deployment.md「备份与恢复」）。
//
// 目标必须是绝对路径且不存在：覆盖旧备份会让“最近一次可用备份”变得不可判断。
func runBackup(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("backup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	target := flags.String("to", "", "备份文件绝对路径（必须不存在）")
	if err := flags.Parse(args); err != nil || *target == "" {
		fmt.Fprint(stderr, "wpbot-relay: usage: backup --to <绝对路径>\n")
		return exitUsage
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		bootLogger(stderr).Error("config validation failed",
			"service", "boot", "error_code", codeConfigInvalid, "details", configDetails(err))
		return exitFailure
	}
	logger := newLogger(stderr, cfg)

	st, err := store.Open(*cfg)
	if err != nil {
		logger.Error("open database failed",
			"event", eventBackupFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	defer func() { _ = st.Close() }()

	size, err := st.BackupTo(context.Background(), *target)
	if err != nil {
		logger.Error("database backup failed",
			"event", eventBackupFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	logger.Info("database backup created",
		"event", eventBackupCreated, "backup_path", *target, "size_bytes", size)
	fmt.Fprintf(stdout, "backup=%s size_bytes=%d\n", *target, size)
	return 0
}

// runHealthcheck 请求本机 /healthz，用于容器 HEALTHCHECK（运行镜像不包含 curl）。
func runHealthcheck(args []string, stdout, stderr io.Writer) int {
	if code, ok := parseNoArgs("healthcheck", args, stderr); !ok {
		return code
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		bootLogger(stderr).Error("config validation failed",
			"service", "boot", "error_code", codeConfigInvalid, "details", configDetails(err))
		return exitFailure
	}
	logger := newLogger(stderr, cfg)

	host, port, err := net.SplitHostPort(cfg.HTTPListenAddr)
	if err != nil {
		logger.Error("invalid listen address",
			"event", eventHealthcheckFail, "error_code", codeConfigInvalid)
		return exitFailure
	}
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}

	url := "http://" + net.JoinHostPort(host, port) + "/healthz"
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		logger.Warn("health check request failed",
			"event", eventHealthcheckFail, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		logger.Warn("health check returned non-200",
			"event", eventHealthcheckFail, "status_code", resp.StatusCode)
		return exitFailure
	}

	logger.Info("health check ok", "event", eventHealthcheckOK, "url", url)
	fmt.Fprintln(stdout, "ok")
	return 0
}
