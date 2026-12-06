package relay

import (
	"context"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/tool"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// aiConfig 打开 AI 编排所需的最小配置。
func aiConfig(cfg *config.Config) {
	cfg.AIEnabled = true
	cfg.AIProvider = config.AIProviderOpenAI
	cfg.AIAPIKey = "test-api-key"
	cfg.AIModel = "test-model"
	cfg.AITimeoutMS = 5000
	cfg.AIMaxOutputTokens = 512
}

// newAIFixture 返回启用 AI 编排的测试夹具；provider 为 nil 时用空脚本的 Fake。
func newAIFixture(t *testing.T, provider ai.Provider) (*fixture, *ai.Fake) {
	t.Helper()
	fakeProvider, _ := provider.(*ai.Fake)
	if provider == nil {
		fakeProvider = &ai.Fake{}
		provider = fakeProvider
	}
	f := newFixtureWith(t, []func(*config.Config){aiConfig}, func(o *Options) {
		o.AIProvider = provider
	})
	return f, fakeProvider
}

// replyText 拼接回复分段，便于断言用户最终看到的内容。
func replyText(reply Reply) string {
	return strings.Join(reply.Segments, "\n")
}

// pendingConfirmations 返回当前待确认记录数。
func pendingConfirmations(t *testing.T, f *fixture) int {
	t.Helper()
	ctx := context.Background()
	principal, found, err := f.store.FindPrincipal(ctx, f.account.ID, f.externalID)
	if err != nil || !found {
		t.Fatalf("FindPrincipal() = %+v, %v, %v", principal, found, err)
	}
	pending, err := f.processor.confirmer.ListPending(ctx, principal.ID, f.site.ID)
	if err != nil {
		t.Fatalf("ListPending() error = %v", err)
	}
	return len(pending)
}

func TestAssistantRequiresProviderWhenEnabled(t *testing.T) {
	cfg := testConfig(t, aiConfig)
	st := openTestStore(t, cfg)
	cipher, err := secret.New(testKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}
	_, err = NewProcessor(Options{Store: st, Cipher: cipher, Config: cfg, Logger: discardLogger()})
	if err == nil {
		t.Fatal("NewProcessor() error = nil, want error when AI_ENABLED without provider")
	}
	if !strings.Contains(err.Error(), "AI_ENABLED") {
		t.Fatalf("error = %v, want mention of AI_ENABLED", err)
	}
}

func TestAssistantReadToolReply(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{
		`{"reply":"我查一下草稿。","tool_call":{"name":"wp_list_posts","arguments":{"status":"draft","per_page":5}}}`,
	}
	f.fake.posts = wpclient.PostList{
		Items: []wpclient.PostSummary{
			{ID: 11, Title: "季度更新", Status: "draft", ModifiedGMT: "2026-11-28T02:10:00Z"},
		},
		Pagination: wpclient.Pagination{Page: 1, PerPage: 5, Total: 1, TotalPages: 1},
	}

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "帮我看看有哪些草稿"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q, want empty", reply.ErrorCode)
	}
	text := replyText(reply)
	if !strings.Contains(text, "我查一下草稿。") || !strings.Contains(text, "季度更新") {
		t.Fatalf("reply = %q", text)
	}
	if f.fake.lastListParams.Status != "draft" || f.fake.lastListParams.PerPage != 5 {
		t.Fatalf("ListPosts params = %+v", f.fake.lastListParams)
	}
	if countAudit(t, f.store, "tool.proposed", store.AuditResultSuccess) != 1 {
		t.Fatal("expected tool.proposed audit event")
	}
	if countAudit(t, f.store, "tool.executed", store.AuditResultSuccess) != 1 {
		t.Fatal("expected tool.executed audit event")
	}

	// 系统提示词必须包含工具清单与站内安全规则，但不能包含凭据。
	call := provider.Calls()[0]
	if !strings.Contains(call.System, tool.ToolListPosts) || !strings.Contains(call.System, "确认") {
		t.Fatalf("system prompt missing tool contract: %q", call.System)
	}
	if strings.Contains(call.System, "app-password-123") || strings.Contains(call.User, "app-password") {
		t.Fatal("credentials leaked into model context")
	}
}

func TestAssistantStrictOutputParsing(t *testing.T) {
	tests := []struct {
		name     string
		response string
	}{
		{name: "unknown field", response: `{"reply":"hi","action":"publish"}`},
		{name: "empty object", response: `{}`},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			f, provider := newAIFixture(t, nil)
			provider.Responses = []string{testCase.response}
			reply := f.processor.Handle(context.Background(), f.inbound("m1", "随便聊聊"))
			if reply.ErrorCode != "AI_INVALID_OUTPUT" {
				t.Fatalf("ErrorCode = %q, want AI_INVALID_OUTPUT", reply.ErrorCode)
			}
			if f.fake.calls != 0 {
				t.Fatalf("WordPress calls = %d, want 0", f.fake.calls)
			}
			if countAudit(t, f.store, "ai.request_failed", store.AuditResultFailure) != 1 {
				t.Fatal("expected ai.request_failed audit event")
			}
		})
	}
}

func TestAssistantTolerantOutputParsing(t *testing.T) {
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{name: "fenced json", response: "```json\n{\"reply\":\"hi\",\"tool_call\":null}\n```", want: "hi"},
		{name: "trailing content", response: `{"reply":"hi","tool_call":null} extra`, want: "hi"},
		{name: "free text", response: "我建议你先发布文章", want: "我建议你先发布文章"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			f, provider := newAIFixture(t, nil)
			provider.Responses = []string{testCase.response}
			reply := f.processor.Handle(context.Background(), f.inbound("m1", "随便聊聊"))
			if reply.ErrorCode != "" {
				t.Fatalf("ErrorCode = %q, want empty", reply.ErrorCode)
			}
			if !strings.Contains(replyText(reply), testCase.want) {
				t.Fatalf("reply = %q, want contains %q", replyText(reply), testCase.want)
			}
		})
	}
}

func TestAssistantRejectsUnknownTool(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{`{"reply":"好的","tool_call":{"name":"wp_delete_site","arguments":{}}}`}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "帮我改点东西"))
	if reply.ErrorCode != "PERM_TOOL_NOT_ALLOWED" {
		t.Fatalf("ErrorCode = %q, want PERM_TOOL_NOT_ALLOWED", reply.ErrorCode)
	}
	if f.fake.calls != 0 {
		t.Fatalf("WordPress calls = %d, want 0", f.fake.calls)
	}
	if countAudit(t, f.store, "tool.denied", store.AuditResultDenied) != 1 {
		t.Fatal("expected tool.denied audit event")
	}
}

func TestAssistantRejectsInvalidArguments(t *testing.T) {
	tests := []struct {
		name     string
		response string
		wantCode string
	}{
		{
			name:     "relay-injected field",
			response: `{"reply":"好","tool_call":{"name":"wp_get_post","arguments":{"post_id":1,"site_id":3}}}`,
			wantCode: tool.CodeToolCallInvalid,
		},
		{
			name:     "wrong type",
			response: `{"reply":"好","tool_call":{"name":"wp_get_post","arguments":{"post_id":"1"}}}`,
			wantCode: tool.CodeInputInvalidType,
		},
		{
			name:     "out of range",
			response: `{"reply":"好","tool_call":{"name":"wp_list_posts","arguments":{"per_page":50}}}`,
			wantCode: tool.CodeInputOutOfRange,
		},
		{
			name:     "unknown enum",
			response: `{"reply":"好","tool_call":{"name":"wp_list_posts","arguments":{"status":"deleted"}}}`,
			wantCode: tool.CodeInputOutOfRange,
		},
		{
			name:     "missing required",
			response: `{"reply":"好","tool_call":{"name":"wp_get_comment","arguments":{}}}`,
			wantCode: tool.CodeToolCallInvalid,
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			f, provider := newAIFixture(t, nil)
			provider.Responses = []string{testCase.response}
			reply := f.processor.Handle(context.Background(), f.inbound("m1", "查点东西"))
			if reply.ErrorCode != testCase.wantCode {
				t.Fatalf("ErrorCode = %q, want %q (reply %+v)", reply.ErrorCode, testCase.wantCode, reply)
			}
			if f.fake.calls != 0 {
				t.Fatalf("WordPress calls = %d, want 0", f.fake.calls)
			}
			if countAudit(t, f.store, "tool.denied", store.AuditResultDenied) != 1 {
				t.Fatal("expected tool.denied audit event")
			}
		})
	}
}

func TestAssistantPublishCreatesConfirmationOnly(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{
		PostSummary: wpclient.PostSummary{ID: 42, Title: "季度更新", Status: "draft"},
	}
	provider.Responses = []string{
		`{"reply":"我来发起发布确认。","tool_call":{"name":"wp_publish_post","arguments":{"post_id":42}}}`,
	}

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "把 42 号文章发出去"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q, want empty", reply.ErrorCode)
	}
	text := replyText(reply)
	if !strings.Contains(text, "确认码：") || !strings.Contains(text, "季度更新") {
		t.Fatalf("reply = %q", text)
	}
	if f.fake.lastPublishID != 0 {
		t.Fatal("publish must not be executed before confirmation")
	}
	if pendingConfirmations(t, f) != 1 {
		t.Fatalf("pending confirmations = %d, want 1", pendingConfirmations(t, f))
	}
	if countAudit(t, f.store, "confirmation.created", store.AuditResultSuccess) != 1 {
		t.Fatal("expected confirmation.created audit event")
	}

	// 用户回复确认码后走确定性路径：创建任务并执行发布（Worker 才调用 WordPress）。
	code := extractConfirmationCode(t, text)
	confirmed := f.processor.Handle(context.Background(), f.inbound("m2", "确认 "+code))
	if confirmed.ErrorCode != "" || !strings.Contains(replyText(confirmed), "已受理") {
		t.Fatalf("confirm reply = %+v", confirmed)
	}
	if provider.CallCount() != 1 {
		t.Fatalf("provider calls = %d, want 1 (confirm must not hit the model)", provider.CallCount())
	}
}

func TestAssistantDraftCreationExecutesWithIdempotencyKey(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.created = wpclient.Post{
		PostSummary: wpclient.PostSummary{
			ID: 77, Title: "季度更新", Status: "draft",
			EditLink: "https://example.com/wp-admin/post.php?post=77&action=edit",
		},
	}
	provider.Responses = []string{`{"reply":"我来创建草稿。","tool_call":{"name":"wp_create_draft",` +
		`"arguments":{"title":"季度更新","content":"<p>本季度更新。</p>"}}}`}

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "帮我写一篇季度更新的草稿"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q, want empty", reply.ErrorCode)
	}
	text := replyText(reply)
	if !strings.Contains(text, "草稿已创建") || !strings.Contains(text, "wp-admin") {
		t.Fatalf("reply = %q", text)
	}
	if f.fake.lastCreateReq.Status != "draft" {
		t.Fatalf("create status = %q, want draft", f.fake.lastCreateReq.Status)
	}
	if len(f.fake.lastCreateKey) != 26 {
		t.Fatalf("idempotency key = %q, want 26 chars", f.fake.lastCreateKey)
	}
	if countAudit(t, f.store, "tool.executed", store.AuditResultSuccess) != 1 {
		t.Fatal("expected tool.executed audit event")
	}

	// 同一条消息重投不会再创建草稿（入站去重先于 AI）。
	duplicate := f.processor.Handle(context.Background(), f.inbound("m1", "帮我写一篇季度更新的草稿"))
	if !duplicate.Replayed {
		t.Fatal("expected duplicate message to be replayed")
	}
	if provider.CallCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.CallCount())
	}
}

func TestAssistantModerationCreatesConfirmation(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.comment = wpclient.Comment{
		ID: 456, PostID: 42, PostTitle: "季度更新", AuthorName: "访客甲",
		Content: "写得很清楚。", Status: "hold",
	}
	provider.Responses = []string{
		`{"reply":"我来发起批准确认。","tool_call":{"name":"wp_moderate_comment","arguments":{"comment_id":456,"action":"approve"}}}`,
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "批准 456 这条评论"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q, want empty", reply.ErrorCode)
	}
	if !strings.Contains(replyText(reply), "确认码：") {
		t.Fatalf("reply = %q", replyText(reply))
	}
	if f.fake.lastModerateID != 0 {
		t.Fatal("moderation must not run before confirmation")
	}
	if pendingConfirmations(t, f) != 1 {
		t.Fatalf("pending confirmations = %d, want 1", pendingConfirmations(t, f))
	}
}

func TestAssistantProviderErrorMapsToCode(t *testing.T) {
	f := newFixtureWith(t, []func(*config.Config){aiConfig}, func(o *Options) {
		o.AIProvider = &ai.Fake{Fn: func(context.Context, ai.Request) (ai.Response, error) {
			return ai.Response{}, &ai.Error{Code: ai.CodeTimeout, Message: "timed out", Retryable: true}
		}}
	})
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "帮我看看站点"))
	if reply.ErrorCode != ai.CodeTimeout {
		t.Fatalf("ErrorCode = %q, want %s", reply.ErrorCode, ai.CodeTimeout)
	}
	if f.fake.calls != 0 {
		t.Fatalf("WordPress calls = %d, want 0", f.fake.calls)
	}
	if countAudit(t, f.store, "ai.request_failed", store.AuditResultFailure) != 1 {
		t.Fatal("expected ai.request_failed audit event")
	}
}

func TestAssistantScheduledPublishRejectsPastTime(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{
		PostSummary: wpclient.PostSummary{ID: 42, Title: "季度更新", Status: "draft"},
	}
	provider.Responses = []string{`{"reply":"我安排定时发布。","tool_call":{"name":"wp_publish_post",` +
		`"arguments":{"post_id":42,"schedule_gmt":"2026-11-29T05:00:00Z"}}}`}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "明天早上发布"))
	if reply.ErrorCode != "INPUT_OUT_OF_RANGE" {
		t.Fatalf("ErrorCode = %q, want INPUT_OUT_OF_RANGE", reply.ErrorCode)
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatal("past schedule must not create a confirmation")
	}
}

func TestAssistantPublishPrecheckSkipsConfirmation(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{
		PostSummary: wpclient.PostSummary{ID: 42, Title: "季度更新", Status: "publish"},
	}
	provider.Responses = []string{`{"reply":"看起来已经发布了。","tool_call":{"name":"wp_publish_post","arguments":{"post_id":42}}}`}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "发布 42"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatal("already published post must not create a confirmation")
	}
	if !strings.Contains(replyText(reply), "已经是发布状态") {
		t.Fatalf("reply = %q", replyText(reply))
	}
}

func TestAssistantDoesNotHandleSafetyCommands(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{`{"reply":"不该被调用","tool_call":null}`}

	// 安全/账号与无工具覆盖的命令永远确定性执行，不进模型。
	cases := []string{"帮助", "确认 123456", "取消 123456", "绑定", "解绑", "新对话", "站点列表", "切换站点 1", "转写 https://example.com/a.m4a"}
	for i, text := range cases {
		f.processor.Handle(context.Background(), f.inbound("d"+string(rune('0'+i)), text))
	}
	if provider.CallCount() != 0 {
		t.Fatalf("provider calls = %d, want 0 for safety commands", provider.CallCount())
	}
}

func TestAssistantHandlesExplicitCommands(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{
		`{"reply":"我查一下。","tool_call":{"name":"wp_list_posts","arguments":{}}}`,
	}
	f.fake.posts = wpclient.PostList{Items: []wpclient.PostSummary{{ID: 12, Title: "草稿A", Status: "draft"}}}

	reply := f.processor.Handle(context.Background(), f.inbound("e1", "草稿"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if provider.CallCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.CallCount())
	}
}

func TestAssistantHelpMentionsNaturalLanguage(t *testing.T) {
	f, _ := newAIFixture(t, nil)
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "帮助"))
	if !strings.Contains(replyText(reply), "一句话描述需求") {
		t.Fatalf("reply = %q", replyText(reply))
	}
}

func TestAssistantFailureAuditsToolFailure(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.postErr = &wpclient.Error{Code: "WP_OBJECT_NOT_FOUND", Message: "not found"}
	provider.Responses = []string{`{"reply":"我查一下。","tool_call":{"name":"wp_get_post","arguments":{"post_id":999}}}`}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "看看 999 号文章"))
	if reply.ErrorCode != "WP_OBJECT_NOT_FOUND" {
		t.Fatalf("ErrorCode = %q, want WP_OBJECT_NOT_FOUND", reply.ErrorCode)
	}
	if countAudit(t, f.store, "tool.failed", store.AuditResultFailure) != 1 {
		t.Fatal("expected tool.failed audit event")
	}
}

// extractConfirmationCode 从确认提示里取出 6 位确认码。
func extractConfirmationCode(t *testing.T, text string) string {
	t.Helper()
	const marker = "确认码："
	index := strings.Index(text, marker)
	if index < 0 {
		t.Fatalf("confirmation code not found in %q", text)
	}
	rest := text[index+len(marker):]
	code := ""
	for _, r := range rest {
		if r < '0' || r > '9' {
			break
		}
		code += string(r)
	}
	if len(code) != 6 {
		t.Fatalf("confirmation code = %q, want 6 digits", code)
	}
	return code
}

func TestAssistantQuoteIncludedInPrompt(t *testing.T) {
	var captured ai.Request
	f, _ := newAIFixture(t, &ai.Fake{Fn: func(_ context.Context, req ai.Request) (ai.Response, error) {
		captured = req
		return ai.Response{Content: `{"reply":"看到引用了"}`, Model: "fake"}, nil
	}})
	in := f.inbound("quote-1", "帮我看看这个")
	in.Quote = "被引用的原文"
	reply := f.processor.Handle(context.Background(), in)
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if !strings.Contains(captured.User, "被引用的原文") {
		t.Fatalf("prompt user = %q", captured.User)
	}
}

func TestParseAssistantXMLToolCall(t *testing.T) {
	content := `<tool_call>{"name": "wp_list_posts", "arguments": {"per_page": 10, "status": "draft"}}</tool_call>`
	out, err := parseAssistantOutput(content)
	if err != nil {
		t.Fatalf("parseAssistantOutput error = %v", err)
	}
	if out.ToolCall == nil || out.ToolCall.Name != "wp_list_posts" {
		t.Fatalf("tool call = %+v", out.ToolCall)
	}
	if strings.Contains(out.Reply, "tool_call") || strings.Contains(out.Reply, "wp_list_posts") {
		t.Fatalf("reply leaked markup: %q", out.Reply)
	}
}

func TestParseAssistantStripsXMLMarkupFromText(t *testing.T) {
	content := "好的，我看看。<tool_call></tool_call>"
	out, err := parseAssistantOutput(content)
	if err != nil {
		t.Fatalf("parseAssistantOutput error = %v", err)
	}
	if out.ToolCall != nil {
		t.Fatalf("unexpected tool call: %+v", out.ToolCall)
	}
	if strings.Contains(out.Reply, "tool_call") {
		t.Fatalf("reply leaked markup: %q", out.Reply)
	}
}

func TestAttachImageOnPublishedPostRequiresConfirmation(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "publish", Title: "已发布"}}
	provider.Responses = []string{`{"reply":"","tool_call":{"name":"wp_attach_image","arguments":{"post_id":42,"media_id":1080}}}`}
	reply := f.processor.Handle(context.Background(), f.inbound("a1", "给文章 42 插一张图"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if pendingConfirmations(t, f) != 1 {
		t.Fatalf("pending confirmations = %d, want 1", pendingConfirmations(t, f))
	}
	if f.fake.lastAttachID != 0 {
		t.Fatalf("attach executed directly (id=%d), want confirmation", f.fake.lastAttachID)
	}
}

func TestAttachImageOnDraftExecutesDirectly(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "draft", Title: "草稿"}}
	provider.Responses = []string{`{"reply":"","tool_call":{"name":"wp_attach_image","arguments":{"post_id":42,"media_id":1080}}}`}
	reply := f.processor.Handle(context.Background(), f.inbound("a2", "给文章 42 插一张图"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if f.fake.lastAttachID != 42 || f.fake.lastAttachReq.MediaID != 1080 {
		t.Fatalf("attach = %d %+v", f.fake.lastAttachID, f.fake.lastAttachReq)
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatalf("pending confirmations = %d, want 0", pendingConfirmations(t, f))
	}
}
