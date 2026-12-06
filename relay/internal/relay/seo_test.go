package relay

import (
	"context"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func TestParseSEOCommand(t *testing.T) {
	cmd := parseCommand("seo 66")
	if cmd.kind != cmdSEO || cmd.postID != 66 {
		t.Fatalf("cmd = %+v", cmd)
	}
	if got := parseCommand("优化 66"); got.kind != cmdSEO || got.postID != 66 {
		t.Fatalf("优化 = %+v", got)
	}
}

func TestParseSEOFields(t *testing.T) {
	fields, err := parseSEOFields("```json\n{\"seo_title\":\"标题\",\"seo_description\":\"描述\",\"focus_keyword\":\"关键词\"}\n```")
	if err != nil {
		t.Fatalf("parseSEOFields error = %v", err)
	}
	if fields.seoTitle != "标题" || fields.seoDescription != "描述" || fields.focusKeyword != "关键词" {
		t.Fatalf("fields = %+v", fields)
	}
	if _, err := parseSEOFields("not json"); err == nil {
		t.Fatal("want error for non-json")
	}
}

func TestHandleSEO(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 66, Title: "标题", Status: "draft"}, Content: "<p>正文</p>"}
	provider.Responses = []string{`{"seo_title":"SEO标题","seo_description":"SEO描述","focus_keyword":"关键词"}`}

	reply := f.processor.Handle(context.Background(), f.inbound("s1", "seo 66"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if f.fake.lastSEOID != 66 || f.fake.lastSEOReq.Title != "SEO标题" {
		t.Fatalf("seo req = %+v id=%d", f.fake.lastSEOReq, f.fake.lastSEOID)
	}
	if !strings.Contains(strings.Join(reply.Segments, ""), "SEO 已写入") {
		t.Fatalf("reply text = %q", strings.Join(reply.Segments, ""))
	}
	if countAudit(t, f.store, "seo.updated", store.AuditResultSuccess) != 1 {
		t.Fatal("seo.updated audit missing")
	}
}

func TestSEOCommandOnPublishedRequiresConfirmation(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 66, Title: "已发布", Status: "publish"}, Content: "<p>x</p>"}
	provider.Responses = []string{`{"seo_title":"标题","seo_description":"描述","focus_keyword":"关键词"}`}
	reply := f.processor.Handle(context.Background(), f.inbound("s1", "seo 66"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if pendingConfirmations(t, f) != 1 {
		t.Fatalf("pending = %d, want 1", pendingConfirmations(t, f))
	}
	if f.fake.lastSEOID != 0 {
		t.Fatalf("seo executed directly on published post")
	}
}

func TestSEOCommandOnDraftExecutesDirectly(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 66, Title: "草稿", Status: "draft"}, Content: "<p>x</p>"}
	provider.Responses = []string{`{"seo_title":"标题","seo_description":"描述","focus_keyword":"关键词"}`}
	reply := f.processor.Handle(context.Background(), f.inbound("s2", "seo 66"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if f.fake.lastSEOID != 66 {
		t.Fatalf("seo = %d, want 66", f.fake.lastSEOID)
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatalf("pending = %d, want 0", pendingConfirmations(t, f))
	}
}
