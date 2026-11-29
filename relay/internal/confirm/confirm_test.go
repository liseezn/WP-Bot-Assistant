package confirm

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

type fixture struct {
	store     *store.Store
	service   *Service
	user      store.User
	principal store.Principal
	site      store.Site
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	cfg := config.Config{
		AppEnv:          config.EnvTest,
		DatabasePath:    filepath.Join(t.TempDir(), "wpbot.db"),
		DBBusyTimeoutMS: 5000,
	}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "确认测试")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	account, err := st.EnsureChannelAccount(ctx, "ilink", "default")
	if err != nil {
		t.Fatalf("EnsureChannelAccount() error = %v", err)
	}
	principal, err := st.BindPrincipal(ctx, account.ID, "wx_confirm", user.ID)
	if err != nil {
		t.Fatalf("BindPrincipal() error = %v", err)
	}
	site, err := st.CreateSite(ctx, store.CreateSiteInput{
		URL: "https://example.com", Name: "示例站", Status: store.SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite() error = %v", err)
	}
	return &fixture{
		store: st, service: NewService(st, 300*time.Second),
		user: user, principal: principal, site: site,
	}
}

func (f *fixture) propose(t *testing.T, payload string) store.Confirmation {
	t.Helper()
	hash, err := HashPayload("post.publish", "post", "11", payload)
	if err != nil {
		t.Fatalf("HashPayload() error = %v", err)
	}
	confirmation, err := f.service.Propose(context.Background(), Proposal{
		PrincipalID: f.principal.ID, RelayUserID: f.user.ID, SiteID: f.site.ID,
		ActionType: "post.publish", TargetType: "post", TargetID: "11",
		PayloadJSON: payload, Summary: "将要发布\n文章：季度更新",
		IdempotencyKey: TaskIdempotencyKey(f.principal.ID, f.site.ID, "post.publish", hash),
	})
	if err != nil {
		t.Fatalf("Propose() error = %v", err)
	}
	return confirmation
}

func (f *fixture) consumeInput(t *testing.T, confirmation store.Confirmation) ConsumeInput {
	t.Helper()
	hash, err := HashPayload(confirmation.ActionType, confirmation.TargetType,
		confirmation.TargetID, confirmation.PayloadJSON)
	if err != nil {
		t.Fatalf("HashPayload() error = %v", err)
	}
	return ConsumeInput{
		ConfirmationID: confirmation.ID,
		PrincipalID:    f.principal.ID,
		SiteID:         f.site.ID,
		PayloadHash:    hash,
		Task: store.CreateTaskInput{
			SiteID: f.site.ID, UserID: f.user.ID,
			Action:         confirmation.ActionType,
			PayloadJSON:    confirmation.PayloadJSON,
			PayloadHash:    confirmation.CanonicalPayloadHash,
			IdempotencyKey: confirmation.IdempotencyKey,
			MaxAttempts:    3,
		},
	}
}

func TestHashPayload(t *testing.T) {
	a, err := HashPayload("post.publish", "post", "11", `{"post_id":11,"status":"publish"}`)
	if err != nil {
		t.Fatalf("HashPayload() error = %v", err)
	}
	b, _ := HashPayload("post.publish", "post", "11", `{"status":"publish","post_id":11}`)
	if a != b {
		t.Fatal("hash must be stable regardless of JSON key order")
	}
	c, _ := HashPayload("post.publish", "post", "11", `{"post_id":11,"status":"future"}`)
	if a == c {
		t.Fatal("different payload must produce different hash")
	}
	if _, err := HashPayload("post.publish", "post", "11", `{`); err == nil {
		t.Fatal("invalid JSON must fail")
	}
	if len(a) != 64 {
		t.Fatalf("hash length = %d, want 64", len(a))
	}
}

func TestTaskIdempotencyKey(t *testing.T) {
	key1 := TaskIdempotencyKey(1, 2, "post.publish", "abc")
	key2 := TaskIdempotencyKey(1, 2, "post.publish", "abc")
	key3 := TaskIdempotencyKey(1, 2, "post.trash", "abc")
	if key1 != key2 {
		t.Fatal("idempotency key must be stable")
	}
	if key1 == key3 {
		t.Fatal("different actions must produce different keys")
	}
	if len(key1) != 35 || key1[:3] != "cf_" {
		t.Fatalf("key = %q", key1)
	}
}

func TestNewCode(t *testing.T) {
	seen := make(map[string]bool, 100)
	for i := 0; i < 100; i++ {
		code, err := NewCode()
		if err != nil {
			t.Fatalf("NewCode() error = %v", err)
		}
		if len(code) != CodeDigits {
			t.Fatalf("code = %q, want %d digits", code, CodeDigits)
		}
		n, err := strconv.Atoi(code)
		if err != nil || n < 100000 {
			t.Fatalf("code = %q out of range", code)
		}
		seen[code] = true
	}
	if len(seen) < 90 {
		t.Fatalf("codes are not random enough: %d unique of 100", len(seen))
	}
}

func TestProposeAndFind(t *testing.T) {
	f := newFixture(t)
	confirmation := f.propose(t, `{"post_id":11,"status":"publish"}`)

	if confirmation.Status != store.ConfirmationStatusPendingConfirmation {
		t.Fatalf("status = %q", confirmation.Status)
	}
	if len(confirmation.ConfirmationCode) != CodeDigits {
		t.Fatalf("code = %q", confirmation.ConfirmationCode)
	}
	if confirmation.PayloadJSON == "" {
		t.Fatal("payload_json is empty")
	}

	pending, err := f.service.ListPending(context.Background(), f.principal.ID, f.site.ID)
	if err != nil || len(pending) != 1 {
		t.Fatalf("ListPending() = (%d, %v)", len(pending), err)
	}
	found, ok, err := f.service.FindPendingByCode(context.Background(),
		f.principal.ID, f.site.ID, confirmation.ConfirmationCode)
	if err != nil || !ok {
		t.Fatalf("FindPendingByCode() = (%v, %v)", ok, err)
	}
	if found.ID != confirmation.ID {
		t.Fatalf("found id = %d, want %d", found.ID, confirmation.ID)
	}
	if _, ok, _ := f.service.FindPendingByCode(context.Background(),
		f.principal.ID, f.site.ID, "000000"); ok {
		t.Fatal("unknown code should not be found")
	}
}

func TestConsumeCreatesTaskOnce(t *testing.T) {
	f := newFixture(t)
	confirmation := f.propose(t, `{"post_id":11,"status":"publish"}`)
	input := f.consumeInput(t, confirmation)

	task, err := f.service.Consume(context.Background(), input)
	if err != nil {
		t.Fatalf("Consume() error = %v", err)
	}
	if task.Action != "post.publish" || task.Status != store.TaskStatusQueued {
		t.Fatalf("task = %+v", task)
	}
	if task.ConfirmationID == nil || *task.ConfirmationID != confirmation.ID {
		t.Fatalf("task confirmation_id = %v", task.ConfirmationID)
	}

	updated, ok, err := f.service.FindPendingByCode(context.Background(),
		f.principal.ID, f.site.ID, confirmation.ConfirmationCode)
	if err != nil || ok {
		t.Fatalf("consumed confirmation still pending: %v %v", updated, err)
	}

	if _, err := f.service.Consume(context.Background(), input); !errors.Is(err, store.ErrConfirmationConsumed) {
		t.Fatalf("second Consume() error = %v, want ErrConfirmationConsumed", err)
	}
}

func TestConsumeExpired(t *testing.T) {
	f := newFixture(t)
	f.service.SetTTL(time.Second)
	confirmation := f.propose(t, `{"post_id":11,"status":"publish"}`)
	input := f.consumeInput(t, confirmation)

	f.service.Now = func() time.Time { return time.Now().Add(2 * time.Second) }
	if _, err := f.service.Consume(context.Background(), input); !errors.Is(err, store.ErrConfirmationExpired) {
		t.Fatalf("Consume() error = %v, want ErrConfirmationExpired", err)
	}
	var status string
	if err := f.store.DB().QueryRow(`SELECT status FROM confirmations WHERE id = ?`,
		confirmation.ID).Scan(&status); err != nil {
		t.Fatalf("load confirmation: %v", err)
	}
	if status != store.ConfirmationStatusExpired {
		t.Fatalf("status = %q, want expired", status)
	}
}

func TestConsumePayloadMismatch(t *testing.T) {
	f := newFixture(t)
	confirmation := f.propose(t, `{"post_id":11,"status":"publish"}`)
	input := f.consumeInput(t, confirmation)
	input.PayloadHash = "deadbeef"

	if _, err := f.service.Consume(context.Background(), input); !errors.Is(err, store.ErrConfirmationMismatch) {
		t.Fatalf("Consume() error = %v, want ErrConfirmationMismatch", err)
	}
	pending, _ := f.service.ListPending(context.Background(), f.principal.ID, f.site.ID)
	if len(pending) != 1 {
		t.Fatalf("pending = %d, want 1 (must not consume on mismatch)", len(pending))
	}
}

func TestCancelAndExpire(t *testing.T) {
	f := newFixture(t)
	first := f.propose(t, `{"post_id":11,"status":"publish"}`)
	if err := f.service.Cancel(context.Background(), first.ID); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	var status string
	if err := f.store.DB().QueryRow(`SELECT status FROM confirmations WHERE id = ?`,
		first.ID).Scan(&status); err != nil {
		t.Fatalf("load confirmation: %v", err)
	}
	if status != store.ConfirmationStatusCancelled {
		t.Fatalf("status = %q, want cancelled", status)
	}
	if _, err := f.service.Consume(context.Background(), f.consumeInput(t, first)); err == nil {
		t.Fatal("consuming cancelled confirmation must fail")
	}

	// 过期清理：把 TTL 调成 1s 后再创建第二条确认，随后把时钟拨后 2s。
	f.service.SetTTL(time.Second)
	second := f.propose(t, `{"post_id":12}`)
	f.service.Now = func() time.Time { return time.Now().Add(2 * time.Second) }
	count, err := f.service.Expire(context.Background())
	if err != nil {
		t.Fatalf("Expire() error = %v", err)
	}
	if count < 1 {
		t.Fatalf("expired = %d, want >= 1", count)
	}
	var secondStatus string
	if err := f.store.DB().QueryRow(`SELECT status FROM confirmations WHERE id = ?`,
		second.ID).Scan(&secondStatus); err != nil {
		t.Fatalf("load confirmation: %v", err)
	}
	if secondStatus != store.ConfirmationStatusExpired {
		t.Fatalf("status = %q, want expired", secondStatus)
	}
}
