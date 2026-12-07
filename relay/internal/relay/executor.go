package relay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/task"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// Executor 执行队列中的写任务（发布 / 移入回收站）。
//
// 它是唯一真正访问 WordPress 写端点的地方；确认与权限检查已在上游完成，
// 这里再次解密凭据、按任务幂等键调用插件，保证重试不会产生重复副作用。
type Executor struct {
	store   *store.Store
	cipher  *secret.Cipher
	cfg     config.Config
	logger  *slog.Logger
	factory ClientFactory
}

// NewExecutor 构造执行器；factory 为空时使用生产实现（SSRF 校验 + 安全拨号）。
func NewExecutor(
	st *store.Store,
	cipher *secret.Cipher,
	cfg config.Config,
	logger *slog.Logger,
	factory ClientFactory,
) *Executor {
	if logger == nil {
		logger = slog.Default()
	}
	if factory == nil {
		factory = defaultClientFactory(cfg)
	}
	return &Executor{store: st, cipher: cipher, cfg: cfg, logger: logger, factory: factory}
}

type publishPayload struct {
	PostID  int64   `json:"post_id"`
	Status  string  `json:"status"`
	DateGMT *string `json:"date_gmt,omitempty"`
}

type trashPayload struct {
	PostID int64 `json:"post_id"`
}

// updateTaskPayload 是 post.update 任务的参数体：只含调用方实际提供的字段。
type updateTaskPayload struct {
	PostID              int64                      `json:"post_id"`
	Update              wpclient.UpdatePostRequest `json:"update"`
	ExpectedModifiedGMT string                     `json:"expected_modified_gmt,omitempty"`
}

type commentPayload struct {
	CommentID int64  `json:"comment_id"`
	Action    string `json:"action"`
}

// Execute 实现 task.Executor。
func (e *Executor) Execute(ctx context.Context, t store.Task) (string, error) {
	site, err := e.store.GetSite(ctx, t.SiteID)
	if err != nil {
		return "", task.PermanentError(task.CodeTaskFailed, fmt.Errorf("load site %d: %w", t.SiteID, err))
	}
	// 执行前复核站点归属：确认/排队期间用户可能已被撤销授权（重构文档 §4.4.7）。
	if t.UserID > 0 {
		sites, listErr := e.store.ListSitesForUser(ctx, t.UserID)
		if listErr != nil {
			return "", task.RetryableError(task.CodeTaskFailed, 0, listErr)
		}
		allowed := false
		for _, candidate := range sites {
			if candidate.ID == site.ID {
				allowed = true
				break
			}
		}
		if !allowed {
			if e.logger != nil {
				e.logger.Warn("task denied: site access revoked",
					"event", "action.denied", "task_id", t.ID, "site_id", site.ID, "user_id", t.UserID)
			}
			return "", task.PermanentError("PERM_SITE_SCOPE_DENIED",
				fmt.Errorf("relay: user %d no longer has access to site %d", t.UserID, site.ID))
		}
	}
	username, appPassword, err := openCredential(e.cipher, site)
	if err != nil {
		return "", task.PermanentError("SITE_CREDENTIALS_INVALID", err)
	}
	client, err := e.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := wpclient.CodeOf(err)
		if code == "" {
			code = "SITE_SSRF_BLOCKED"
		}
		return "", task.PermanentError(code, err)
	}

	switch t.Action {
	case actionPostPublish:
		return e.publish(ctx, client, t)
	case actionPostTrash:
		return e.trash(ctx, client, t)
	case actionPostUpdate:
		return e.update(ctx, client, t)
	case actionCommentApprove, actionCommentSpam, actionCommentTrash:
		return e.moderateComment(ctx, client, t)
	case actionMediaUpload:
		return e.uploadMedia(ctx, client, t)
	case actionPostCreate:
		return e.createDraft(ctx, client, t)
	case actionPlanRun:
		return e.runPlan(ctx, client, t)
	case actionPostAttachImage:
		return e.attachImage(ctx, client, t)
	case actionPostSetSEO:
		return e.setSEO(ctx, client, t)
	default:
		return "", task.PermanentError(task.CodeToolNotAllowed,
			fmt.Errorf("unsupported task action %q", t.Action))
	}
}

type attachImagePayload struct {
	PostID  int64  `json:"post_id"`
	MediaID int64  `json:"media_id"`
	URL     string `json:"url"`
	Alt     string `json:"alt"`
	Caption string `json:"caption"`
}

func (e *Executor) attachImage(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var payload attachImagePayload
	if err := json.Unmarshal([]byte(t.PayloadJSON), &payload); err != nil {
		return "", task.PermanentError("INPUT_INVALID_TYPE", err)
	}
	post, err := client.AttachImage(ctx, payload.PostID, wpclient.AttachImageRequest{
		MediaID: payload.MediaID, URL: payload.URL, Alt: payload.Alt, Caption: payload.Caption,
	}, t.IdempotencyKey)
	if err != nil {
		return "", classifyExecutionError(err)
	}
	return fmt.Sprintf(`{"post_id":%d,"status":%q}`, post.ID, post.Status), nil
}

type setSEOPayload struct {
	PostID       int64  `json:"post_id"`
	Title        string `json:"seo_title"`
	Description  string `json:"seo_description"`
	FocusKeyword string `json:"focus_keyword"`
}

func (e *Executor) setSEO(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var payload setSEOPayload
	if err := json.Unmarshal([]byte(t.PayloadJSON), &payload); err != nil {
		return "", task.PermanentError("INPUT_INVALID_TYPE", err)
	}
	seo, err := client.SetSEO(ctx, payload.PostID, wpclient.SEORequest{
		Title: payload.Title, Description: payload.Description, FocusKeyword: payload.FocusKeyword,
	}, t.IdempotencyKey)
	if err != nil {
		return "", classifyExecutionError(err)
	}
	return fmt.Sprintf(`{"post_id":%d,"seo_title":%q}`, seo.ID, seo.Title), nil
}

type mediaUploadPayload struct {
	URL string `json:"url"`
}

func (e *Executor) uploadMedia(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var payload mediaUploadPayload
	if err := json.Unmarshal([]byte(t.PayloadJSON), &payload); err != nil {
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("decode media payload: %w", err))
	}
	if strings.TrimSpace(payload.URL) == "" {
		return "", task.PermanentError("WP_INVALID_PARAM", errors.New("media payload has no url"))
	}
	data, filename, mime, err := downloadImage(ctx, payload.URL, e.cfg.SSRFAllowPrivateNetworks)
	if err != nil {
		return "", task.PermanentError("SITE_UNREACHABLE", err)
	}
	media, err := client.UploadMedia(ctx, wpclient.UploadMediaParams{
		Filename: filename, MimeType: mime, DataBase64: base64.StdEncoding.EncodeToString(data),
	}, t.IdempotencyKey)
	if err != nil {
		return "", classifyExecutionError(err)
	}
	result, err := json.Marshal(map[string]any{
		"id": media.ID, "url": media.URL, "filename": media.Filename,
	})
	if err != nil {
		return "", task.PermanentError(task.CodeInternal, err)
	}
	e.auditSuccess(ctx, t, fmt.Sprintf(`{"action":%q,"media_id":%d,"url":%q}`, t.Action, media.ID, media.URL))
	return string(result), nil
}

type createDraftPayload struct {
	Type          string `json:"type"`
	Title         string `json:"title"`
	Content       string `json:"content"`
	Excerpt       string `json:"excerpt"`
	Slug          string `json:"slug"`
	ContentFormat string `json:"content_format"`
}

func (e *Executor) createDraft(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var payload createDraftPayload
	if err := json.Unmarshal([]byte(t.PayloadJSON), &payload); err != nil {
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("decode draft payload: %w", err))
	}
	post, err := client.CreatePost(ctx, wpclient.CreatePostRequest{
		Type:          payload.Type,
		Title:         payload.Title,
		Content:       payload.Content,
		Excerpt:       payload.Excerpt,
		Slug:          payload.Slug,
		ContentFormat: payload.ContentFormat,
	}, t.IdempotencyKey)
	if err != nil {
		return "", classifyExecutionError(err)
	}
	result, err := json.Marshal(map[string]any{"id": post.ID, "status": post.Status, "title": post.Title})
	if err != nil {
		return "", task.PermanentError(task.CodeInternal, err)
	}
	e.auditSuccess(ctx, t, fmt.Sprintf(`{"action":%q,"post_id":%d,"status":%q}`, t.Action, post.ID, post.Status))
	return string(result), nil
}

func (e *Executor) publish(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var payload publishPayload
	if err := json.Unmarshal([]byte(t.PayloadJSON), &payload); err != nil {
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("decode publish payload: %w", err))
	}
	status := payload.Status
	if status == "" {
		status = "publish"
	}
	post, err := client.PublishPost(ctx, payload.PostID, wpclient.PublishRequest{
		Status:  status,
		DateGMT: payload.DateGMT,
	}, t.IdempotencyKey)
	if err != nil {
		return "", classifyExecutionError(err)
	}
	result, err := json.Marshal(map[string]any{
		"id":       post.ID,
		"status":   post.Status,
		"link":     post.Link,
		"modified": post.ModifiedGMT,
	})
	if err != nil {
		return "", task.PermanentError(task.CodeInternal, err)
	}
	e.auditSuccess(ctx, t, fmt.Sprintf(`{"action":%q,"post_id":%d,"status":%q}`, t.Action, post.ID, post.Status))
	return string(result), nil
}

func (e *Executor) trash(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var payload trashPayload
	if err := json.Unmarshal([]byte(t.PayloadJSON), &payload); err != nil {
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("decode trash payload: %w", err))
	}
	result, err := client.TrashPost(ctx, payload.PostID, false, t.IdempotencyKey)
	if err != nil {
		return "", classifyExecutionError(err)
	}
	encoded, err := json.Marshal(map[string]any{
		"id":      result.ID,
		"status":  result.Status,
		"changed": result.Changed,
	})
	if err != nil {
		return "", task.PermanentError(task.CodeInternal, err)
	}
	e.auditSuccess(ctx, t, fmt.Sprintf(`{"action":%q,"post_id":%d,"changed":%t}`, t.Action, result.ID, result.Changed))
	return string(encoded), nil
}

// update 执行 PATCH /posts/{id}。ExpectedModifiedGMT 非空时作为乐观并发头透传。
func (e *Executor) update(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var payload updateTaskPayload
	if err := json.Unmarshal([]byte(t.PayloadJSON), &payload); err != nil {
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("decode update payload: %w", err))
	}
	if payload.PostID <= 0 {
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("update payload has no post_id"))
	}
	post, err := client.UpdatePost(ctx, payload.PostID, payload.Update, payload.ExpectedModifiedGMT, t.IdempotencyKey)
	if err != nil {
		return "", classifyExecutionError(err)
	}
	encoded, err := json.Marshal(map[string]any{
		"id":       post.ID,
		"status":   post.Status,
		"title":    post.Title,
		"modified": post.ModifiedGMT,
	})
	if err != nil {
		return "", task.PermanentError(task.CodeInternal, err)
	}
	e.auditSuccess(ctx, t, fmt.Sprintf(`{"action":%q,"post_id":%d,"status":%q}`, t.Action, post.ID, post.Status))
	return string(encoded), nil
}

func (e *Executor) moderateComment(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var payload commentPayload
	if err := json.Unmarshal([]byte(t.PayloadJSON), &payload); err != nil {
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("decode comment payload: %w", err))
	}
	action := wpclient.CommentStatusAction(payload.Action)
	switch action {
	case wpclient.CommentApprove, wpclient.CommentSpam, wpclient.CommentTrash:
	default:
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("unsupported comment action %q", payload.Action))
	}

	result, err := client.ModerateComment(ctx, payload.CommentID, action, t.IdempotencyKey)
	if err != nil {
		return "", classifyExecutionError(err)
	}
	encoded, err := json.Marshal(map[string]any{
		"id":      result.ID,
		"status":  result.Status,
		"changed": result.Changed,
	})
	if err != nil {
		return "", task.PermanentError(task.CodeInternal, err)
	}
	e.auditSuccess(ctx, t, fmt.Sprintf(`{"action":%q,"comment_id":%d,"status":%q}`,
		t.Action, result.ID, result.Status))
	return string(encoded), nil
}

// classifyExecutionError 把 wpclient 错误转成任务错误：可重试的进入重试，其余标记永久失败。
// 幂等键保证「请求可能已执行」时重试是安全的；真正无法判定的超时由 Worker 按 NEEDS_RECONCILIATION 处理。
func classifyExecutionError(err error) error {
	code := wpclient.CodeOf(err)
	if code == "" {
		code = task.CodeTaskFailed
	}
	if wpclient.IsRetryable(err) {
		return task.RetryableError(code, retryAfterOf(err), err)
	}
	return task.PermanentError(code, err)
}

// retryAfterOf 从插件错误信封里提取 Retry-After（JSON 数字可能是 float64 或 int）。
func retryAfterOf(err error) time.Duration {
	var wpErr *wpclient.Error
	if !errors.As(err, &wpErr) || wpErr.Details == nil {
		return 0
	}
	switch value := wpErr.Details["retry_after"].(type) {
	case float64:
		if value > 0 {
			return time.Duration(value) * time.Second
		}
	case int:
		if value > 0 {
			return time.Duration(value) * time.Second
		}
	case int64:
		if value > 0 {
			return time.Duration(value) * time.Second
		}
	}
	return 0
}

// auditSuccess 记录任务执行成功（写操作必须留痕，见 docs/observability.md 5.1）。
func (e *Executor) auditSuccess(ctx context.Context, t store.Task, metadata string) {
	in := store.AuditInput{
		ActorType:    "system",
		SiteID:       &t.SiteID,
		TaskID:       &t.ID,
		EventType:    "task.succeeded",
		Result:       store.AuditResultSuccess,
		MetadataJSON: metadata,
	}
	if err := e.store.AppendAudit(ctx, in); err != nil {
		e.logger.Error("audit write failed",
			"event", "audit.write_failed", "task_id", t.ID, "error", err.Error())
	}
}

// runPlan 顺序执行多步骤任务的步骤，逐步落状态；失败即停止并记录失败步骤。
func (e *Executor) runPlan(ctx context.Context, client WPClient, t store.Task) (string, error) {
	var plan assistantPlan
	if err := json.Unmarshal([]byte(t.PayloadJSON), &plan); err != nil {
		return "", task.PermanentError("WP_INVALID_PARAM", fmt.Errorf("decode plan: %w", err))
	}
	steps, err := e.store.ListTaskSteps(ctx, t.ID)
	if err != nil {
		return "", task.RetryableError(task.CodeTaskFailed, 0, err)
	}
	results := make(map[string]string, len(steps))
	for _, step := range steps {
		if step.Status == store.TaskStepSucceeded || step.Status == store.TaskStepSkipped {
			results[step.StepType] = step.OutputJSON
			continue
		}
		if err := e.store.UpdateTaskStep(ctx, step.ID, store.TaskStepRunning, "", ""); err != nil {
			return "", task.RetryableError(task.CodeTaskFailed, 0, err)
		}
		output, code, runErr := e.runPlanStep(ctx, client, t, step, results)
		if runErr != nil {
			_ = e.store.UpdateTaskStep(ctx, step.ID, store.TaskStepFailed, "", code)
			return "", task.PermanentError(code, fmt.Errorf("plan step %d (%s): %w", step.StepNo, step.StepType, runErr))
		}
		results[step.StepType] = output
		if err := e.store.UpdateTaskStep(ctx, step.ID, store.TaskStepSucceeded, output, ""); err != nil {
			return "", task.RetryableError(task.CodeTaskFailed, 0, err)
		}
	}
	return fmt.Sprintf(`{"steps":%d}`, len(steps)), nil
}

// runPlanStep 按类型执行单个步骤，返回输出 JSON 与错误码。
func (e *Executor) runPlanStep(ctx context.Context, client WPClient, t store.Task, step store.TaskStep, results map[string]string) (string, string, error) {
	var input map[string]any
	if err := json.Unmarshal([]byte(step.InputJSON), &input); err != nil {
		return "", "INPUT_INVALID_TYPE", err
	}
	switch step.StepType {
	case "create_post":
		post, err := client.CreatePost(ctx, wpclient.CreatePostRequest{
			Type:    stringValue(input["type"]),
			Title:   stringValue(input["title"]),
			Content: stringValue(input["content"]),
			Status:  "draft",
		}, t.IdempotencyKey+"-"+strconv.Itoa(step.StepNo))
		if err != nil {
			return "", classifyCode(err), err
		}
		return fmt.Sprintf(`{"post_id":%d,"status":%q}`, post.ID, post.Status), "", nil
	case "update_post":
		content := stringValue(input["content"])
		update := wpclient.UpdatePostRequest{Content: &content}
		post, err := client.UpdatePost(ctx, intValue(input["post_id"]), update, "",
			t.IdempotencyKey+"-"+strconv.Itoa(step.StepNo))
		if err != nil {
			return "", classifyCode(err), err
		}
		return fmt.Sprintf(`{"post_id":%d,"status":%q}`, post.ID, post.Status), "", nil
	case "attach_image":
		post, err := client.AttachImage(ctx, intValue(input["post_id"]), wpclient.AttachImageRequest{
			MediaID: intValue(input["media_id"]), URL: stringValue(input["url"]),
		}, t.IdempotencyKey+"-"+strconv.Itoa(step.StepNo))
		if err != nil {
			return "", classifyCode(err), err
		}
		return fmt.Sprintf(`{"post_id":%d}`, post.ID), "", nil
	case "upload_media":
		data, filename, mime, err := downloadMedia(ctx, stringValue(input["url"]), false)
		if err != nil {
			return "", "SITE_UNREACHABLE", err
		}
		media, err := client.UploadMedia(ctx, wpclient.UploadMediaParams{
			Filename: filename, MimeType: mime, DataBase64: string(data),
		}, t.IdempotencyKey+"-"+strconv.Itoa(step.StepNo))
		if err != nil {
			return "", classifyCode(err), err
		}
		return fmt.Sprintf(`{"media_id":%d,"url":%q}`, media.ID, media.URL), "", nil
	case "set_seo":
		seo, err := client.SetSEO(ctx, intValue(input["post_id"]), wpclient.SEORequest{
			Title: stringValue(input["seo_title"]), Description: stringValue(input["seo_description"]),
			FocusKeyword: stringValue(input["focus_keyword"]),
		}, t.IdempotencyKey+"-"+strconv.Itoa(step.StepNo))
		if err != nil {
			return "", classifyCode(err), err
		}
		return fmt.Sprintf(`{"post_id":%d,"seo_title":%q}`, seo.ID, seo.Title), "", nil
	case "verify_post":
		post, err := client.GetPost(ctx, intValue(input["post_id"]))
		if err != nil {
			return "", classifyCode(err), err
		}
		return fmt.Sprintf(`{"post_id":%d,"status":%q}`, post.ID, post.Status), "", nil
	default:
		return "", "INPUT_OUT_OF_RANGE", fmt.Errorf("unsupported step type %q", step.StepType)
	}
}

func stringValue(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

func intValue(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case string:
		parsed, _ := strconv.ParseInt(typed, 10, 64)
		return parsed
	default:
		return 0
	}
}

// classifyCode 把执行错误转成稳定错误码。
func classifyCode(err error) string {
	if code := wpclient.CodeOf(err); code != "" {
		return code
	}
	return "SITE_UNREACHABLE"
}
