// Command wpbot-relay 是 WP Bot Assistant 的 Relay 进程入口。
//
// 用法：
//
//	wpbot-relay serve
//	wpbot-relay migrate status
//	wpbot-relay migrate up
//	wpbot-relay version
//
// 本阶段的 main 只做装配与启动：加载配置、打开 SQLite、校验迁移、起 HTTP 服务、
// 处理优雅关闭。业务规则（身份绑定、站点、任务、确认、审计）在后续阶段接入。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/admin"
	"github.com/liseezn/wp-bot-assistant/relay/internal/adminauth"
	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/channel"
	"github.com/liseezn/wp-bot-assistant/relay/internal/channelrt"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/httpapi"
	"github.com/liseezn/wp-bot-assistant/relay/internal/logring"
	"github.com/liseezn/wp-bot-assistant/relay/internal/pairing"
	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/settings"
	"github.com/liseezn/wp-bot-assistant/relay/internal/setup"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/stt"
	"github.com/liseezn/wp-bot-assistant/relay/internal/task"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

const (
	serviceName = "wpbot-relay"
	// shutdownTimeout 是优雅关闭的上限：超时后强制退出，避免进程挂死。
	shutdownTimeout = 10 * time.Second
	exitFailure     = 1
	exitUsage       = 2

	// 错误码取值见 docs/error-codes.md。
	codeConfigInvalid    = "CFG_INVALID"
	codeInternal         = "INTERNAL_ERROR"
	codeMigrationPending = "INTERNAL_DB_MIGRATION_PENDING"

	// 事件名遵循 docs/observability.md 4.1 的 <domain>.<action> 形式。
	eventStarted          = "server.started"
	eventStopped          = "server.stopped"
	eventStartFailed      = "server.start_failed"
	eventStopFailed       = "server.stop_failed"
	eventMigrationApplied = "db.migration_applied"
	eventMigrationFailed  = "db.migration_failed"
	eventBackupCreated    = "db.backup_created"
	eventBackupFailed     = "db.backup_failed"
	eventHealthcheckOK    = "admin.healthcheck_ok"
	eventHealthcheckFail  = "admin.healthcheck_failed"
)

// 日志时间格式：UTC ISO-8601、毫秒精度、Z 后缀（docs/observability.md 2.2）。
const timestampLayout = "2006-01-02T15:04:05.000Z"

// 构建信息，可通过 -ldflags "-X main.version=... -X main.commit=... -X main.buildTime=..." 覆盖。
var (
	version   = "1.0.10"
	commit    = ""
	buildTime = ""
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:], stdout, stderr)
	case "up":
		return runUp(args[1:], stdout, stderr)
	case "channel":
		return runChannel(args[1:], stdout, stderr)
	case "backup":
		return runBackup(args[1:], stdout, stderr)
	case "healthcheck":
		return runHealthcheck(args[1:], stdout, stderr)
	case "migrate":
		return runMigrate(args[1:], stdout, stderr)
	case "user":
		return runUser(args[1:], stdout, stderr)
	case "site":
		return runSite(args[1:], stdout, stderr)
	case "bind":
		return runBind(args[1:], stdout, stderr)
	case "unbind":
		return runUnbind(args[1:], stdout, stderr)
	case "admin":
		return runAdmin(args[1:], stdout, stderr)
	case "task":
		return runTask(args[1:], stdout, stderr)
	case "events":
		return runEvents(args[1:], stdout, stderr)
	case "version":
		return runVersion(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "wpbot-relay: unknown command %q\n\n", args[0])
		usage(stderr)
		return exitUsage
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `wpbot-relay 是 WP Bot Assistant 的 Relay 进程。

用法：
  wpbot-relay serve             启动 HTTP 服务（要求数据库迁移已是最新）
  wpbot-relay up                容器入口：首次生成密钥文件、迁移数据库并启动服务
  wpbot-relay channel stdio     启动本地联调通道（stdin 读事件、stdout 写回复）
  wpbot-relay channel login     扫码登录 iLink 并写入 0600 凭据文件
  wpbot-relay backup --to <绝对路径>
                                生成数据库一致性快照（目标文件必须不存在）
  wpbot-relay healthcheck       请求本机 /healthz（容器健康检查用，不依赖 curl）
  wpbot-relay migrate status    打印已应用与待应用的迁移
  wpbot-relay migrate up        应用所有未应用的迁移（只向前，不自动回滚）
  wpbot-relay user add --name <显示名>
                                创建 Relay 用户
  wpbot-relay site add --url <https://...> --name <名称> --username <WP 用户> \
                       --password-file <文件|-> --user-id <ID> [--role owner]
                                注册站点并加密保存 Application Password
  wpbot-relay site list --user-id <ID>
                                列出用户可用站点
  wpbot-relay bind --external-user-id <通道用户 ID> --user-id <ID>
                                直接绑定通道身份到 Relay 用户（管理员代绑）
  wpbot-relay bind code --user-id <ID> [--ttl 600]
                                生成一次性绑定码（用户回复「绑定 <码>」完成绑定）
  wpbot-relay unbind --external-user-id <通道用户 ID>
                                解绑并立即撤销该身份的访问权限
  wpbot-relay admin set-password --user-id <ID> [--password-file <文件|->]
                                设置/重置管理台（/admin）登录口令
  wpbot-relay task list [--status <状态>] [--limit 20]
                                列出任务（默认最近 20 条）
  wpbot-relay task show --id <任务 ID>
                                查看任务状态与执行结果
  wpbot-relay events list [--limit 20]
                                查看已拉取的站点事件
  wpbot-relay version           打印版本与构建信息

配置全部来自环境变量，启动即校验，非法或缺失即退出（fail closed）。
`)
}

// --- 日志 -------------------------------------------------------------------

// buildInfo 汇总构建信息。
func buildInfo() httpapi.BuildInfo {
	return httpapi.BuildInfo{Version: version, Commit: commit, BuildTime: buildTime}
}

// newLogger 按 LOG_FORMAT / LOG_LEVEL 构造日志器。
//
// 必现字段：ts、level、service=wpbot-relay、env、version、event、message
// （docs/observability.md 2.2；service/env/version 作为长期属性附加）。
func newLogger(w io.Writer, cfg *config.Config) *slog.Logger {
	options := &slog.HandlerOptions{
		Level:       slogLevel(cfg.LogLevel),
		ReplaceAttr: replaceDefaultAttrs,
	}

	var handler slog.Handler
	if cfg.LogFormat == config.LogFormatText {
		handler = slog.NewTextHandler(w, options)
	} else {
		handler = slog.NewJSONHandler(w, options)
	}
	handler = logring.Wrap(handler, 500)

	return slog.New(handler).With(
		"service", serviceName,
		"env", cfg.AppEnv,
		"version", buildInfo().VersionString(),
	)
}

// bootLogger 用于「配置尚未加载完成」的启动阶段。
//
// 此时还不知道 LOG_FORMAT / APP_ENV，按 docs/observability.md 2.1 的启动期例外，
// 只输出最小字段集（level、error_code、message、details）并以 service=boot 标识。
func bootLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       slog.LevelInfo,
		ReplaceAttr: replaceDefaultAttrs,
	}))
}

// replaceDefaultAttrs 把 slog 默认字段名映射为文档约定：
// time→ts（UTC 毫秒精度 Z 后缀）、level→小写枚举、msg→message。
func replaceDefaultAttrs(groups []string, attr slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return attr
	}
	switch attr.Key {
	case slog.TimeKey:
		attr.Key = "ts"
		attr.Value = slog.StringValue(attr.Value.Time().UTC().Format(timestampLayout))
	case slog.LevelKey:
		attr.Value = slog.StringValue(strings.ToLower(attr.Value.String()))
	case slog.MessageKey:
		attr.Key = "message"
	}
	return attr
}

func slogLevel(level string) slog.Level {
	switch level {
	case config.LogLevelDebug:
		return slog.LevelDebug
	case config.LogLevelWarn:
		return slog.LevelWarn
	case config.LogLevelError:
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// configDetails 把配置错误转成「变量名 + 原因」的结构化明细，绝不包含变量值。
func configDetails(err error) any {
	var invalid *config.ValidationError
	if errors.As(err, &invalid) {
		details := make([]map[string]string, 0, len(invalid.Problems))
		for _, problem := range invalid.Problems {
			details = append(details, map[string]string{
				"variable": problem.Variable,
				"reason":   problem.Reason,
			})
		}
		return details
	}
	return err.Error()
}

// --- serve ------------------------------------------------------------------

func runServe(args []string, stdout, stderr io.Writer) int {
	if code, ok := parseNoArgs("serve", args, stderr); !ok {
		return code
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		bootLogger(stdout).Error("config validation failed",
			"service", "boot",
			"error_code", codeConfigInvalid,
			"details", configDetails(err))
		return exitFailure
	}

	logger := newLogger(stdout, cfg)

	st, err := store.Open(*cfg)
	if err != nil {
		logger.Error("open database failed",
			"event", eventStartFailed,
			"error_code", codeInternal,
			"details", err.Error())
		return exitFailure
	}
	defer func() { _ = st.Close() }()

	status, err := st.MigrateStatus(context.Background())
	if err != nil {
		logger.Error("read migration status failed",
			"event", eventStartFailed,
			"error_code", codeMigrationPending,
			"details", err.Error())
		return exitFailure
	}
	// 迁移未最新或发生漂移时拒绝启动：先运行 migrate up，不允许带着半迁移的库服务。
	if err := migrationsCurrent(status); err != nil {
		logger.Error("refusing to start: database schema is not up to date",
			"event", eventMigrationFailed,
			"error_code", codeMigrationPending,
			"details", err.Error())
		return exitFailure
	}

	cipher, err := loadCipher(cfg)
	if err != nil {
		logger.Error("load encryption key failed",
			"event", eventStartFailed,
			"error_code", codeConfigInvalid,
			"details", err.Error())
		return exitFailure
	}
	settingsManager, err := settings.New(*cfg, st, cipher, logger)
	if err != nil {
		logger.Error("load runtime settings failed",
			"event", eventStartFailed, "error_code", codeConfigInvalid, "details", err.Error())
		return exitFailure
	}
	runtimeFactory := runtimeClientFactory(settingsManager.Runtime, *cfg)
	aiProvider, err := buildAIProviderRuntime(settingsManager.Runtime())
	if err != nil {
		logger.Error("build ai provider failed",
			"event", eventStartFailed,
			"error_code", codeConfigInvalid,
			"details", err.Error())
		return exitFailure
	}
	processor, err := relay.NewProcessor(relay.Options{
		Store:         st,
		Cipher:        cipher,
		Config:        *cfg,
		Logger:        logger,
		AIProvider:    aiProvider,
		STT:           buildSTTRuntime(settingsManager.Runtime()),
		Runtime:       settingsManager.Runtime,
		ClientFactory: runtimeFactory,
	})
	if err != nil {
		logger.Error("build message processor failed",
			"event", eventStartFailed,
			"error_code", codeInternal,
			"details", err.Error())
		return exitFailure
	}
	settingsManager.Subscribe(func(runtime config.Runtime) {
		provider, buildErr := buildAIProviderRuntime(runtime)
		if buildErr != nil {
			logger.Error("rebuild ai provider failed",
				"event", "settings.apply_failed", "error_code", codeConfigInvalid,
				"details", buildErr.Error())
			return
		}
		processor.SetAIProvider(provider)
		processor.SetSTT(buildSTTRuntime(runtime))
		logger.Info("runtime settings applied",
			"event", "settings.applied",
			"ai_enabled", runtime.AIEnabled,
			"rate_limit_per_minute", runtime.RateLimitPerMinute,
			"confirmation_ttl_seconds", runtime.ConfirmationTTLSeconds,
		)
	})
	// 通道适配器改为运行时启停：扫码后可在管理台点“启动通道”，无需重启。
	// 设置 ILINK_SDK 时尝试自动启动；失败只告警（凭据缺失时仍可先启动服务去扫码）。
	// 凭据路径与二维码登录使用同一份解析结果，避免 ILINK_CREDENTIAL_REF 为空时
	// 适配器拿到空路径（stat : no such file）。
	ilinkCredentialFile := strings.TrimSpace(cfg.IlinkCredentialRef)
	if ilinkCredentialFile == "" {
		ilinkCredentialFile = setup.DefaultIlinkCredentialFile
	}
	ilinkCfg := *cfg
	ilinkCfg.IlinkCredentialRef = ilinkCredentialFile
	var channelDiagnostics func() []map[string]any
	supervisor, err := channelrt.New(context.Background(), func() (*relay.Bridge, error) {
		bridge, adapter, buildErr := buildIlinkBridge(ilinkCfg, processor, logger)
		if buildErr == nil && adapter != nil {
			channelDiagnostics = adapter.DiagSnapshot
		}
		return bridge, buildErr
	}, logger)
	if err != nil {
		logger.Error("build channel supervisor failed",
			"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	// 自动启动：设置 ILINK_SDK，或凭据文件已存在（之前扫码登录过）。
	// 这样容器重启后通道会恢复，而不是静默停在“已停止”。
	if cfg.IlinkSDK != "" || credentialFileExists(ilinkCredentialFile) {
		if err := supervisor.Start(context.Background()); err != nil {
			logger.Warn("ilink auto-start failed (start it from /admin after scanning)",
				"event", "channel.start_failed", "error", err)
		}
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := supervisor.Stop(stopCtx); err != nil {
			logger.Warn("channel supervisor stop failed",
				"event", "channel.adapter_stopped", "error", err)
		}
	}()

	// 本地联调入口只在 dev 且只监听环回时注册（httpapi 内再次校验）。
	var inbound httpapi.InboundHandler
	if cfg.AppEnv == config.EnvDev {
		inbound = inboundAdapter{processor: processor}
	}
	// 管理台：/admin 登录后使用；首次安装向导负责设置管理口令。
	authService, err := adminauth.New(adminauth.Options{
		Store:         st,
		SecureCookies: cfg.AppEnv != config.EnvDev,
	})
	if err != nil {
		logger.Error("build admin auth failed",
			"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	startedAt := time.Now()
	adminHandler, err := admin.New(admin.Options{
		ChannelDiagnostics: func() []map[string]any {
			if channelDiagnostics == nil {
				return nil
			}
			return channelDiagnostics()
		},
		Store: st, Auth: authService, Manager: settingsManager, Logger: logger,
		Version: version, StartedAt: startedAt,
		IlinkLogin: func(ctx context.Context, onQR func(scanURL, qrCode string)) error {
			return channel.LoginAndSave(ctx, ilinkCredentialFile, onQR)
		},
		IlinkCredentialRef: ilinkCredentialFile,
		IlinkSDK:           cfg.IlinkSDK,
		IlinkController:    supervisor,
		Reconcile: func(ctx context.Context, taskID int64) (admin.ReconcileResult, error) {
			result, reconcileErr := relay.ReconcileTask(ctx, st, cipher, *cfg, logger, nil, taskID)
			return admin.ReconcileResult{Outcome: string(result.Outcome), Detail: result.Detail}, reconcileErr
		},
		SiteCheck: func(ctx context.Context, siteID int64) (admin.SiteCheckResult, error) {
			site, siteErr := st.GetSite(ctx, siteID)
			if siteErr != nil {
				return admin.SiteCheckResult{}, siteErr
			}
			result, checkErr := relay.CheckSite(ctx, st, cipher, *cfg, logger, runtimeFactory, site)
			return admin.SiteCheckResult{
				Status: result.Status, WPVersion: result.WPVersion,
				PluginVersion: result.PluginVersion, APIVersion: result.APIVersion,
				Timezone: result.Timezone,
			}, checkErr
		},
		AITest: func(ctx context.Context, prompt string) (string, int64, error) {
			runtime := settingsManager.Runtime()
			provider, buildErr := buildAIProviderRuntime(runtime)
			if buildErr != nil {
				return runtime.AIModel, 0, buildErr
			}
			if provider == nil {
				return runtime.AIModel, 0, errors.New("AI 未启用（ai.enabled=false）")
			}
			start := time.Now()
			_, completeErr := provider.Complete(ctx, ai.Request{
				System: "You are a connectivity test. Reply briefly.",
				User:   prompt,
			})
			return runtime.AIModel, time.Since(start).Milliseconds(), completeErr
		},
		Logs: func() []admin.LogEntry {
			recent := logring.Recent(200)
			out := make([]admin.LogEntry, 0, len(recent))
			for _, entry := range recent {
				out = append(out, admin.LogEntry{Ts: entry.Ts, Level: entry.Level, Message: entry.Message, Fields: entry.Fields})
			}
			return out
		},
		Timings: func() []admin.MessageTiming {
			recent := processor.RecentTimings()
			out := make([]admin.MessageTiming, 0, len(recent))
			for _, timing := range recent {
				out = append(out, admin.MessageTiming{
					RequestID: timing.RequestID, Outcome: timing.Outcome,
					ErrorCode: timing.ErrorCode, DurationMS: timing.DurationMS,
					At: timing.At.UTC().Format(time.RFC3339),
				})
			}
			return out
		},
	})
	if err != nil {
		logger.Error("build admin handler failed",
			"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	adminRoutes := adminHandler.Handler()
	pairingHandler, err := pairing.New(pairing.Options{
		Store:         st,
		Cipher:        cipher,
		Config:        *cfg,
		ClientFactory: runtimeFactory,
		Runtime:       settingsManager.Runtime,
		Logger:        logger,
	})
	if err != nil {
		logger.Error("build pairing handler failed",
			"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	extraRoutes := []httpapi.Route{
		{Pattern: "/admin", Handler: adminRoutes},
		{Pattern: "/admin/", Handler: adminRoutes},
		{Pattern: "/pair", Handler: pairingHandler.Handler()},
	}

	if users, err := countUsers(st); err == nil && users == 0 {
		// SETUP_TOKEN_FILE 仅供本地/测试覆盖默认路径；生产使用 /data/setup-token。
		tokenFile := strings.TrimSpace(os.Getenv("SETUP_TOKEN_FILE"))
		if tokenFile == "" {
			tokenFile = setup.DefaultTokenFile
		}
		created, err := setup.EnsureTokenFile(tokenFile, time.Now)
		if err != nil {
			logger.Error("initialize setup wizard failed",
				"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
			return exitFailure
		}
		setupServer, err := setup.New(setup.Options{
			Store:               st,
			Cipher:              cipher,
			Config:              *cfg,
			Logger:              logger,
			TokenFile:           tokenFile,
			IlinkCredentialFile: ilinkCredentialFile,
			Login:               nil,
			SaveAI: func(ctx context.Context, provider, baseURL, apiKey, model string) error {
				patch := map[string]json.RawMessage{}
				encode := func(value any) json.RawMessage {
					encoded, encodeErr := json.Marshal(value)
					if encodeErr != nil {
						return json.RawMessage(`""`)
					}
					return json.RawMessage(encoded)
				}
				patch[settings.KeyAIEnabled] = encode(true)
				patch[settings.KeyAIProvider] = encode(provider)
				patch[settings.KeyAIModel] = encode(model)
				if baseURL != "" {
					patch[settings.KeyAIBaseURL] = encode(baseURL)
				}
				if apiKey != "" {
					patch[settings.KeyAIAPIKey] = encode(apiKey)
				}
				_, updateErr := settingsManager.Update(ctx, 0, patch)
				return updateErr
			},
		})
		if err != nil {
			logger.Error("build setup wizard failed",
				"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
			return exitFailure
		}
		if setupServer.Enabled() {
			setupHandler := setupServer.Handler()
			extraRoutes = append(extraRoutes,
				httpapi.Route{Pattern: "/setup", Handler: setupHandler},
				httpapi.Route{Pattern: "/setup/", Handler: setupHandler},
			)
			defer setupServer.Close()
			logger.Warn("setup wizard enabled",
				"event", "setup.wizard_enabled",
				"setup_url", "http://127.0.0.1"+listenPortOf(cfg.HTTPListenAddr)+"/setup",
				"token_file", tokenFile,
				"created", created,
			)
		}
	}
	handler := httpapi.NewWithInbound(st, *cfg, logger, buildInfo(), inbound, extraRoutes...)

	server := &http.Server{
		Addr:              cfg.HTTPListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	listener, err := net.Listen("tcp", cfg.HTTPListenAddr)
	if err != nil {
		logger.Error("listen failed",
			"event", eventStartFailed,
			"error_code", codeInternal,
			"listen_addr", cfg.HTTPListenAddr,
			"details", err.Error())
		return exitFailure
	}

	// 启动日志：监听地址、schema 版本与版本号；不含任何凭据。
	logger.Info("http server started",
		"event", eventStarted,
		"listen_addr", listener.Addr().String(),
		"schema_version", status.SchemaVersion,
		"version", version,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	workerCtx, stopWorker := context.WithCancel(context.Background())
	stopWorkers := startBackgroundWorkers(workerCtx, st, cipher, *cfg, logger,
		settingsManager.Runtime, runtimeFactory)
	defer func() {
		stopWorker()
		stopWorkers()
	}()

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed",
				"event", eventStartFailed,
				"error_code", codeInternal,
				"details", err.Error())
			return exitFailure
		}
		return 0
	case <-ctx.Done():
		stop()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		started := time.Now()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed",
				"event", eventStopFailed,
				"error_code", codeInternal,
				"outcome", "failed",
				"details", err.Error())
			return exitFailure
		}
		logger.Info("http server stopped",
			"event", eventStopped,
			"outcome", "success",
			"duration_ms", time.Since(started).Milliseconds())
		return 0
	}
}

// migrationsCurrent 判定数据库 schema 是否与当前二进制一致。
//
// 三种情况都拒绝启动：已应用版本无法校验（文件缺失或被改）、仍有待应用版本、
// 已应用版本高于二进制期望（旧二进制配新库）。
// buildIlinkBridge 构造 iLink 适配器与桥接器；凭据文件在此阶段读取并校验。
// credentialFileExists 报告 iLink 凭据文件是否存在且为普通文件。
func credentialFileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func buildIlinkBridge(cfg config.Config, processor *relay.Processor, logger *slog.Logger) (*relay.Bridge, *channel.IlinkAdapter, error) {
	adapter, err := channel.NewIlinkAdapter(channel.IlinkConfig{
		CredentialFile:    cfg.IlinkCredentialRef,
		Logger:            logger,
		LastReplyFallback: cfg.QuoteLastReplyFallback,
	})
	if err != nil {
		return nil, nil, err
	}
	bridge, err := relay.NewBridge(relay.BridgeOptions{
		Processor: processor,
		Adapter:   adapter,
		Logger:    logger,
	})
	if err != nil {
		return nil, nil, err
	}
	return bridge, adapter, nil
}

// buildAIProviderRuntime 按热更新运行快照构造模型客户端。
//
// AI_ENABLED=false 时返回 nil：处理器只走确定性命令，不发起任何外网请求。
// maxOutputTokensSetting 把 0（不限制）映射为 ai 客户端的负值哨兵。
func maxOutputTokensSetting(value int) int {
	if value < 0 {
		return 0
	}
	if value == 0 {
		return -1
	}
	return value
}

func buildAIProviderRuntime(runtime config.Runtime) (ai.Provider, error) {
	if !runtime.AIEnabled {
		return nil, nil
	}
	return ai.New(ai.Config{
		BaseURL:         runtime.ResolvedAIBaseURL(),
		APIKey:          runtime.AIAPIKey,
		Model:           runtime.AIModel,
		Timeout:         time.Duration(runtime.AITimeoutMS) * time.Millisecond,
		MaxOutputTokens: maxOutputTokensSetting(runtime.AIMaxOutputTokens),
	})
}

// buildSTTRuntime 用 AI 的端点与密钥构造 OpenAI 兼容转写客户端（模型默认 whisper-1）。
func buildSTTRuntime(runtime config.Runtime) stt.Transcriber {
	if !runtime.AIEnabled || runtime.AIAPIKey == "" {
		return nil
	}
	client, err := stt.New(stt.Config{
		BaseURL: runtime.ResolvedAIBaseURL(),
		APIKey:  runtime.AIAPIKey,
		Model:   "whisper-1",
	})
	if err != nil {
		return nil
	}
	return client
}

// runtimeClientFactory 每次创建站点客户端时读取最新运行快照：
// SSRF 私网开关与 WordPress 超时保存后立即生效。
func runtimeClientFactory(getRuntime func() config.Runtime, cfg config.Config) relay.ClientFactory {
	return func(baseURL, username, appPassword, routeSecret string) (relay.WPClient, error) {
		runtime := getRuntime()
		parsed, err := wpclient.ValidateSiteURL(baseURL, runtime.SSRFAllowPrivateNetworks, nil)
		if err != nil {
			return nil, err
		}
		return wpclient.New(wpclient.Config{
			BaseURL:              parsed,
			Username:             username,
			AppPassword:          appPassword,
			HTTPTimeout:          time.Duration(runtime.WPHTTPTimeoutMS) * time.Millisecond,
			MaxBodyBytes:         int64(cfg.WPMaxBodyBytes),
			AllowPrivateNetworks: runtime.SSRFAllowPrivateNetworks,
			RouteSecret:          routeSecret,
		})
	}
}

// startBackgroundWorkers 启动任务 Worker 与站点事件轮询器，返回等待它们退出的函数。
// 调用方负责先取消传入的 ctx，再调用返回的停止函数（等待最多 5 秒）。
func startBackgroundWorkers(
	ctx context.Context,
	st *store.Store,
	cipher *secret.Cipher,
	cfg config.Config,
	logger *slog.Logger,
	runtime func() config.Runtime,
	factory relay.ClientFactory,
) func() {
	executor := relay.NewExecutor(st, cipher, cfg, logger, factory)
	poller := relay.NewEventPoller(st, cipher, cfg, logger, factory, runtime)
	worker := &task.Worker{
		Store:                 st,
		Executor:              executor,
		Logger:                logger,
		MaxAttempts:           cfg.TaskMaxAttempts,
		BackoffBase:           time.Duration(cfg.TaskBackoffBaseMS) * time.Millisecond,
		ConfirmExpireInterval: time.Minute,
	}

	workerDone := make(chan struct{})
	pollerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		if err := worker.Run(ctx); err != nil {
			logger.Error("task worker stopped with error",
				"event", "task.worker_error", "error", err)
		}
	}()
	go func() {
		defer close(pollerDone)
		poller.Run(ctx)
	}()

	return func() {
		for _, done := range []chan struct{}{workerDone, pollerDone} {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				logger.Warn("background worker shutdown timeout",
					"event", eventStopFailed, "outcome", "timeout")
			}
		}
	}
}

// runChannel 启动本地联调通道：从 stdin 逐行读取事件，把回复写到 stdout。
//
// stdout 只承载协议输出，日志固定写 stderr。真实 iLink 适配器必须等 Phase 0
// 验证通过后实现；本命令用于在没有真实通道时端到端联调业务链路。
func runChannel(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, "wpbot-relay: usage: channel stdio|login\n")
		return exitUsage
	}
	switch args[0] {
	case "stdio":
		return runChannelStdio(args[1:], stdout, stderr)
	case "login":
		return runChannelLogin(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "wpbot-relay: unknown channel subcommand %q\n", args[0])
		return exitUsage
	}
}

// runChannelLogin 执行扫码登录并写入 0600 凭据文件（bot_token + baseurl）。
//
// 二维码 URL 与原始码写到 stdout；凭据只写文件，不写日志。
func runChannelLogin(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("channel login", flag.ContinueOnError)
	flags.SetOutput(stderr)
	credentialRef := flags.String("credential-ref", os.Getenv("ILINK_CREDENTIAL_REF"),
		"凭据文件路径（0600，默认取 ILINK_CREDENTIAL_REF）")
	timeout := flags.Duration("timeout", 8*time.Minute, "等待扫码确认的最长时间")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if strings.TrimSpace(*credentialRef) == "" {
		fmt.Fprint(stderr, "channel login: --credential-ref 或 ILINK_CREDENTIAL_REF 必填\n")
		return exitUsage
	}
	if *timeout <= 0 {
		fmt.Fprint(stderr, "channel login: --timeout 必须为正\n")
		return exitUsage
	}

	logger := bootLogger(stderr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	logger.Info("ilink login started", "event", "session.connected", "outcome", "login_started")
	token, err := channel.LoginIlink(ctx, func(url, raw string) {
		fmt.Fprintf(stdout, "scan_url=%s\nqrcode=%s\n", url, raw)
	})
	if err != nil {
		logger.Error("ilink login failed", "event", "session.credential_expired",
			"error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	if err := channel.SaveIlinkToken(*credentialRef, token); err != nil {
		logger.Error("write ilink credential failed", "event", "session.credential_expired",
			"error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	logger.Info("ilink login succeeded", "event", "session.connected",
		"outcome", "login_succeeded", "credential_ref", *credentialRef)
	fmt.Fprintf(stdout, "credential=%s permissions=0600\n", *credentialRef)
	return 0
}

// errText 把可空错误转成日志字段（不输出堆栈）。
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func runChannelStdio(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprint(stderr, "wpbot-relay: usage: channel stdio\n")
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
			"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	defer func() { _ = st.Close() }()

	status, err := st.MigrateStatus(context.Background())
	if err != nil {
		logger.Error("read migration status failed",
			"event", eventStartFailed, "error_code", codeMigrationPending, "details", err.Error())
		return exitFailure
	}
	if err := migrationsCurrent(status); err != nil {
		logger.Error("refusing to start: database schema is not up to date",
			"event", eventMigrationFailed, "error_code", codeMigrationPending, "details", err.Error())
		return exitFailure
	}

	cipher, err := loadCipher(cfg)
	if err != nil {
		logger.Error("load encryption key failed",
			"event", eventStartFailed, "error_code", codeConfigInvalid, "details", err.Error())
		return exitFailure
	}
	settingsManager, err := settings.New(*cfg, st, cipher, logger)
	if err != nil {
		logger.Error("load runtime settings failed",
			"event", eventStartFailed, "error_code", codeConfigInvalid, "details", err.Error())
		return exitFailure
	}
	runtimeFactory := runtimeClientFactory(settingsManager.Runtime, *cfg)
	aiProvider, err := buildAIProviderRuntime(settingsManager.Runtime())
	if err != nil {
		logger.Error("build ai provider failed",
			"event", eventStartFailed, "error_code", codeConfigInvalid, "details", err.Error())
		return exitFailure
	}
	processor, err := relay.NewProcessor(relay.Options{
		Store:         st,
		Cipher:        cipher,
		Config:        *cfg,
		Logger:        logger,
		AIProvider:    aiProvider,
		STT:           buildSTTRuntime(settingsManager.Runtime()),
		Runtime:       settingsManager.Runtime,
		ClientFactory: runtimeFactory,
	})
	if err != nil {
		logger.Error("build message processor failed",
			"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	workerCtx, stopWorker := context.WithCancel(context.Background())
	stopWorkers := startBackgroundWorkers(workerCtx, st, cipher, *cfg, logger,
		settingsManager.Runtime, runtimeFactory)
	defer func() {
		stopWorker()
		stopWorkers()
	}()

	adapter := channel.NewStdio(os.Stdin, stdout)
	bridge, err := relay.NewBridge(relay.BridgeOptions{
		Processor: processor,
		Adapter:   adapter,
		Logger:    logger,
	})
	if err != nil {
		logger.Error("build channel bridge failed",
			"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}

	if err := bridge.Run(ctx); err != nil {
		logger.Error("stdio channel stopped with error",
			"event", eventStartFailed, "error_code", codeInternal, "details", err.Error())
		return exitFailure
	}
	return 0
}

func migrationsCurrent(status *store.Status) error {
	for _, applied := range status.Applied {
		if !applied.ChecksumOK {
			return fmt.Errorf("applied migration %s_%s cannot be verified against this binary "+
				"(missing from the binary or script modified); use a matching release or repair the database",
				applied.VersionText, applied.Name)
		}
	}
	if len(status.Pending) > 0 {
		return fmt.Errorf("%d pending migration(s); run `wpbot-relay migrate up` before serving",
			len(status.Pending))
	}
	if status.SchemaVersion != status.ExpectedVersion {
		return fmt.Errorf("schema_version=%d, expected=%d; run `wpbot-relay migrate up`",
			status.SchemaVersion, status.ExpectedVersion)
	}
	return nil
}

// --- migrate ----------------------------------------------------------------

func runMigrate(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "wpbot-relay migrate: missing subcommand (want status or up)")
		return exitUsage
	}
	switch args[0] {
	case "status":
		return runMigrateStatus(args[1:], stdout, stderr)
	case "up":
		return runMigrateUp(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "wpbot-relay migrate: unknown subcommand %q (want status or up)\n", args[0])
		return exitUsage
	}
}

func runMigrateStatus(args []string, stdout, stderr io.Writer) int {
	if code, ok := parseNoArgs("migrate status", args, stderr); !ok {
		return code
	}
	st, logger, code := openStoreForCLI(stdout)
	if code != 0 {
		return code
	}
	defer func() { _ = st.Close() }()

	status, err := st.MigrateStatus(context.Background())
	if err != nil {
		logger.Error("read migration status failed",
			"event", eventMigrationFailed,
			"error_code", codeMigrationPending,
			"details", err.Error())
		return exitFailure
	}

	fmt.Fprintf(stdout, "schema_version=%d expected=%d\n", status.SchemaVersion, status.ExpectedVersion)
	if len(status.Applied) == 0 {
		fmt.Fprintln(stdout, "applied: (none)")
	} else {
		fmt.Fprintln(stdout, "applied:")
		for _, applied := range status.Applied {
			marker := ""
			if !applied.ChecksumOK {
				marker = "  [CHECKSUM MISMATCH]"
			}
			fmt.Fprintf(stdout, "  %s_%s  checksum=%s  applied_at=%s  execution_ms=%d%s\n",
				applied.VersionText, applied.Name, shortChecksum(applied.Checksum),
				applied.AppliedAt, applied.ExecutionMS, marker)
		}
	}
	if len(status.Pending) == 0 {
		fmt.Fprintln(stdout, "pending: (none)")
	} else {
		fmt.Fprintln(stdout, "pending:")
		for _, pending := range status.Pending {
			fmt.Fprintf(stdout, "  %s\n", pending.Filename)
		}
	}
	return 0
}

func runMigrateUp(args []string, stdout, stderr io.Writer) int {
	if code, ok := parseNoArgs("migrate up", args, stderr); !ok {
		return code
	}
	st, logger, code := openStoreForCLI(stdout)
	if code != 0 {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	applied, err := st.MigrateUp(ctx)
	if err != nil {
		logger.Error("migration failed",
			"event", eventMigrationFailed,
			"error_code", codeMigrationPending,
			"outcome", "failed",
			"details", err.Error())
		return exitFailure
	}

	if len(applied) == 0 {
		fmt.Fprintln(stdout, "migrations: nothing to apply (already up to date)")
	} else {
		for _, record := range applied {
			// docs/observability.md 4.2：db.migration_applied 的 message 内含
			// schema_version，耗时用 duration_ms 字段。
			logger.Info(fmt.Sprintf("migration %s applied; schema_version=%d",
				record.VersionText+"_"+record.Name, record.Version),
				"event", eventMigrationApplied,
				"duration_ms", record.ExecutionMS)
		}
		fmt.Fprintf(stdout, "migrations: applied %d\n", len(applied))
	}

	appliedVersion, expectedVersion, err := st.SchemaVersion(ctx)
	if err != nil {
		logger.Error("read schema version failed",
			"event", eventMigrationFailed,
			"error_code", codeMigrationPending,
			"details", err.Error())
		return exitFailure
	}
	fmt.Fprintf(stdout, "schema_version=%d expected=%d\n", appliedVersion, expectedVersion)
	return 0
}

// openStoreForCLI 加载配置并打开数据库；失败时写日志并返回非零退出码。
func openStoreForCLI(stdout io.Writer) (*store.Store, *slog.Logger, int) {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		bootLogger(stdout).Error("config validation failed",
			"service", "boot",
			"error_code", codeConfigInvalid,
			"details", configDetails(err))
		return nil, nil, exitFailure
	}

	logger := newLogger(stdout, cfg)
	st, err := store.Open(*cfg)
	if err != nil {
		logger.Error("open database failed",
			"event", eventStartFailed,
			"error_code", codeInternal,
			"details", err.Error())
		return nil, nil, exitFailure
	}
	return st, logger, 0
}

// --- version ----------------------------------------------------------------

func runVersion(args []string, stdout, stderr io.Writer) int {
	if code, ok := parseNoArgs("version", args, stderr); !ok {
		return code
	}
	info := buildInfo()
	commitText := info.Commit
	if commitText == "" {
		commitText = "unknown"
	}
	buildTimeText := info.BuildTime
	if buildTimeText == "" {
		buildTimeText = "unknown"
	}

	fmt.Fprintf(stdout, "wpbot-relay %s\n", info.VersionString())
	fmt.Fprintf(stdout, "version:    %s\n", info.VersionString())
	fmt.Fprintf(stdout, "commit:     %s\n", commitText)
	fmt.Fprintf(stdout, "build_time: %s\n", buildTimeText)
	fmt.Fprintf(stdout, "go:         %s\n", runtime.Version())
	fmt.Fprintf(stdout, "platform:   %s/%s\n", runtime.GOOS, runtime.GOARCH)
	return 0
}

// --- 参数解析 ---------------------------------------------------------------

// parseNoArgs 解析子命令参数。这些子命令暂不接受业务 flag；-h 打印帮助并返回成功。
func parseNoArgs(name string, args []string, stderr io.Writer) (int, bool) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return exitUsage, false
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "wpbot-relay %s: unexpected argument %q\n", name, flags.Arg(0))
		return exitUsage, false
	}
	return 0, true
}

func shortChecksum(checksum string) string {
	const shown = 12
	if len(checksum) <= shown {
		return checksum
	}
	return checksum[:shown] + "..."
}
