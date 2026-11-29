package adminauth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

const testSetupKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func openAuthStore(t *testing.T) *store.Store {
	t.Helper()
	cfg := config.Config{
		AppEnv: config.EnvTest, DatabasePath: filepath.Join(t.TempDir(), "wpbot.db"), DBBusyTimeoutMS: 5000,
	}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	return st
}

func newAuthService(t *testing.T, st *store.Store, now *time.Time) *Service {
	t.Helper()
	service, err := New(Options{
		Store:      st,
		Iterations: 1000,
		Now:        func() time.Time { return *now },
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return service
}

func TestHashPasswordAndVerify(t *testing.T) {
	hash, salt, iterations, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if len(hash) != 64 || len(salt) != 32 || iterations != DefaultIterations {
		t.Fatalf("hash=%d salt=%d iter=%d", len(hash), len(salt), iterations)
	}
	cred := store.AdminCredential{PasswordHash: hash, Salt: salt, Iterations: iterations}
	if !verifyPassword(cred, "correct horse battery") {
		t.Fatal("correct password must verify")
	}
	if verifyPassword(cred, "wrong password value") {
		t.Fatal("wrong password must fail")
	}
	if _, _, _, err := HashPassword("short"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("short password error = %v", err)
	}
}

func TestLoginAndSessionLifecycle(t *testing.T) {
	st := openAuthStore(t)
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	service := newAuthService(t, st, &now)
	ctx := context.Background()

	user, err := st.CreateUser(ctx, "管理员")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if err := service.SetPassword(ctx, user.ID, "test-password-123"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	if has, err := service.HasCredential(ctx); err != nil || !has {
		t.Fatalf("HasCredential() = %t, %v", has, err)
	}

	if _, _, err := service.Login(ctx, "管理员", "wrong-password-123", "1.2.3.4"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password error = %v", err)
	}
	if _, _, err := service.Login(ctx, "不存在", "whatever-password", "1.2.3.4"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown user error = %v", err)
	}

	session, token, err := service.Login(ctx, "管理员", "test-password-123", "1.2.3.4")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if token == "" || session.CSRF == "" || session.UserID != user.ID {
		t.Fatalf("session = %+v token=%q", session, token)
	}
	authenticated, err := service.Authenticate(ctx, token)
	if err != nil || authenticated.CSRF != session.CSRF {
		t.Fatalf("Authenticate() = %+v, %v", authenticated, err)
	}
	if err := CheckCSRF(authenticated, session.CSRF); err != nil {
		t.Fatalf("CheckCSRF() error = %v", err)
	}
	if err := CheckCSRF(authenticated, "bad"); !errors.Is(err, ErrCSRF) {
		t.Fatalf("bad CSRF error = %v", err)
	}

	// 改密后旧会话必须失效。
	if err := service.SetPassword(ctx, user.ID, "another-password-456"); err != nil {
		t.Fatalf("SetPassword(second) error = %v", err)
	}
	if _, err := service.Authenticate(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("session after password change error = %v", err)
	}
}

func TestSessionExpiry(t *testing.T) {
	st := openAuthStore(t)
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	service := newAuthService(t, st, &now)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "管理员")
	if err := service.SetPassword(ctx, user.ID, "test-password-123"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	_, token, err := service.Login(ctx, "管理员", "test-password-123", "1.2.3.4")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	now = now.Add(DefaultSessionTTL + time.Minute)
	if _, err := service.Authenticate(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expired session error = %v", err)
	}
}

func TestLoginRateLimit(t *testing.T) {
	st := openAuthStore(t)
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	service := newAuthService(t, st, &now)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "管理员")
	if err := service.SetPassword(ctx, user.ID, "test-password-123"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	for i := 0; i < maxAttempts; i++ {
		if _, _, err := service.Login(ctx, "管理员", "wrong-password-123", "9.9.9.9"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d error = %v", i+1, err)
		}
	}
	if _, _, err := service.Login(ctx, "管理员", "test-password-123", "9.9.9.9"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("rate limited error = %v", err)
	}
	// 不同来源 IP 不受影响。
	if _, _, err := service.Login(ctx, "管理员", "test-password-123", "8.8.8.8"); err != nil {
		t.Fatalf("other IP login error = %v", err)
	}
	// 窗口过后恢复。
	now = now.Add(attemptWindowDuration + time.Second)
	if _, _, err := service.Login(ctx, "管理员", "test-password-123", "9.9.9.9"); err != nil {
		t.Fatalf("after window login error = %v", err)
	}
}
