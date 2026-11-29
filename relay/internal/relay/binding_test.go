package relay

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/bindingcode"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// createBindingCode 在测试库里为用户生成一张绑定码，返回带分组的明文。
func createBindingCode(t *testing.T, f *fixture, userID int64, offset time.Duration) string {
	t.Helper()
	raw, err := bindingcode.Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	_, err = f.store.CreateBindingCode(context.Background(), store.CreateBindingCodeInput{
		UserID:    userID,
		CodeHash:  bindingcode.Hash(raw),
		CreatedBy: "cli",
		ExpiresAt: store.FormatTimestamp(f.processor.now().Add(offset)),
	})
	if err != nil {
		t.Fatalf("CreateBindingCode() error = %v", err)
	}
	return bindingcode.Format(raw)
}

func unboundInbound(externalID, messageID, text string) Inbound {
	return Inbound{ExternalUserID: externalID, ExternalMessageID: messageID, Text: text}
}

func TestBindGuidance(t *testing.T) {
	f := newFixture(t)
	reply := f.processor.Handle(context.Background(), unboundInbound("wx_guidance", "m1", "绑定"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	text := replyText(reply)
	if !strings.Contains(text, "绑定说明") || !strings.Contains(text, "绑定 <码>") {
		t.Fatalf("reply = %q", text)
	}
}

func TestBindSucceedsWithOneTimeCode(t *testing.T) {
	f := newFixture(t)
	code := createBindingCode(t, f, f.user.ID, 10*time.Minute)

	reply := f.processor.Handle(context.Background(), unboundInbound("wx_new_1", "m1", "绑定 "+code))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(replyText(reply), "绑定成功") {
		t.Fatalf("reply = %q", replyText(reply))
	}

	principal, found, err := f.store.FindPrincipal(context.Background(), f.account.ID, "wx_new_1")
	if err != nil || !found {
		t.Fatalf("principal found=%t err=%v", found, err)
	}
	if principal.Status != store.PrincipalStatusActive || principal.UserID != f.user.ID {
		t.Fatalf("principal = %+v", principal)
	}
	if countAudit(t, f.store, "binding.created", store.AuditResultSuccess) != 1 {
		t.Fatal("expected exactly one binding.created audit event")
	}

	// 绑定后立刻可以用命令。
	after := f.processor.Handle(context.Background(), unboundInbound("wx_new_1", "m2", "帮助"))
	if after.ErrorCode != "" || !strings.Contains(replyText(after), "支持的命令") {
		t.Fatalf("after bind reply = %+v", after)
	}
	if !strings.Contains(replyText(after), "解绑") {
		t.Fatalf("help should list binding commands: %q", replyText(after))
	}
}

func TestBindRejectsBadCodes(t *testing.T) {
	t.Run("malformed", func(t *testing.T) {
		f := newFixture(t)
		reply := f.processor.Handle(context.Background(), unboundInbound("wx_bad", "m1", "绑定 ZZZZ"))
		if reply.ErrorCode != "AUTH_BINDING_CODE_INVALID" {
			t.Fatalf("ErrorCode = %q", reply.ErrorCode)
		}
		if countAudit(t, f.store, "message.rejected", store.AuditResultDenied) != 1 {
			t.Fatal("expected message.rejected audit event")
		}
	})

	t.Run("unknown", func(t *testing.T) {
		f := newFixture(t)
		reply := f.processor.Handle(context.Background(), unboundInbound("wx_bad", "m1", "绑定 ZZZZ-ZZZZ"))
		if reply.ErrorCode != "AUTH_BINDING_CODE_INVALID" {
			t.Fatalf("ErrorCode = %q", reply.ErrorCode)
		}
	})

	t.Run("expired", func(t *testing.T) {
		f := newFixture(t)
		code := createBindingCode(t, f, f.user.ID, -time.Minute)
		reply := f.processor.Handle(context.Background(), unboundInbound("wx_expired", "m1", "绑定 "+code))
		if reply.ErrorCode != "AUTH_BINDING_CODE_EXPIRED" {
			t.Fatalf("ErrorCode = %q", reply.ErrorCode)
		}
	})

	t.Run("consumed", func(t *testing.T) {
		f := newFixture(t)
		code := createBindingCode(t, f, f.user.ID, 10*time.Minute)
		first := f.processor.Handle(context.Background(), unboundInbound("wx_first", "m1", "绑定 "+code))
		if first.ErrorCode != "" {
			t.Fatalf("first bind ErrorCode = %q", first.ErrorCode)
		}
		second := f.processor.Handle(context.Background(), unboundInbound("wx_second", "m2", "绑定 "+code))
		if second.ErrorCode != "AUTH_BINDING_CODE_CONSUMED" {
			t.Fatalf("second bind ErrorCode = %q", second.ErrorCode)
		}
	})

	t.Run("already bound", func(t *testing.T) {
		f := newFixture(t)
		code := createBindingCode(t, f, f.user.ID, 10*time.Minute)
		reply := f.processor.Handle(context.Background(), f.inbound("m1", "绑定 "+code))
		if reply.ErrorCode != "" || !strings.Contains(replyText(reply), "已绑定") {
			t.Fatalf("reply = %+v", reply)
		}
		if countAudit(t, f.store, "message.rejected", store.AuditResultDenied) != 1 {
			t.Fatal("expected message.rejected audit event")
		}
	})

	t.Run("bound to another user", func(t *testing.T) {
		f := newFixture(t)
		other, err := f.store.CreateUser(context.Background(), "另一个用户")
		if err != nil {
			t.Fatalf("CreateUser() error = %v", err)
		}
		// wx_other 曾绑定到另一个用户并已解绑；此时用 f.user 的绑定码尝试改绑，
		// 必须拒绝而不是静默接管（账号接管风险）。
		if _, err := f.store.BindPrincipal(context.Background(), f.account.ID, "wx_other", other.ID); err != nil {
			t.Fatalf("BindPrincipal() error = %v", err)
		}
		if _, _, err := f.store.RevokePrincipal(context.Background(), f.account.ID, "wx_other"); err != nil {
			t.Fatalf("RevokePrincipal() error = %v", err)
		}
		code := createBindingCode(t, f, f.user.ID, 10*time.Minute)
		reply := f.processor.Handle(context.Background(), unboundInbound("wx_other", "m1", "绑定 "+code))
		if reply.ErrorCode != "" || !strings.Contains(replyText(reply), "已绑定其他账号") {
			t.Fatalf("reply = %+v", reply)
		}
	})
}

func TestUnbindRevokesAccess(t *testing.T) {
	f := newFixture(t)

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "解绑"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(replyText(reply), "已解绑") {
		t.Fatalf("reply = %q", replyText(reply))
	}
	if countAudit(t, f.store, "binding.revoked", store.AuditResultSuccess) != 1 {
		t.Fatal("expected binding.revoked audit event")
	}

	after := f.processor.Handle(context.Background(), f.inbound("m2", "帮助"))
	if after.ErrorCode != "AUTH_PRINCIPAL_REVOKED" {
		t.Fatalf("ErrorCode = %q, want AUTH_PRINCIPAL_REVOKED", after.ErrorCode)
	}
	if !strings.Contains(replyText(after), "绑定") {
		t.Fatalf("revoked reply should explain how to rebind: %q", replyText(after))
	}
	if f.fake.calls != 0 {
		t.Fatalf("WordPress calls = %d, want 0", f.fake.calls)
	}

	// 解绑后可以用新绑定码恢复。
	code := createBindingCode(t, f, f.user.ID, 10*time.Minute)
	rebind := f.processor.Handle(context.Background(), f.inbound("m3", "绑定 "+code))
	if rebind.ErrorCode != "" || !strings.Contains(replyText(rebind), "绑定成功") {
		t.Fatalf("rebind reply = %+v", rebind)
	}
}

func TestBindRateLimited(t *testing.T) {
	f := newFixtureWith(t, []func(*config.Config){func(cfg *config.Config) {
		cfg.RateLimitPerMinute = 1
	}}, nil)

	first := f.processor.Handle(context.Background(), unboundInbound("wx_flood", "m1", "绑定 ZZZZ-ZZZZ"))
	if first.ErrorCode != "AUTH_BINDING_CODE_INVALID" {
		t.Fatalf("first ErrorCode = %q", first.ErrorCode)
	}
	second := f.processor.Handle(context.Background(), unboundInbound("wx_flood", "m2", "绑定 ZZZZ-ZZZZ"))
	if second.ErrorCode != "RATE_LIMITED" {
		t.Fatalf("second ErrorCode = %q, want RATE_LIMITED", second.ErrorCode)
	}
}
