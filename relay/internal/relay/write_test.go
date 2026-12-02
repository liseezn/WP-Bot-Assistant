package relay

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

var codePattern = regexp.MustCompile(`确认码：(\d{6})`)

func draftPost() wpclient.Post {
	return wpclient.Post{PostSummary: wpclient.PostSummary{
		ID: 11, Title: "季度更新", Status: "draft", ModifiedGMT: "2026-11-28T02:10:00Z",
	}}
}

// pendingCode 从回复里取确认码。
func pendingCode(t *testing.T, reply Reply) string {
	t.Helper()
	text := strings.Join(reply.Segments, "\n")
	match := codePattern.FindStringSubmatch(text)
	if len(match) != 2 {
		t.Fatalf("reply has no confirmation code: %q", text)
	}
	return match[1]
}

func countRows(t *testing.T, st *store.Store, query string, args ...any) int {
	t.Helper()
	var count int
	if err := st.DB().QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("count query failed: %v", err)
	}
	return count
}

func TestPublishProposalAndConfirm(t *testing.T) {
	f := newFixture(t)
	f.fake.post = draftPost()

	proposal := f.processor.Handle(context.Background(), f.inbound("w1", "发布 11"))
	if proposal.ErrorCode != "" {
		t.Fatalf("proposal ErrorCode = %q", proposal.ErrorCode)
	}
	text := strings.Join(proposal.Segments, "\n")
	if !strings.Contains(text, "将要发布") || !strings.Contains(text, "季度更新") {
		t.Fatalf("proposal text = %q", text)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM confirmations WHERE status = 'pending_confirmation'`) != 1 {
		t.Fatal("expected one pending confirmation")
	}
	if f.fake.calls != 1 { // 只读取了文章详情，没有写
		t.Fatalf("WordPress calls = %d, want 1 (read only)", f.fake.calls)
	}

	code := pendingCode(t, proposal)
	accept := f.processor.Handle(context.Background(), f.inbound("w2", "确认 "+code))
	if accept.ErrorCode != "" {
		t.Fatalf("confirm ErrorCode = %q", accept.ErrorCode)
	}
	if !strings.Contains(strings.Join(accept.Segments, ""), "已受理") {
		t.Fatalf("confirm reply = %+v", accept)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM confirmations WHERE status = 'confirmed'`) != 1 {
		t.Fatal("confirmation not consumed")
	}

	var action, status string
	var idem string
	if err := f.store.DB().QueryRow(
		`SELECT action, status, idempotency_key FROM tasks ORDER BY id DESC LIMIT 1`,
	).Scan(&action, &status, &idem); err != nil {
		t.Fatalf("load task: %v", err)
	}
	if action != "post.publish" || status != store.TaskStatusQueued {
		t.Fatalf("task = %s/%s", action, status)
	}
	if idem == "" {
		t.Fatal("task idempotency key is empty")
	}
	if f.fake.calls != 1 {
		t.Fatalf("confirm must not call WordPress, calls = %d", f.fake.calls)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM audit_events WHERE event_type = 'confirmation.consumed'`) != 1 {
		t.Fatal("expected confirmation.consumed audit event")
	}
}

func TestPublishPrecheckAlreadyPublished(t *testing.T) {
	f := newFixture(t)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 11, Title: "已发布", Status: "publish"}}
	reply := f.processor.Handle(context.Background(), f.inbound("w1", "发布 11"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(strings.Join(reply.Segments, ""), "已经是发布状态") {
		t.Fatalf("reply = %+v", reply)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM confirmations`) != 0 {
		t.Fatal("no confirmation should be created")
	}
}

func TestTrashProposalAndConfirm(t *testing.T) {
	f := newFixture(t)
	f.fake.post = draftPost()

	proposal := f.processor.Handle(context.Background(), f.inbound("w1", "删除 11"))
	if proposal.ErrorCode != "" {
		t.Fatalf("proposal ErrorCode = %q", proposal.ErrorCode)
	}
	if !strings.Contains(strings.Join(proposal.Segments, ""), "回收站") {
		t.Fatalf("proposal = %+v", proposal)
	}
	code := pendingCode(t, proposal)
	if reply := f.processor.Handle(context.Background(), f.inbound("w2", "确认 "+code)); reply.ErrorCode != "" {
		t.Fatalf("confirm ErrorCode = %q", reply.ErrorCode)
	}
	var action string
	if err := f.store.DB().QueryRow(`SELECT action FROM tasks ORDER BY id DESC LIMIT 1`).Scan(&action); err != nil {
		t.Fatalf("load task: %v", err)
	}
	if action != "post.trash" {
		t.Fatalf("action = %q, want post.trash", action)
	}
}

func TestConfirmUnknownCode(t *testing.T) {
	f := newFixture(t)
	reply := f.processor.Handle(context.Background(), f.inbound("w1", "确认 000000"))
	if reply.ErrorCode != "CONFIRM_NOT_FOUND" {
		t.Fatalf("ErrorCode = %q, want CONFIRM_NOT_FOUND", reply.ErrorCode)
	}

	f.fake.post = draftPost()
	_ = f.processor.Handle(context.Background(), f.inbound("w2", "发布 11"))
	reply = f.processor.Handle(context.Background(), f.inbound("w3", "确认 123456"))
	if reply.ErrorCode != "CONFIRM_CODE_INVALID" {
		t.Fatalf("ErrorCode = %q, want CONFIRM_CODE_INVALID", reply.ErrorCode)
	}
}

func TestConfirmAmbiguous(t *testing.T) {
	f := newFixture(t)
	f.fake.post = draftPost()
	_ = f.processor.Handle(context.Background(), f.inbound("w1", "发布 11"))
	_ = f.processor.Handle(context.Background(), f.inbound("w2", "删除 11"))

	reply := f.processor.Handle(context.Background(), f.inbound("w3", "确认"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(strings.Join(reply.Segments, ""), "2 个待确认") {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestCancelConfirmation(t *testing.T) {
	f := newFixture(t)
	f.fake.post = draftPost()
	proposal := f.processor.Handle(context.Background(), f.inbound("w1", "发布 11"))
	code := pendingCode(t, proposal)

	reply := f.processor.Handle(context.Background(), f.inbound("w2", "取消 "+code))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(strings.Join(reply.Segments, ""), "已取消") {
		t.Fatalf("reply = %+v", reply)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM confirmations WHERE status = 'cancelled'`) != 1 {
		t.Fatal("confirmation not cancelled")
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM tasks`) != 0 {
		t.Fatal("cancel must not create a task")
	}
}

func TestConfirmExpired(t *testing.T) {
	f := newFixture(t)
	f.fake.post = draftPost()

	svc := confirm.NewService(f.store, time.Second)
	processor, err := NewProcessor(Options{
		Store: f.store, Cipher: f.cipher, Config: f.processor.cfg, Logger: discardLogger(),
		ClientFactory: func(string, string, string, string) (WPClient, error) { return f.fake, nil },
		Confirmer:     svc,
		Now:           f.processor.now,
	})
	if err != nil {
		t.Fatalf("NewProcessor() error = %v", err)
	}

	proposal := processor.Handle(context.Background(), f.inbound("w1", "发布 11"))
	code := pendingCode(t, proposal)

	// 让确认服务认为已过去 2 秒（TTL=1s）。
	svc.Now = func() time.Time { return time.Now().Add(2 * time.Second) }
	reply := processor.Handle(context.Background(), f.inbound("w2", "确认 "+code))
	if reply.ErrorCode != "CONFIRM_EXPIRED" {
		t.Fatalf("ErrorCode = %q, want CONFIRM_EXPIRED", reply.ErrorCode)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM confirmations WHERE status = 'expired'`) != 1 {
		t.Fatal("expired confirmation should be marked expired")
	}
}

func TestExecutorPublish(t *testing.T) {
	f := newFixture(t)
	f.fake.publish = wpclient.Post{PostSummary: wpclient.PostSummary{
		ID: 11, Title: "季度更新", Status: "publish", ModifiedGMT: "2026-11-29T06:00:00Z",
	}}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, discardLogger(), func(string, string, string, string) (WPClient, error) {
		return f.fake, nil
	})
	task, created, err := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID,
		Action: "post.publish", PayloadJSON: `{"post_id":11,"status":"publish"}`,
		PayloadHash: "hash-exec", IdempotencyKey: "cf_test_key", MaxAttempts: 3,
	})
	if err != nil || !created {
		t.Fatalf("CreateTask() = (%+v, %t, %v)", task, created, err)
	}
	result, err := executor.Execute(context.Background(), task)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(result), &decoded); err != nil {
		t.Fatalf("result json = %q", result)
	}
	if decoded["status"] != "publish" {
		t.Fatalf("result = %v", decoded)
	}
	if f.fake.lastPublishID != 11 || f.fake.lastIdeaKey != "cf_test_key" {
		t.Fatalf("publish call id=%d key=%q", f.fake.lastPublishID, f.fake.lastIdeaKey)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM audit_events WHERE event_type = 'task.succeeded'`) != 1 {
		t.Fatal("expected task.succeeded audit event")
	}
}

func TestExecutorUnsupportedAction(t *testing.T) {
	f := newFixture(t)
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, discardLogger(), nil)
	_, err := executor.Execute(context.Background(), store.Task{ID: 1, SiteID: f.site.ID, Action: "post.unknown"})
	if err == nil {
		t.Fatal("Execute() error = nil, want error")
	}
}
