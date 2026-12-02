package relay

import (
	"context"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func sampleComment() wpclient.Comment {
	return wpclient.Comment{
		ID: 456, PostID: 11, PostTitle: "季度更新", AuthorName: "访客A",
		AuthorEmailMasked: "a***@example.com", Content: "请问这句话是什么意思？",
		Status: "hold", DateGMT: "2026-11-29T03:00:00Z", SiteTimezone: "Asia/Shanghai",
	}
}

func TestCommentsList(t *testing.T) {
	f := newFixture(t)
	f.fake.comments = wpclient.CommentList{
		Items:      []wpclient.Comment{sampleComment()},
		Pagination: wpclient.Pagination{Page: 1, PerPage: 5, Total: 1, TotalPages: 1},
	}
	reply := f.processor.Handle(context.Background(), f.inbound("c1", "待审评论"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	text := strings.Join(reply.Segments, "")
	if !strings.Contains(text, "待审核评论") || !strings.Contains(text, "访客A") {
		t.Fatalf("reply = %q", text)
	}
}

func TestCommentDetail(t *testing.T) {
	f := newFixture(t)
	f.fake.comment = sampleComment()
	reply := f.processor.Handle(context.Background(), f.inbound("c1", "评论 456"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	text := strings.Join(reply.Segments, "")
	if !strings.Contains(text, "评论 #456") || !strings.Contains(text, "待审核") {
		t.Fatalf("reply = %q", text)
	}
}

func TestCommentApproveProposalAndConfirm(t *testing.T) {
	f := newFixture(t)
	f.fake.comment = sampleComment()

	proposal := f.processor.Handle(context.Background(), f.inbound("c1", "批准 456"))
	if proposal.ErrorCode != "" {
		t.Fatalf("proposal ErrorCode = %q", proposal.ErrorCode)
	}
	text := strings.Join(proposal.Segments, "\n")
	if !strings.Contains(text, "将要批准") || !strings.Contains(text, "确认码") {
		t.Fatalf("proposal = %q", text)
	}
	code := pendingCode(t, proposal)

	accept := f.processor.Handle(context.Background(), f.inbound("c2", "确认 "+code))
	if accept.ErrorCode != "" {
		t.Fatalf("confirm ErrorCode = %q", accept.ErrorCode)
	}
	var action, payload string
	if err := f.store.DB().QueryRow(
		`SELECT action, payload_json FROM tasks ORDER BY id DESC LIMIT 1`).Scan(&action, &payload); err != nil {
		t.Fatalf("load task: %v", err)
	}
	if action != "comment.approve" || !strings.Contains(payload, `"comment_id":456`) {
		t.Fatalf("task = %s %s", action, payload)
	}
}

func TestCommentProposalPrecheck(t *testing.T) {
	f := newFixture(t)
	comment := sampleComment()
	comment.Status = "approve"
	f.fake.comment = comment

	reply := f.processor.Handle(context.Background(), f.inbound("c1", "批准 456"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(strings.Join(reply.Segments, ""), "已经处于批准状态") {
		t.Fatalf("reply = %+v", reply)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM confirmations`) != 0 {
		t.Fatal("no confirmation should be created for precheck")
	}
}

func TestExecutorModerateComment(t *testing.T) {
	f := newFixture(t)
	f.fake.moderate = wpclient.CommentStatusResult{ID: 456, Status: "spam", Changed: true}

	task, created, err := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID,
		Action:         "comment.spam",
		PayloadJSON:    `{"comment_id":456,"action":"spam"}`,
		PayloadHash:    "hash-comment",
		IdempotencyKey: "cf_comment_key",
		MaxAttempts:    3,
	})
	if err != nil || !created {
		t.Fatalf("CreateTask() = (%+v, %t, %v)", task, created, err)
	}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, discardLogger(), func(string, string, string, string) (WPClient, error) {
		return f.fake, nil
	})
	result, err := executor.Execute(context.Background(), task)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(result, `"status":"spam"`) {
		t.Fatalf("result = %q", result)
	}
	if f.fake.lastModerateID != 456 || f.fake.lastModerateAction != wpclient.CommentSpam {
		t.Fatalf("moderate call = %d/%s", f.fake.lastModerateID, f.fake.lastModerateAction)
	}
	if countRows(t, f.store, `SELECT COUNT(*) FROM audit_events WHERE event_type = 'task.succeeded'`) != 1 {
		t.Fatal("expected task.succeeded audit event")
	}
}
