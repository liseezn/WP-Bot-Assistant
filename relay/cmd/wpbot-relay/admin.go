package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/adminauth"
	"github.com/liseezn/wp-bot-assistant/relay/internal/bindingcode"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/httpapi"
	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// adminTimeout 是管理命令访问数据库的上限。
const adminTimeout = 15 * time.Second

// loadCipher 从配置加载 AES-256-GCM 密钥。serve 与站点管理命令都必须先通过这里，
// 密钥缺失或不可读即按 CFG_INVALID 退出（fail closed）。
func loadCipher(cfg *config.Config) (*secret.Cipher, error) {
	// 内联密钥与 config.Validate 使用同一规则：去掉首尾空白后再解码，
	// 避免「校验通过但加载失败」的不一致。Secret 文件的内容裁剪在 LoadKey 内部完成。
	key, err := secret.LoadKey(strings.TrimSpace(cfg.EncryptionKey), cfg.EncryptionKeyFile)
	if err != nil {
		return nil, err
	}
	return secret.NewFromKey(key)
}

// openAdmin 打开配置、日志与数据库，并要求迁移已是最新。
func openAdmin(stdout io.Writer) (*config.Config, *store.Store, *slog.Logger, int) {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		bootLogger(stdout).Error("config validation failed",
			"service", "boot", "error_code", codeConfigInvalid, "details", configDetails(err))
		return nil, nil, nil, exitFailure
	}
	logger := newLogger(stdout, cfg)
	st, err := store.Open(*cfg)
	if err != nil {
		logger.Error("open database failed", "event", eventStartFailed,
			"error_code", codeInternal, "details", err.Error())
		return nil, nil, nil, exitFailure
	}
	status, err := st.MigrateStatus(context.Background())
	if err != nil || migrationsCurrent(status) != nil {
		logger.Error("refusing to run: database schema is not up to date",
			"event", eventMigrationFailed, "error_code", codeMigrationPending,
			"hint", "run `wpbot-relay migrate up` first")
		_ = st.Close()
		return nil, nil, nil, exitFailure
	}
	return cfg, st, logger, 0
}

// --- user -------------------------------------------------------------------

func runUser(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "add" {
		fmt.Fprint(stderr, "用法：wpbot-relay user add --name <显示名>\n")
		return exitUsage
	}
	fs := flag.NewFlagSet("user add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "用户显示名（必填）")
	if err := fs.Parse(args[1:]); err != nil {
		return exitUsage
	}
	if strings.TrimSpace(*name) == "" {
		fmt.Fprint(stderr, "user add: --name 必填\n")
		return exitUsage
	}

	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	user, err := st.CreateUser(ctx, strings.TrimSpace(*name))
	if err != nil {
		logger.Error("create user failed", "event", "admin.user_create_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	auditAdmin(ctx, st, logger, "admin.user_created", "", nil,
		fmt.Sprintf(`{"source":"cli","user_id":%d}`, user.ID))
	logger.Info("user created", "event", "admin.user_created", "user_id", user.ID)
	fmt.Fprintf(stdout, "user_id=%d name=%s\n", user.ID, user.DisplayName)
	return 0
}

// --- site -------------------------------------------------------------------

func runSite(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, "用法：wpbot-relay site add|list|grant|members ...\n")
		return exitUsage
	}
	switch args[0] {
	case "add":
		return runSiteAdd(args[1:], stdout, stderr)
	case "list":
		return runSiteList(args[1:], stdout, stderr)
	case "grant":
		return runSiteGrant(args[1:], stdout, stderr)
	case "members":
		return runSiteMembers(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "site: 未知子命令 %q（支持 add、list、grant、members）\n", args[0])
		return exitUsage
	}
}

func runSiteAdd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("site add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rawURL := fs.String("url", "", "站点 HTTPS 基地址（必填）")
	name := fs.String("name", "", "站点显示名（必填）")
	username := fs.String("username", "", "专用 WordPress 用户名（必填）")
	passwordFile := fs.String("password-file", "", "Application Password 文件；用 - 表示从标准输入读取（必填）")
	userID := fs.Int64("user-id", 0, "站点所属 Relay 用户 ID（必填）")
	role := fs.String("role", store.RoleOwner, "成员角色：owner/admin/editor/reviewer/readonly")
	routeSecret := fs.String("route-secret", "", "插件随机路径前缀（10 位，必填，见插件设置页）")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *rawURL == "" || *name == "" || *username == "" || *passwordFile == "" || *userID <= 0 || *routeSecret == "" {
		fmt.Fprint(stderr, "site add: --url、--name、--username、--password-file、--user-id、--route-secret 均为必填\n")
		return exitUsage
	}
	if len(*routeSecret) != 10 {
		fmt.Fprint(stderr, "site add: --route-secret 必须为 10 个字符\n")
		return exitUsage
	}
	if !validRole(*role) {
		fmt.Fprintf(stderr, "site add: 非法角色 %q\n", *role)
		return exitUsage
	}

	cfg, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	password, err := readSecret(*passwordFile, stderr)
	if err != nil {
		logger.Error("read application password failed", "event", "admin.site_rejected",
			"error_code", codeConfigInvalid, "error", err)
		return exitFailure
	}
	cipher, err := loadCipher(cfg)
	if err != nil {
		logger.Error("load encryption key failed", "event", "admin.site_rejected",
			"error_code", codeConfigInvalid, "error", err)
		return exitFailure
	}

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	site, err := relay.RegisterSite(ctx, st, cipher, *cfg, logger, nil, relay.RegisterSiteInput{
		BaseURL:     *rawURL,
		Name:        *name,
		Username:    *username,
		AppPassword: password,
		RouteSecret: *routeSecret,
		UserID:      *userID,
		Role:        *role,
		Source:      "cli",
	})
	if err != nil {
		errorCode := codeInternal
		var provision *relay.ProvisionError
		if errors.As(err, &provision) {
			errorCode = provision.Code
		}
		logger.Error("site registration failed", "event", "admin.site_rejected",
			"error_code", errorCode, "error", err)
		return exitFailure
	}
	fmt.Fprintf(stdout, "site_id=%d name=%s url=%s role=%s\n", site.ID, site.Name, site.URL, *role)
	return 0
}

func runSiteGrant(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("site grant", flag.ContinueOnError)
	fs.SetOutput(stderr)
	siteID := fs.Int64("site-id", 0, "站点 ID（必填）")
	userID := fs.Int64("user-id", 0, "Relay 用户 ID（必填）")
	role := fs.String("role", store.RoleOwner, "成员角色：owner/admin/editor/reviewer/readonly")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *siteID <= 0 || *userID <= 0 {
		fmt.Fprint(stderr, "site grant: --site-id 与 --user-id 均为必填\n")
		return exitUsage
	}
	if !validRole(*role) {
		fmt.Fprintf(stderr, "site grant: 非法角色 %q\n", *role)
		return exitUsage
	}
	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()
	if _, err := st.GetSite(ctx, *siteID); err != nil {
		logger.Error("site not found", "event", "admin.site_grant_failed", "site_id", *siteID, "error", err)
		return exitFailure
	}
	if err := st.UpsertMembership(ctx, *siteID, *userID, *role); err != nil {
		logger.Error("grant membership failed", "event", "admin.site_grant_failed", "error", err)
		return exitFailure
	}
	logger.Info("site membership granted", "event", "admin.site_granted",
		"site_id", *siteID, "user_id", *userID, "role", *role)
	fmt.Fprintf(stdout, "granted site_id=%d user_id=%d role=%s\n", *siteID, *userID, *role)
	return 0
}

func runSiteMembers(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("site members", flag.ContinueOnError)
	fs.SetOutput(stderr)
	siteID := fs.Int64("site-id", 0, "站点 ID（必填）")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *siteID <= 0 {
		fmt.Fprint(stderr, "site members: --site-id 必填\n")
		return exitUsage
	}
	_, st, _, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()
	memberships, err := st.ListMembershipsForSite(ctx, *siteID)
	if err != nil {
		fmt.Fprintf(stderr, "site members: %v\n", err)
		return exitFailure
	}
	if len(memberships) == 0 {
		fmt.Fprintln(stdout, "（该站点没有成员授权）")
		return 0
	}
	for _, membership := range memberships {
		fmt.Fprintf(stdout, "user_id=%d role=%s\n", membership.UserID, membership.Role)
	}
	return 0
}

func runSiteList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("site list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	userID := fs.Int64("user-id", 0, "Relay 用户 ID（必填）")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *userID <= 0 {
		fmt.Fprint(stderr, "site list: --user-id 必填\n")
		return exitUsage
	}
	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	sites, err := st.ListSitesForUser(ctx, *userID)
	if err != nil {
		logger.Error("list sites failed", "event", "admin.site_list_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	if len(sites) == 0 {
		fmt.Fprintln(stdout, "（该用户没有关联站点）")
		return 0
	}
	for _, site := range sites {
		fmt.Fprintf(stdout, "site_id=%d status=%s name=%s wp=%s plugin=%s tz=%s\n",
			site.ID, site.Status, site.Name, site.WPVersion, site.PluginVersion, site.Timezone)
	}
	return 0
}

func validRole(role string) bool {
	switch role {
	case store.RoleOwner, store.RoleAdmin, store.RoleEditor, store.RoleReviewer, store.RoleReadOnly:
		return true
	}
	return false
}

// readSecret 从文件或标准输入读取 Application Password，去掉行尾换行。
// 不使用命令行参数传密码，避免进入 shell 历史与进程列表。
func readSecret(path string, stderr io.Writer) (string, error) {
	var raw []byte
	var err error
	if path == "-" {
		raw, err = io.ReadAll(io.LimitReader(os.Stdin, 4096))
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return "", err
	}
	value := strings.TrimRight(string(raw), "\r\n")
	if strings.TrimSpace(value) == "" {
		return "", errors.New("empty secret")
	}
	if len(value) > 2048 {
		return "", errors.New("secret too long")
	}
	_ = stderr
	return value, nil
}

// --- bind -------------------------------------------------------------------

func runBind(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "code" {
		return runBindCode(args[1:], stdout, stderr)
	}

	fs := flag.NewFlagSet("bind", flag.ContinueOnError)
	fs.SetOutput(stderr)
	externalUserID := fs.String("external-user-id", "", "通道侧外部用户 ID（必填）")
	userID := fs.Int64("user-id", 0, "要绑定的 Relay 用户 ID（必填）")
	provider := fs.String("provider", relay.ProviderDefault, "通道提供方标识")
	channelAccount := fs.String("channel-account", relay.ChannelAccountDefault, "通道账号标识")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if strings.TrimSpace(*externalUserID) == "" || *userID <= 0 {
		fmt.Fprint(stderr, "bind: --external-user-id 与 --user-id 必填\n")
		return exitUsage
	}

	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	if _, err := st.GetUser(ctx, *userID); err != nil {
		logger.Error("user not found", "event", "admin.bind_failed",
			"error_code", "AUTH_PRINCIPAL_UNBOUND", "error", err)
		return exitFailure
	}
	account, err := st.EnsureChannelAccount(ctx, *provider, *channelAccount)
	if err != nil {
		logger.Error("ensure channel account failed", "event", "admin.bind_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	principal, err := st.BindPrincipal(ctx, account.ID, strings.TrimSpace(*externalUserID), *userID)
	if err != nil {
		logger.Error("bind principal failed", "event", "admin.bind_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	auditAdmin(ctx, st, logger, "binding.created", "", nil,
		fmt.Sprintf(`{"source":"cli","principal_id":%d,"user_id":%d}`, principal.ID, principal.UserID))
	logger.Info("principal bound", "event", "binding.created",
		"principal_id", principal.ID, "user_id", principal.UserID)
	fmt.Fprintf(stdout, "principal_id=%d user_id=%d external_user_id=%s\n",
		principal.ID, principal.UserID, principal.ExternalUserID)
	return 0
}

// runBindCode 生成一次性绑定码（docs/error-codes.md 第 4 节）。
//
// 明文码只输出一次到 stdout，数据库只存 SHA-256 哈希；同一用户重新生成会作废旧码。
func runBindCode(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bind code", flag.ContinueOnError)
	fs.SetOutput(stderr)
	userID := fs.Int64("user-id", 0, "要绑定的 Relay 用户 ID（必填）")
	ttl := fs.Int("ttl", 600, "绑定码有效期秒数（60–3600）")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *userID <= 0 {
		fmt.Fprint(stderr, "bind code: --user-id 必填\n")
		return exitUsage
	}
	if *ttl < 60 || *ttl > 3600 {
		fmt.Fprint(stderr, "bind code: --ttl 必须在 60..3600 之间\n")
		return exitUsage
	}

	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	user, err := st.GetUser(ctx, *userID)
	if err != nil {
		logger.Error("user not found", "event", "admin.bind_failed",
			"error_code", "AUTH_PRINCIPAL_UNBOUND", "error", err)
		return exitFailure
	}

	raw, err := bindingcode.Generate()
	if err != nil {
		logger.Error("generate binding code failed", "event", "admin.bind_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	expiresAt := store.FormatTimestamp(time.Now().Add(time.Duration(*ttl) * time.Second))
	record, err := st.CreateBindingCode(ctx, store.CreateBindingCodeInput{
		UserID:    user.ID,
		CodeHash:  bindingcode.Hash(raw),
		CreatedBy: "cli",
		ExpiresAt: expiresAt,
	})
	if err != nil {
		logger.Error("create binding code failed", "event", "admin.bind_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}

	auditAdmin(ctx, st, logger, "binding.code_created", "", nil,
		fmt.Sprintf(`{"source":"cli","binding_code_id":%d,"user_id":%d,"expires_at":%q}`,
			record.ID, user.ID, expiresAt))
	logger.Info("binding code created", "event", "binding.code_created",
		"binding_code_id", record.ID, "user_id", user.ID, "expires_at", expiresAt)

	// 明文码只写 stdout；日志与审计只记录 ID 与过期时间。
	fmt.Fprintf(stdout, "binding_code=%s user_id=%d name=%s expires_at=%s\n",
		bindingcode.Format(raw), user.ID, user.DisplayName, expiresAt)
	return 0
}

// runUnbind 撤销外部身份的访问权限（docs/error-codes.md AUTH_PRINCIPAL_*）。
func runUnbind(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("unbind", flag.ContinueOnError)
	fs.SetOutput(stderr)
	externalUserID := fs.String("external-user-id", "", "通道侧外部用户 ID（必填）")
	provider := fs.String("provider", relay.ProviderDefault, "通道提供方标识")
	channelAccount := fs.String("channel-account", relay.ChannelAccountDefault, "通道账号标识")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if strings.TrimSpace(*externalUserID) == "" {
		fmt.Fprint(stderr, "unbind: --external-user-id 必填\n")
		return exitUsage
	}

	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	account, err := st.EnsureChannelAccount(ctx, *provider, *channelAccount)
	if err != nil {
		logger.Error("ensure channel account failed", "event", "admin.bind_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	principal, changed, err := st.RevokePrincipal(ctx, account.ID, strings.TrimSpace(*externalUserID))
	if err != nil {
		logger.Error("revoke principal failed", "event", "admin.bind_failed",
			"error_code", "AUTH_PRINCIPAL_UNBOUND", "error", err)
		return exitFailure
	}

	auditAdmin(ctx, st, logger, "binding.revoked", "", nil,
		fmt.Sprintf(`{"source":"cli","principal_id":%d,"user_id":%d,"changed":%t}`,
			principal.ID, principal.UserID, changed))
	logger.Warn("principal revoked", "event", "binding.revoked",
		"principal_id", principal.ID, "user_id", principal.UserID, "changed", changed)

	fmt.Fprintf(stdout, "principal_id=%d user_id=%d status=%s changed=%t\n",
		principal.ID, principal.UserID, principal.Status, changed)
	return 0
}

// runAdmin 管理管理台账号：目前支持设置/重置登录口令。
func runAdmin(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "set-password" {
		fmt.Fprint(stderr, "用法：wpbot-relay admin set-password --user-id <ID> [--password-file <文件|->]\n")
		return exitUsage
	}
	fs := flag.NewFlagSet("admin set-password", flag.ContinueOnError)
	fs.SetOutput(stderr)
	userID := fs.Int64("user-id", 0, "Relay 用户 ID（必填）")
	passwordFile := fs.String("password-file", "-", "口令文件；- 表示从标准输入读取")
	if err := fs.Parse(args[1:]); err != nil {
		return exitUsage
	}
	if *userID <= 0 {
		fmt.Fprint(stderr, "admin set-password: --user-id 必填\n")
		return exitUsage
	}

	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	if _, err := st.GetUser(ctx, *userID); err != nil {
		logger.Error("user not found", "event", "admin.password_changed",
			"error_code", "AUTH_PRINCIPAL_UNBOUND", "error", err)
		return exitFailure
	}
	password, err := readSecret(*passwordFile, stderr)
	if err != nil {
		logger.Error("read password failed", "event", "admin.password_changed",
			"error_code", codeConfigInvalid, "error", err)
		return exitFailure
	}
	hash, salt, iterations, err := adminauth.HashPassword(password)
	if err != nil {
		logger.Error("password rejected", "event", "admin.password_changed",
			"error_code", "INPUT_OUT_OF_RANGE", "error", err)
		return exitFailure
	}
	if err := st.SaveAdminCredential(ctx, store.AdminCredential{
		UserID: *userID, PasswordHash: hash, Salt: salt, Iterations: iterations,
	}); err != nil {
		logger.Error("save admin credential failed", "event", "admin.password_changed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	// 改密后强制该账号所有管理台会话下线。
	if err := st.DeleteAdminSessionsByUserID(ctx, *userID); err != nil {
		logger.Error("invalidate admin sessions failed", "event", "admin.password_changed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	auditAdmin(ctx, st, logger, "admin.password_changed", "", nil,
		fmt.Sprintf(`{"source":"cli","user_id":%d}`, *userID))
	logger.Info("admin password updated", "event", "admin.password_changed", "user_id", *userID)
	fmt.Fprintf(stdout, "user_id=%d password=updated\n", *userID)
	return 0
}

// auditAdmin 记录 CLI 管理动作的审计事件。
//
// CLI 是单操作员场景，没有通道身份，因此 actor_type=admin、actor_id 为空，
// 具体目标对象写进 metadata_json 与 site_id。审计写入失败只记日志，不阻断
// 已经完成的管理动作，但必须让运维可见（docs/observability.md 5.4）。
func auditAdmin(
	ctx context.Context,
	st *store.Store,
	logger *slog.Logger,
	eventType, requestID string,
	siteID *int64,
	metadata string,
) {
	in := store.AuditInput{
		ActorType:    "admin",
		SiteID:       siteID,
		EventType:    eventType,
		Result:       store.AuditResultSuccess,
		MetadataJSON: metadata,
	}
	if requestID != "" {
		in.RequestID = &requestID
	}
	if err := st.AppendAudit(ctx, in); err != nil {
		logger.Error("audit write failed", "event", "audit.write_failed",
			"event_type", eventType, "error", err)
	}
}

// --- task -------------------------------------------------------------------

func runTask(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, "用法：wpbot-relay task list|show ...\n")
		return exitUsage
	}
	switch args[0] {
	case "list":
		return runTaskList(args[1:], stdout, stderr)
	case "show":
		return runTaskShow(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "task: 未知子命令 %q（支持 list、show）\n", args[0])
		return exitUsage
	}
}

func runTaskList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("task list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	statusFilter := fs.String("status", "", "按状态过滤：queued/running/retry_wait/succeeded/failed/needs_reconciliation/cancelled")
	limit := fs.Int("limit", 20, "返回条数（1–200）")
	siteID := fs.Int64("site-id", 0, "按站点过滤")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	tasks, err := st.ListTasks(ctx, store.TaskFilter{Status: *statusFilter, SiteID: *siteID, Limit: *limit})
	if err != nil {
		logger.Error("list tasks failed", "event", "admin.task_list_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	if len(tasks) == 0 {
		fmt.Fprintln(stdout, "（没有匹配的任务）")
		return 0
	}
	for _, t := range tasks {
		errorCode := ""
		if t.LastErrorCode != nil {
			errorCode = *t.LastErrorCode
		}
		nextRun := ""
		if t.NextRunAt != nil {
			nextRun = " next_run=" + *t.NextRunAt
		}
		fmt.Fprintf(stdout, "task_id=%d status=%s action=%s site_id=%d attempts=%d/%d error=%s%s\n",
			t.ID, t.Status, t.Action, t.SiteID, t.AttemptCount, t.MaxAttempts, errorCode, nextRun)
	}
	return 0
}

func runTaskShow(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("task show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	id := fs.Int64("id", 0, "任务 ID（必填）")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *id <= 0 {
		fmt.Fprint(stderr, "task show: --id 必填\n")
		return exitUsage
	}

	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	t, err := st.GetTask(ctx, *id)
	if err != nil {
		logger.Error("get task failed", "event", "admin.task_show_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	fmt.Fprintf(stdout, "task_id=%d\nstatus=%s\naction=%s\nsite_id=%d\nuser_id=%d\nattempts=%d/%d\n",
		t.ID, t.Status, t.Action, t.SiteID, t.UserID, t.AttemptCount, t.MaxAttempts)
	if t.LastErrorCode != nil {
		fmt.Fprintf(stdout, "last_error=%s\n", *t.LastErrorCode)
	}
	if t.StartedAt != nil {
		fmt.Fprintf(stdout, "started_at=%s\n", *t.StartedAt)
	}
	if t.FinishedAt != nil {
		fmt.Fprintf(stdout, "finished_at=%s\n", *t.FinishedAt)
	}
	if t.PayloadJSON != "" {
		fmt.Fprintf(stdout, "payload=%s\n", t.PayloadJSON)
	}
	if t.ResultJSON != nil {
		fmt.Fprintf(stdout, "result=%s\n", *t.ResultJSON)
	}
	return 0
}

// --- events -----------------------------------------------------------------

func runEvents(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "list" {
		fmt.Fprint(stderr, "用法：wpbot-relay events list [--limit 20]\n")
		return exitUsage
	}
	fs := flag.NewFlagSet("events list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	limit := fs.Int("limit", 20, "返回条数（1–200）")
	if err := fs.Parse(args[1:]); err != nil {
		return exitUsage
	}

	_, st, logger, code := openAdmin(stdout)
	if st == nil {
		return code
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()

	events, err := st.ListSiteEvents(ctx, *limit)
	if err != nil {
		logger.Error("list site events failed", "event", "admin.events_list_failed",
			"error_code", codeInternal, "error", err)
		return exitFailure
	}
	if len(events) == 0 {
		fmt.Fprintln(stdout, "（还没有拉取到站点事件）")
		return 0
	}
	for _, event := range events {
		fmt.Fprintf(stdout, "site_id=%d type=%s object=%s/%s occurred_at=%s summary=%s\n",
			event.SiteID, event.EventType, event.ObjectType, event.ObjectID,
			event.OccurredAt, event.Summary)
	}
	return 0
}

// --- 联调适配 ---------------------------------------------------------------

// inboundAdapter 把 httpapi 的请求结构适配到 relay.Processor。
type inboundAdapter struct {
	processor *relay.Processor
}

func (a inboundAdapter) HandleInbound(ctx context.Context, req httpapi.InboundRequest) httpapi.InboundResponse {
	reply := a.processor.Handle(ctx, relay.Inbound{
		ExternalUserID:    req.ExternalUserID,
		ExternalMessageID: req.ExternalMessageID,
		Text:              req.Text,
	})
	return httpapi.InboundResponse{
		RequestID: reply.RequestID,
		Replayed:  reply.Replayed,
		Segments:  reply.Segments,
		ErrorCode: reply.ErrorCode,
	}
}
