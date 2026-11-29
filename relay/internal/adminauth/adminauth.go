// Package adminauth 提供管理台登录、会话、CSRF 与口令派生。
//
// 安全约定（docs/security.md）：
//   - 口令只存 PBKDF2-SHA256 派生值 + 随机盐，迭代次数存库便于将来升级；
//   - 会话 Cookie 只放随机 token，数据库只存 token 的 SHA-256；
//   - 写操作要求 CSRF token（与会话绑定，比较使用常量时间）；
//   - 登录失败按「来源 IP + 显示名」限流，口令比较与用户不存在返回同一错误。
package adminauth

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

const (
	// SessionCookieName 是管理台会话 Cookie 名。
	SessionCookieName = "wpbot_admin"
	// CSRFHeader 是写操作必须携带的 CSRF 头。
	CSRFHeader = "X-CSRF-Token"

	// MinPasswordLength 是管理口令最小长度。
	MinPasswordLength = 12
	// MaxPasswordLength 防止超长口令拖慢 PBKDF2。
	MaxPasswordLength = 256
	// DefaultSessionTTL 是会话有效期。
	DefaultSessionTTL = 12 * time.Hour
	// DefaultIterations 是 PBKDF2 迭代次数（OWASP 2024 建议级别）。
	DefaultIterations = 600_000

	saltBytes             = 16
	keyBytes              = 32
	tokenBytes            = 32
	csrfBytes             = 32
	maxAttempts           = 10
	attemptWindowDuration = 5 * time.Minute
)

// 哨兵错误。
var (
	// ErrInvalidCredentials 表示用户名或口令错误（不区分具体原因）。
	ErrInvalidCredentials = errors.New("adminauth: invalid credentials")
	// ErrTooManyAttempts 表示登录尝试过于频繁。
	ErrTooManyAttempts = errors.New("adminauth: too many login attempts")
	// ErrWeakPassword 表示口令不满足长度要求。
	ErrWeakPassword = errors.New("adminauth: password too short")
	// ErrUnauthenticated 表示没有有效会话。
	ErrUnauthenticated = errors.New("adminauth: not authenticated")
	// ErrCSRF 表示 CSRF token 不匹配。
	ErrCSRF = errors.New("adminauth: invalid csrf token")
)

// Options 是 Service 的构造参数。
type Options struct {
	Store *store.Store
	// SecureCookies 控制 Cookie 的 Secure 属性：生产（经 HTTPS 反代）必须为 true。
	SecureCookies bool
	// SessionTTL 为 0 时使用 DefaultSessionTTL。
	SessionTTL time.Duration
	// Iterations 为 0 时使用 DefaultIterations（测试可降低以加快用例）。
	Iterations int
	// Now 可注入时钟（测试用）。
	Now func() time.Time
}

// Service 管理口令、会话与登录限流。
type Service struct {
	store         *store.Store
	secureCookies bool
	ttl           time.Duration
	iterations    int
	now           func() time.Time

	attempts map[string]*attemptWindow
}

type attemptWindow struct {
	count int
	start time.Time
}

// New 构造管理台认证服务。
func New(opts Options) (*Service, error) {
	if opts.Store == nil {
		return nil, errors.New("adminauth: store is required")
	}
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = DefaultSessionTTL
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Iterations <= 0 {
		opts.Iterations = DefaultIterations
	}
	return &Service{
		store:         opts.Store,
		secureCookies: opts.SecureCookies,
		ttl:           opts.SessionTTL,
		iterations:    opts.Iterations,
		now:           opts.Now,
		attempts:      make(map[string]*attemptWindow),
	}, nil
}

// HashPassword 生成 PBKDF2-SHA256 派生值（默认迭代次数）。
func HashPassword(password string) (hashHex, saltHex string, iterations int, err error) {
	return hashPassword(password, DefaultIterations)
}

// hashPassword 按指定迭代次数派生口令（测试可传较小值）。
func hashPassword(password string, iterations int) (hashHex, saltHex string, used int, err error) {
	if len(password) < MinPasswordLength {
		return "", "", 0, ErrWeakPassword
	}
	if len(password) > MaxPasswordLength {
		return "", "", 0, errors.New("adminauth: password too long")
	}
	if iterations <= 0 {
		iterations = DefaultIterations
	}
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", "", 0, fmt.Errorf("adminauth: generate salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, keyBytes)
	if err != nil {
		return "", "", 0, fmt.Errorf("adminauth: derive key: %w", err)
	}
	return hex.EncodeToString(key), hex.EncodeToString(salt), iterations, nil
}

// dummyCredential 用于用户不存在时的等价计算（全零盐/哈希，永不匹配）。
var dummyCredential = store.AdminCredential{
	PasswordHash: "0000000000000000000000000000000000000000000000000000000000000000",
	Salt:         "00000000000000000000000000000000",
	Iterations:   DefaultIterations,
}

// verifyPassword 校验口令；任何格式问题都按失败处理。
func verifyPassword(cred store.AdminCredential, password string) bool {
	if cred.Iterations <= 0 || cred.Salt == "" || cred.PasswordHash == "" {
		return false
	}
	salt, err := hex.DecodeString(cred.Salt)
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(cred.PasswordHash)
	if err != nil {
		return false
	}
	actual, err := pbkdf2.Key(sha256.New, password, salt, cred.Iterations, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(expected, actual) == 1
}

// SetPassword 设置或重置指定用户的管理口令，并强制该用户所有会话下线。
func (s *Service) SetPassword(ctx context.Context, userID int64, password string) error {
	hash, salt, iterations, err := hashPassword(password, s.iterations)
	if err != nil {
		return err
	}
	if err := s.store.SaveAdminCredential(ctx, store.AdminCredential{
		UserID: userID, PasswordHash: hash, Salt: salt, Iterations: iterations,
	}); err != nil {
		return err
	}
	return s.store.DeleteAdminSessionsByUserID(ctx, userID)
}

// HasCredential 报告是否已有管理口令（用于登录页提示）。
func (s *Service) HasCredential(ctx context.Context) (bool, error) {
	count, err := s.store.CountAdminCredentials(ctx)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// Login 校验口令并创建会话；失败按 IP+显示名限流。
func (s *Service) Login(ctx context.Context, displayName, password, sourceIP string) (store.AdminSession, string, error) {
	key := sourceIP + "|" + displayName
	if !s.allowAttempt(key) {
		return store.AdminSession{}, "", ErrTooManyAttempts
	}

	cred, err := s.store.GetAdminCredentialByName(ctx, displayName)
	if err != nil {
		// 不存在与显示名歧义都按凭据无效返回，避免枚举账号；
		// 仍执行一次等价 PBKDF2，避免用响应时间区分「用户不存在」与「口令错误」。
		_ = verifyPassword(dummyCredential, password)
		return store.AdminSession{}, "", ErrInvalidCredentials
	}
	if !verifyPassword(cred, password) {
		return store.AdminSession{}, "", ErrInvalidCredentials
	}
	s.resetAttempts(key)

	token := randomHex(tokenBytes)
	session, err := s.store.CreateAdminSession(ctx, cred.UserID,
		hashToken(token), randomHex(csrfBytes),
		s.now().UTC().Add(s.ttl).Format("2006-01-02T15:04:05.000Z"))
	if err != nil {
		return store.AdminSession{}, "", err
	}
	_, _ = s.store.DeleteExpiredAdminSessions(ctx, s.now().UTC().Format("2006-01-02T15:04:05.000Z"))
	return session, token, nil
}

// Authenticate 校验 Cookie token 并返回会话；过期或不存在返回 ErrUnauthenticated。
func (s *Service) Authenticate(ctx context.Context, token string) (store.AdminSession, error) {
	if token == "" {
		return store.AdminSession{}, ErrUnauthenticated
	}
	session, err := s.store.GetAdminSession(ctx, hashToken(token),
		s.now().UTC().Format("2006-01-02T15:04:05.000Z"))
	if err != nil {
		if errors.Is(err, store.ErrAdminSessionNotFound) {
			return store.AdminSession{}, ErrUnauthenticated
		}
		return store.AdminSession{}, err
	}
	_ = s.store.TouchAdminSession(ctx, session.ID)
	return session, nil
}

// Logout 删除会话。
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.store.DeleteAdminSession(ctx, hashToken(token))
}

// CheckCSRF 常量时间比较 CSRF token。
func CheckCSRF(session store.AdminSession, provided string) error {
	if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(session.CSRF)) != 1 {
		return ErrCSRF
	}
	return nil
}

// SecureCookies 报告 Cookie 是否带 Secure（HTTPS 反代部署时必须为 true）。
func (s *Service) SecureCookies() bool { return s.secureCookies }

// SessionMaxAge 返回 Cookie Max-Age 秒数。
func (s *Service) SessionMaxAge() int { return int(s.ttl.Seconds()) }

// allowAttempt 以固定窗口限制登录尝试；窗口内超限返回 false。
func (s *Service) allowAttempt(key string) bool {
	now := s.now()
	window, ok := s.attempts[key]
	if !ok || now.Sub(window.start) >= attemptWindowDuration {
		s.attempts[key] = &attemptWindow{count: 1, start: now}
		return true
	}
	window.count++
	return window.count <= maxAttempts
}

func (s *Service) resetAttempts(key string) { delete(s.attempts, key) }

// hashToken 计算会话 token 的 SHA-256 十六进制值。
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// randomHex 生成 n 字节随机数的十六进制串。
func randomHex(n int) string {
	buffer := make([]byte, n)
	if _, err := rand.Read(buffer); err != nil {
		panic("adminauth: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(buffer)
}
