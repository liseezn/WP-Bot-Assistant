package relay

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

const testKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testConfig(t *testing.T, mutate ...func(*config.Config)) config.Config {
	t.Helper()
	cfg := config.Config{
		AppEnv:              config.EnvTest,
		LogLevel:            config.LogLevelInfo,
		LogFormat:           config.LogFormatJSON,
		HTTPListenAddr:      "127.0.0.1:0",
		DatabasePath:        filepath.Join(t.TempDir(), "wpbot.db"),
		DBBusyTimeoutMS:     5000,
		WPHTTPTimeoutMS:     2000,
		WPMaxBodyBytes:      262144,
		WPPerPageMax:        50,
		DedupRetentionHours: 72,
		RateLimitPerMinute:  30,
		ContextV2Enabled:    true,
		ToolPromptDynamic:   true,
	}
	for _, fn := range mutate {
		fn(&cfg)
	}
	return cfg
}

func openTestStore(t *testing.T, cfg config.Config) *store.Store {
	t.Helper()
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

// fakeWP 是可编程的 WordPress 客户端替身，记录调用次数与参数。
type fakeWP struct {
	calls int

	health    wpclient.Health
	healthErr error
	site      wpclient.Site
	siteErr   error
	caps      wpclient.Capabilities
	capsErr   error
	posts     wpclient.PostList
	postsErr  error
	post      wpclient.Post
	postErr   error

	lastAttachID  int64
	lastAttachReq wpclient.AttachImageRequest
	attachErr     error

	mediaItems   []wpclient.MediaItem
	mediaListErr error

	friendPosts    []wpclient.FriendPost
	friendPostsErr error

	lastSEOID  int64
	lastSEOReq wpclient.SEORequest
	seoErr     error

	created       wpclient.Post
	createdErr    error
	lastCreateReq wpclient.CreatePostRequest
	lastCreateKey string

	updated           wpclient.Post
	updatedErr        error
	lastUpdateID      int64
	lastUpdateReq     wpclient.UpdatePostRequest
	lastUpdateVersion string

	lastListParams wpclient.ListPostsParams
	lastPostID     int64

	publish        wpclient.Post
	publishErr     error
	lastPublishID  int64
	lastPublishReq wpclient.PublishRequest
	lastIdeaKey    string

	trash       wpclient.TrashResult
	trashErr    error
	lastTrashID int64

	comments           wpclient.CommentList
	commentsErr        error
	comment            wpclient.Comment
	commentErr         error
	moderate           wpclient.CommentStatusResult
	moderateErr        error
	lastModerateID     int64
	lastModerateAction wpclient.CommentStatusAction
	events             wpclient.EventList
	eventsErr          error
	lastEventsParams   wpclient.ListEventsParams
}

func (f *fakeWP) Health(context.Context) (wpclient.Health, error) {
	f.calls++
	return f.health, f.healthErr
}

func (f *fakeWP) Site(context.Context) (wpclient.Site, error) {
	f.calls++
	return f.site, f.siteErr
}

func (f *fakeWP) Capabilities(context.Context) (wpclient.Capabilities, error) {
	f.calls++
	return f.caps, f.capsErr
}

func (f *fakeWP) ListPosts(_ context.Context, p wpclient.ListPostsParams) (wpclient.PostList, error) {
	f.calls++
	f.lastListParams = p
	return f.posts, f.postsErr
}

func (f *fakeWP) GetPost(_ context.Context, id int64) (wpclient.Post, error) {
	f.calls++
	f.lastPostID = id
	return f.post, f.postErr
}

func (f *fakeWP) CreatePost(
	_ context.Context, req wpclient.CreatePostRequest, idempotencyKey string,
) (wpclient.Post, error) {
	f.calls++
	f.lastCreateReq = req
	f.lastCreateKey = idempotencyKey
	return f.created, f.createdErr
}

func (f *fakeWP) UpdatePost(
	_ context.Context, id int64, req wpclient.UpdatePostRequest, expectedVersion, idempotencyKey string,
) (wpclient.Post, error) {
	f.calls++
	f.lastUpdateID = id
	f.lastUpdateReq = req
	f.lastUpdateVersion = expectedVersion
	f.lastIdeaKey = idempotencyKey
	return f.updated, f.updatedErr
}

func (f *fakeWP) PublishPost(
	_ context.Context, id int64, req wpclient.PublishRequest, idempotencyKey string,
) (wpclient.Post, error) {
	f.calls++
	f.lastPublishID = id
	f.lastPublishReq = req
	f.lastIdeaKey = idempotencyKey
	return f.publish, f.publishErr
}

func (f *fakeWP) ListComments(_ context.Context, _ wpclient.ListCommentsParams) (wpclient.CommentList, error) {
	f.calls++
	return f.comments, f.commentsErr
}

func (f *fakeWP) GetComment(_ context.Context, id int64) (wpclient.Comment, error) {
	f.calls++
	return f.comment, f.commentErr
}

func (f *fakeWP) ModerateComment(
	_ context.Context, id int64, action wpclient.CommentStatusAction, idempotencyKey string,
) (wpclient.CommentStatusResult, error) {
	f.calls++
	f.lastModerateID = id
	f.lastModerateAction = action
	f.lastIdeaKey = idempotencyKey
	return f.moderate, f.moderateErr
}

func (f *fakeWP) AttachImage(_ context.Context, id int64, req wpclient.AttachImageRequest, _ string) (wpclient.Post, error) {
	f.calls++
	f.lastAttachID = id
	f.lastAttachReq = req
	return wpclient.Post{PostSummary: wpclient.PostSummary{ID: id, Title: "插图", Status: "draft"}}, f.attachErr
}

func (f *fakeWP) ListMedia(_ context.Context, page, perPage int, mediaType string) (wpclient.MediaList, error) {
	f.calls++
	if f.mediaListErr != nil {
		return wpclient.MediaList{}, f.mediaListErr
	}
	return wpclient.MediaList{Items: f.mediaItems, Page: page, PerPage: perPage, Total: len(f.mediaItems)}, nil
}

func (f *fakeWP) FriendPosts(_ context.Context, limit int) ([]wpclient.FriendPost, error) {
	f.calls++
	return f.friendPosts, f.friendPostsErr
}

func (f *fakeWP) SetSEO(_ context.Context, id int64, p wpclient.SEORequest, _ string) (wpclient.SEO, error) {
	f.calls++
	f.lastSEOID = id
	f.lastSEOReq = p
	return wpclient.SEO{ID: id, Title: p.Title, Description: p.Description, FocusKeyword: p.FocusKeyword}, f.seoErr
}

func (f *fakeWP) UploadMedia(_ context.Context, p wpclient.UploadMediaParams, _ string) (wpclient.Media, error) {
	f.calls++
	return wpclient.Media{ID: 1, URL: "https://example.com/wp-content/uploads/m.png", MimeType: p.MimeType, Filename: p.Filename, Size: len(p.DataBase64)}, nil
}

func (f *fakeWP) ListEvents(_ context.Context, p wpclient.ListEventsParams) (wpclient.EventList, error) {
	f.calls++
	f.lastEventsParams = p
	return f.events, f.eventsErr
}

func (f *fakeWP) TrashPost(
	_ context.Context, id int64, _ bool, idempotencyKey string,
) (wpclient.TrashResult, error) {
	f.calls++
	f.lastTrashID = id
	f.lastIdeaKey = idempotencyKey
	return f.trash, f.trashErr
}

type fixture struct {
	processor  *Processor
	store      *store.Store
	cipher     *secret.Cipher
	user       store.User
	principal  store.Principal
	site       store.Site
	account    store.ChannelAccount
	externalID string
	fake       *fakeWP
}

func newFixture(t *testing.T, mutate ...func(*config.Config)) *fixture {
	t.Helper()
	return newFixtureWith(t, mutate, nil)
}

// newFixtureWith 在 newFixture 之上允许改写 Processor Options（例如注入 AI Provider）。
func newFixtureWith(
	t *testing.T,
	mutate []func(*config.Config),
	mutateOptions func(*Options),
) *fixture {
	t.Helper()
	cfg := testConfig(t, mutate...)
	st := openTestStore(t, cfg)

	cipher, err := secret.New(testKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}

	ctx := context.Background()
	user, err := st.CreateUser(ctx, "测试管理员")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	account, err := st.EnsureChannelAccount(ctx, ProviderDefault, ChannelAccountDefault)
	if err != nil {
		t.Fatalf("EnsureChannelAccount() error = %v", err)
	}
	externalID := "wx_user_1"
	principal, err := st.BindPrincipal(ctx, account.ID, externalID, user.ID)
	if err != nil {
		t.Fatalf("BindPrincipal() error = %v", err)
	}
	sealed, err := cipher.Seal([]byte("wpbot\napp-password-123"))
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	site, err := st.CreateSite(ctx, store.CreateSiteInput{
		URL:           "https://example.com",
		Name:          "示例站点",
		CredentialRef: sealed,
		Status:        store.SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite() error = %v", err)
	}
	if err := st.UpsertMembership(ctx, site.ID, user.ID, store.RoleOwner); err != nil {
		t.Fatalf("UpsertMembership() error = %v", err)
	}

	fake := &fakeWP{}
	options := Options{
		Store:  st,
		Cipher: cipher,
		Config: cfg,
		Logger: discardLogger(),
		ClientFactory: func(baseURL, username, appPassword, routeSecret string) (WPClient, error) {
			if baseURL != "https://example.com" {
				t.Fatalf("factory baseURL = %q", baseURL)
			}
			if username != "wpbot" || appPassword != "app-password-123" {
				t.Fatalf("factory credentials = %q/%q", username, appPassword)
			}
			return fake, nil
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 6, 0, 0, 0, time.UTC) },
	}
	if mutateOptions != nil {
		mutateOptions(&options)
	}
	processor, err := NewProcessor(options)
	if err != nil {
		t.Fatalf("NewProcessor() error = %v", err)
	}

	return &fixture{
		processor: processor, store: st, cipher: cipher, user: user, principal: principal, site: site,
		account: account, externalID: externalID, fake: fake,
	}
}

func (f *fixture) inbound(messageID, text string) Inbound {
	return Inbound{ExternalUserID: f.externalID, ExternalMessageID: messageID, Text: text}
}

func countAudit(t *testing.T, st *store.Store, eventType, result string) int {
	t.Helper()
	var count int
	if err := st.DB().QueryRow(
		`SELECT COUNT(*) FROM audit_events WHERE event_type = ? AND result = ?`,
		eventType, result,
	).Scan(&count); err != nil {
		t.Fatalf("count audit: %v", err)
	}
	return count
}

func TestProcessUnboundPrincipal(t *testing.T) {
	f := newFixture(t)
	reply := f.processor.Handle(context.Background(), Inbound{
		ExternalUserID: "wx_unknown", ExternalMessageID: "m1", Text: "帮助",
	})
	if reply.ErrorCode != "AUTH_PRINCIPAL_UNBOUND" {
		t.Fatalf("ErrorCode = %q, want AUTH_PRINCIPAL_UNBOUND", reply.ErrorCode)
	}
	if f.fake.calls != 0 {
		t.Fatalf("WordPress calls = %d, want 0", f.fake.calls)
	}
	if countAudit(t, f.store, "permission.denied", store.AuditResultDenied) != 1 {
		t.Fatal("expected one denied audit event")
	}
}

func TestProcessHelpAndUnknownCommand(t *testing.T) {
	f := newFixture(t)

	help := f.processor.Handle(context.Background(), f.inbound("m1", "帮助"))
	if help.ErrorCode != "" || !strings.Contains(strings.Join(help.Segments, ""), "支持的命令") {
		t.Fatalf("help reply = %+v", help)
	}

	unknown := f.processor.Handle(context.Background(), f.inbound("m2", "随便说点什么"))
	if unknown.ErrorCode != "" || !strings.Contains(strings.Join(unknown.Segments, ""), "未识别") {
		t.Fatalf("unknown reply = %+v", unknown)
	}

	blocked := f.processor.Handle(context.Background(), f.inbound("m3", "修改文章标题"))
	if blocked.ErrorCode != "" || !strings.Contains(strings.Join(blocked.Segments, ""), "尚未开放") {
		t.Fatalf("blocked reply = %+v", blocked)
	}
	if f.fake.calls != 0 {
		t.Fatalf("WordPress calls = %d, want 0", f.fake.calls)
	}
}

func TestProcessEmptyMessage(t *testing.T) {
	f := newFixture(t)
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "   "))
	if reply.ErrorCode != "INPUT_MISSING_FIELD" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
}

func TestProcessDraftsAndDedup(t *testing.T) {
	f := newFixture(t)
	f.fake.posts = wpclient.PostList{
		Items: []wpclient.PostSummary{
			{ID: 11, Title: "季度更新", Status: "draft", ModifiedGMT: "2026-11-28T02:10:00Z"},
			{ID: 12, Title: "第二个草稿", Status: "draft", ModifiedGMT: "2026-11-27T02:10:00Z"},
		},
		Pagination: wpclient.Pagination{Page: 1, PerPage: 5, Total: 2, TotalPages: 1},
	}

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "草稿"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	text := strings.Join(reply.Segments, "\n")
	if !strings.Contains(text, "季度更新") || !strings.Contains(text, "共 2 篇") {
		t.Fatalf("reply = %q", text)
	}
	if f.fake.calls != 1 {
		t.Fatalf("WordPress calls = %d, want 1", f.fake.calls)
	}
	if f.fake.lastListParams.Status != "draft" || f.fake.lastListParams.PerPage != 5 {
		t.Fatalf("list params = %+v", f.fake.lastListParams)
	}

	duplicate := f.processor.Handle(context.Background(), f.inbound("m1", "草稿"))
	if !duplicate.Replayed {
		t.Fatal("duplicate message should be replayed")
	}
	if f.fake.calls != 1 {
		t.Fatalf("WordPress calls after duplicate = %d, want 1", f.fake.calls)
	}
}

func TestProcessPostDetail(t *testing.T) {
	f := newFixture(t)
	f.fake.post = wpclient.Post{
		PostSummary: wpclient.PostSummary{
			ID: 11, Title: "季度更新", Status: "draft",
			ModifiedGMT: "2026-11-28T02:10:00Z", SiteTimezone: "Asia/Shanghai",
		},
		Content: "<p>正文</p>",
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "文章 11"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if f.fake.lastPostID != 11 {
		t.Fatalf("GetPost id = %d, want 11", f.fake.lastPostID)
	}
	if !strings.Contains(strings.Join(reply.Segments, ""), "季度更新") {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestProcessSiteCommandUpdatesSite(t *testing.T) {
	f := newFixture(t)
	f.fake.health = wpclient.Health{OK: true, WPVersion: "6.8.2", PHPVersion: "8.2.20"}
	f.fake.site = wpclient.Site{
		Name: "示例站点", WPVersion: "6.8.2", PluginVersion: "0.1.0",
		APIVersion: "wpbot/v1", Timezone: "Asia/Shanghai",
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "站点"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(strings.Join(reply.Segments, ""), "连接：正常") {
		t.Fatalf("reply = %+v", reply)
	}
	site, err := f.store.GetSite(context.Background(), f.site.ID)
	if err != nil {
		t.Fatalf("GetSite() error = %v", err)
	}
	if site.WPVersion != "6.8.2" || site.PluginVersion != "0.1.0" || site.Timezone != "Asia/Shanghai" {
		t.Fatalf("site after check = %+v", site)
	}
}

func TestProcessCapabilities(t *testing.T) {
	f := newFixture(t)
	f.fake.caps = wpclient.Capabilities{
		User: wpclient.UserCapabilities{
			DisplayName: "Bot", Roles: []string{"editor"},
			Can: map[string]bool{"publish_posts": false},
		},
		PostTypes: []wpclient.PostType{{Name: "post", Label: "文章"}},
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "能力"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	text := strings.Join(reply.Segments, "")
	if !strings.Contains(text, "可发布：否") || !strings.Contains(text, "文章") {
		t.Fatalf("reply = %q", text)
	}
}

func TestProcessRateLimit(t *testing.T) {
	f := newFixture(t, func(c *config.Config) { c.RateLimitPerMinute = 1 })
	if reply := f.processor.Handle(context.Background(), f.inbound("m1", "帮助")); reply.ErrorCode != "" {
		t.Fatalf("help should not be rate limited: %+v", reply)
	}
	if reply := f.processor.Handle(context.Background(), f.inbound("m2", "草稿")); reply.ErrorCode != "" {
		t.Fatalf("first command should pass: %+v", reply)
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m3", "草稿"))
	if reply.ErrorCode != "RATE_LIMITED" {
		t.Fatalf("ErrorCode = %q, want RATE_LIMITED", reply.ErrorCode)
	}
	if countAudit(t, f.store, "permission.denied", store.AuditResultDenied) != 1 {
		t.Fatal("expected one denied audit event for rate limit")
	}
}

func TestProcessWordPressAuthFailure(t *testing.T) {
	f := newFixture(t)
	f.fake.postsErr = &wpclient.Error{Code: "WP_AUTH_FAILED", Message: "unauthorized", Retryable: false}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "草稿"))
	if reply.ErrorCode != "WP_AUTH_FAILED" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(strings.Join(reply.Segments, ""), "request_id") {
		t.Fatalf("failure reply should include request_id: %+v", reply)
	}
	if countAudit(t, f.store, "wp.request_failed", store.AuditResultFailure) != 1 {
		t.Fatal("expected one failed audit event")
	}
}

func TestProcessMissingCredential(t *testing.T) {
	f := newFixture(t)
	if _, err := f.store.DB().Exec(`UPDATE sites SET credential_ref = '' WHERE id = ?`, f.site.ID); err != nil {
		t.Fatalf("clear credential: %v", err)
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "草稿"))
	if reply.ErrorCode != "SITE_CREDENTIALS_INVALID" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if f.fake.calls != 0 {
		t.Fatalf("WordPress calls = %d, want 0", f.fake.calls)
	}
}

func TestProcessClientFactoryError(t *testing.T) {
	f := newFixture(t)
	f.processor.factory = func(string, string, string, string) (WPClient, error) {
		return nil, &wpclient.Error{Code: "SITE_SSRF_BLOCKED", Message: "blocked"}
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "草稿"))
	if reply.ErrorCode != "SITE_SSRF_BLOCKED" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
}

func TestParseCommand(t *testing.T) {
	tests := []struct {
		text string
		kind commandKind
		id   int64
	}{
		{"帮助", cmdHelp, 0},
		{"help", cmdHelp, 0},
		{"", cmdHelp, 0},
		{"站点", cmdSite, 0},
		{"草稿列表", cmdDrafts, 0},
		{"文章 42", cmdPost, 42},
		{"post #7", cmdPost, 7},
		{"文章abc", cmdUnknown, 0},
		{"发布", cmdPublish, 0},
		{"删除", cmdTrash, 0},
		{"修改文章", cmdWriteBlocked, 0},
		{"随便", cmdUnknown, 0},
	}
	for _, tc := range tests {
		got := parseCommand(tc.text)
		if got.kind != tc.kind || got.postID != tc.id {
			t.Fatalf("parseCommand(%q) = %+v, want kind=%v id=%d", tc.text, got, tc.kind, tc.id)
		}
	}

	writeCases := []struct {
		text    string
		kind    commandKind
		postID  int64
		code    string
		hasCode bool
	}{
		{"发布 11", cmdPublish, 11, "", false},
		{"删除 #12", cmdTrash, 12, "", false},
		{"确认", cmdConfirm, 0, "", false},
		{"确认 482913", cmdConfirm, 0, "482913", true},
		{"取消 482913", cmdCancel, 0, "482913", true},
		{"确认收货", cmdUnknown, 0, "", false},
		{"待审评论", cmdComments, 0, "", false},
		{"评论 456", cmdComment, 0, "", false},
		{"批准 456", cmdApprove, 0, "", false},
		{"垃圾 456", cmdSpam, 0, "", false},
		{"删除评论 456", cmdCommentTrash, 0, "", false},
	}
	for _, tc := range writeCases {
		got := parseCommand(tc.text)
		if got.kind != tc.kind || got.postID != tc.postID || got.code != tc.code || got.hasCode != tc.hasCode {
			t.Fatalf("parseCommand(%q) = %+v, want kind=%v id=%d code=%q hasCode=%t",
				tc.text, got, tc.kind, tc.postID, tc.code, tc.hasCode)
		}
	}

	commentCases := []struct {
		text string
		kind commandKind
		id   int64
	}{
		{"评论 456", cmdComment, 456},
		{"批准 456", cmdApprove, 456},
		{"垃圾 #7", cmdSpam, 7},
		{"删除评论 9", cmdCommentTrash, 9},
	}
	for _, tc := range commentCases {
		got := parseCommand(tc.text)
		if got.kind != tc.kind || got.commentID != tc.id {
			t.Fatalf("parseCommand(%q) = %+v, want kind=%v commentID=%d", tc.text, got, tc.kind, tc.id)
		}
	}
}

func TestSplitSegments(t *testing.T) {
	if segments := splitSegments(""); len(segments) != 0 {
		t.Fatalf("empty text segments = %v", segments)
	}
	segments := splitSegments(strings.Repeat("字", 1200))
	if len(segments) > maxSegments {
		t.Fatalf("segments = %d, want <= %d", len(segments), maxSegments)
	}
	for _, segment := range segments {
		if len([]rune(segment)) > maxSegmentRunes {
			t.Fatalf("segment too long: %d runes", len([]rune(segment)))
		}
	}
}

func TestNewProcessorValidation(t *testing.T) {
	if _, err := NewProcessor(Options{}); err == nil {
		t.Fatal("NewProcessor(empty) error = nil, want error")
	}
	cipher, err := secret.New(testKey)
	if err != nil {
		t.Fatalf("secret.New() error = %v", err)
	}
	if _, err := NewProcessor(Options{Cipher: cipher}); err == nil {
		t.Fatal("NewProcessor(no store) error = nil, want error")
	}
}

func TestMultiSiteSwitch(t *testing.T) {
	var lastBaseURL string
	f := newFixtureWith(t, nil, func(options *Options) {
		options.ClientFactory = func(baseURL, username, appPassword, routeSecret string) (WPClient, error) {
			lastBaseURL = baseURL
			return &fakeWP{}, nil
		}
	})
	ctx := context.Background()

	secondSealed, err := f.cipher.Seal([]byte("wpbot\napp-password-123"))
	if err != nil {
		t.Fatalf("Seal(second) error = %v", err)
	}
	second, err := f.store.CreateSite(ctx, store.CreateSiteInput{
		URL: "https://second.example.com", Name: "第二站点",
		CredentialRef: secondSealed, Status: store.SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite(second) error = %v", err)
	}
	if err := f.store.UpsertMembership(ctx, second.ID, f.user.ID, store.RoleOwner); err != nil {
		t.Fatalf("UpsertMembership(second) error = %v", err)
	}

	reply := f.processor.Handle(ctx, f.inbound("s1", "站点列表"))
	if reply.ErrorCode != "" || len(reply.Segments) == 0 {
		t.Fatalf("站点列表 reply = %+v", reply)
	}
	joined := strings.Join(reply.Segments, "")
	if !strings.Contains(joined, "第一站点") && !strings.Contains(joined, "示例站点") {
		t.Fatalf("站点列表 missing first site: %s", joined)
	}
	if !strings.Contains(joined, "第二站点") {
		t.Fatalf("站点列表 missing second site: %s", joined)
	}

	switchReply := f.processor.Handle(ctx, f.inbound("s2", "切换站点 "+strconv.FormatInt(second.ID, 10)))
	if switchReply.ErrorCode != "" {
		t.Fatalf("switch reply = %+v", switchReply)
	}
	defaultID, ok, err := f.store.GetDefaultSiteID(ctx, f.user.ID)
	if err != nil || !ok || defaultID != second.ID {
		t.Fatalf("default site = %d/%t, %v", defaultID, ok, err)
	}

	// 之后的消息应路由到第二站点。
	lastBaseURL = ""
	_ = f.processor.Handle(ctx, f.inbound("s3", "草稿"))
	if lastBaseURL != "https://second.example.com" {
		t.Fatalf("routed baseURL = %q", lastBaseURL)
	}

	denied := f.processor.Handle(ctx, f.inbound("s4", "切换站点 9999"))
	if denied.ErrorCode != "PERM_SITE_SCOPE_DENIED" {
		t.Fatalf("switch unknown = %q", denied.ErrorCode)
	}
	if countAudit(t, f.store, "site.switched", store.AuditResultSuccess) != 1 {
		t.Fatalf("site.switched audit missing")
	}
}
