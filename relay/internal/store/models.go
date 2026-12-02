package store

import (
	"database/sql"
	"time"
)

// 状态与角色常量。取值必须与 relay/migrations/0001_init.sql 的 CHECK 约束以及
// docs/permissions.md、docs/database-schema.md 保持一致；数据库是最后一道校验，
// 应用层同样只使用这里的常量，避免散落字面量。
const (
	// PrincipalStatusActive 表示外部身份已绑定且可执行操作。
	PrincipalStatusActive = "active"
	// PrincipalStatusPending 表示一次性绑定码流程中尚未确认。
	PrincipalStatusPending = "pending"
	// PrincipalStatusRevoked 表示外部身份已解绑，保留记录供审计。
	PrincipalStatusRevoked = "revoked"

	// SiteStatusPending 表示站点待验证。
	SiteStatusPending = "pending"
	// SiteStatusActive 表示站点已通过健康检查并授权用于任务。
	SiteStatusActive = "active"
	// SiteStatusDisabled 表示站点已停用，不参与业务。
	SiteStatusDisabled = "disabled"

	// ChannelAccountStatusActive 表示通道账号可用。
	ChannelAccountStatusActive = "active"
	// ChannelAccountStatusExpired 表示通道登录态过期，需要重新授权。
	ChannelAccountStatusExpired = "expired"
	// ChannelAccountStatusRevoked 表示通道账号已撤销。
	ChannelAccountStatusRevoked = "revoked"
	// ChannelAccountStatusError 表示通道账号异常待处理。
	ChannelAccountStatusError = "error"

	// InboundStatusReceived 表示入站消息已接收、尚未开始处理。
	InboundStatusReceived = "received"
	// InboundStatusProcessing 表示入站消息处理中。
	InboundStatusProcessing = "processing"
	// InboundStatusProcessed 表示入站消息已处理完成。
	InboundStatusProcessed = "processed"
	// InboundStatusFailed 表示入站消息处理失败。
	InboundStatusFailed = "failed"
	// InboundStatusIgnored 表示入站消息被有意忽略（仍需保留去重记录）。
	InboundStatusIgnored = "ignored"

	// AuditResultSuccess 表示操作成功。
	AuditResultSuccess = "success"
	// AuditResultDenied 表示操作被默认拒绝，必须留痕。
	AuditResultDenied = "denied"
	// AuditResultFailure 表示操作失败。
	AuditResultFailure = "failure"

	// RoleOwner 拥有站点配置、成员授权与全部业务权限。
	RoleOwner = "owner"
	// RoleAdmin 拥有内容与评论管理权限，但不能转移站点所有权。
	RoleAdmin = "admin"
	// RoleEditor 可查询、创建草稿并编辑获授权内容。
	RoleEditor = "editor"
	// RoleReviewer 可查询与审核评论。
	RoleReviewer = "reviewer"
	// RoleReadOnly 只能只读查询。
	RoleReadOnly = "readonly"
)

// userStatusActive 是 users.status 的可用值之一（0001_init.sql）。
// users 目前只由 Relay 在创建身份时写入 active；停用属于后续阶段的管理操作。
const userStatusActive = "active"

// User 是 Relay 内部用户（users 表）。
type User struct {
	ID          int64
	DisplayName string
	Status      string
	CreatedAt   string
	UpdatedAt   string
}

// ChannelAccount 是通道账号（channel_accounts 表）。
// CredentialRef 只是凭据引用，不得保存凭据本身。
type ChannelAccount struct {
	ID                int64
	Provider          string
	ExternalAccountID string
	CredentialRef     string
	Status            string
	LastSeenAt        *string
	CreatedAt         string
	UpdatedAt         string
}

// Principal 是已验证并绑定的通道身份（principals 表）。
type Principal struct {
	ID               int64
	UserID           int64
	ChannelAccountID int64
	ExternalUserID   string
	Status           string
	BoundAt          string
	RevokedAt        *string
	CreatedAt        string
	UpdatedAt        string
}

// Site 是已验证并授权的 WordPress 站点（sites 表）。
// CredentialRef 指向 Application Password 引用，不保存明文。
type Site struct {
	ID            int64
	URL           string
	Name          string
	CredentialRef string
	WPVersion     string
	PluginVersion string
	APIVersion    string
	Timezone      string
	Note          string
	RouteSecret   string
	Status        string
	LastCheckedAt *string
	LastErrorCode *string
	CreatedAt     string
	UpdatedAt     string
}

// Membership 是用户在某站点上的角色与能力快照（site_memberships 表）。
type Membership struct {
	SiteID           int64
	UserID           int64
	Role             string
	CapabilitiesJSON string
	CreatedAt        string
	UpdatedAt        string
}

// CreateSiteInput 是新建站点的入参。
// CredentialRef 允许为空：Phase 2 站点先不写凭据；Status 为空时默认 pending。
type CreateSiteInput struct {
	URL           string
	Name          string
	Note          string
	RouteSecret   string
	CredentialRef string
	Status        string
}

// MarkSiteCheckedInput 是一次站点健康检查的结果快照。
// 空字符串表示「未提供」：版本与错误码写 NULL，状态与时区保持原值。
type MarkSiteCheckedInput struct {
	ID            int64
	Status        string
	WPVersion     string
	PluginVersion string
	APIVersion    string
	Timezone      string
	ErrorCode     string
}

// RecordInboundInput 是一条待记录入站消息的元数据。
// 隐私约束：PayloadSHA256 是规范化载荷摘要，禁止传入消息正文。
type RecordInboundInput struct {
	ChannelAccountID  int64
	ExternalMessageID string
	ExternalUserID    string
	MessageType       string
	PayloadSHA256     string
	DedupExpiresAt    string
}

// AuditInput 是一条只追加的安全/操作审计记录。
// ActorID 是多态引用（principal → principals.id，admin → users.id，system → NULL），
// 无法表达为单一外键，由调用方结合 ActorType 解释。
type AuditInput struct {
	ActorType      string
	ActorID        *int64
	PrincipalID    *int64
	SiteID         *int64
	TaskID         *int64
	ConfirmationID *int64
	TargetType     *string
	TargetID       *string
	EventType      string
	Result         string
	ErrorCode      *string
	RequestID      *string
	MetadataJSON   string
}

// FormatTimestamp 把时间格式化为数据库统一时间文本（UTC ISO-8601、毫秒、Z 后缀）。
// 供 CLI 与 relay 层生成与数据库一致的时间字符串，避免各自实现漂移。
func FormatTimestamp(t time.Time) string {
	return t.UTC().Format(timestampLayout)
}

// nowTimestamp 返回数据库统一时间文本：UTC ISO-8601、毫秒精度、Z 后缀。
// 时间格式常量 timestampLayout 定义在 migrate.go，数据库内所有时间列共用。
func nowTimestamp() string {
	return time.Now().UTC().Format(timestampLayout)
}

// nullableString 把空字符串映射为 NULL，用于可空 TEXT 列。
// 空字符串与 NULL 在语义上不同：前者是「已知为空」，后者是「未知/不适用」，
// 版本号、错误码这类快照字段使用 NULL 表达「未提供」。
func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// stringPtrOrNil 把 sql.NullString 转换为可空字符串指针。
func stringPtrOrNil(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	out := value.String
	return &out
}

// stringValue 把可空字符串指针转换为可用于 database/sql 的参数。
func stringValue(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// int64Value 把可空 int64 指针转换为可用于 database/sql 的参数。
func int64Value(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}
