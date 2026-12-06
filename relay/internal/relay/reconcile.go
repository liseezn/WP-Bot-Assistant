package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// ReconcileOutcome 是核对外部副作用后的三态结论。
type ReconcileOutcome string

const (
	// ReconcileSucceeded 确认外部操作已完成。
	ReconcileSucceeded ReconcileOutcome = "succeeded"
	// ReconcileNotOccurred 确认没有产生副作用，可安全重试。
	ReconcileNotOccurred ReconcileOutcome = "not_occurred"
	// ReconcileUnknown 无法判断，保持待核对。
	ReconcileUnknown ReconcileOutcome = "unknown"
)

// ReconcileResult 是核对结果（供管理台展示）。
type ReconcileResult struct {
	Outcome ReconcileOutcome `json:"outcome"`
	Detail  string           `json:"detail"`
}

// ReconcileTask 查询 WordPress 真实状态，判定 needs_reconciliation 任务的外部副作用。
//
// 只处理可验证的动作（publish/trash/update/comment.*）；其余动作返回 unknown。
func ReconcileTask(
	ctx context.Context,
	st *store.Store,
	cipher *secret.Cipher,
	cfg config.Config,
	logger *slog.Logger,
	factory ClientFactory,
	taskID int64,
) (ReconcileResult, error) {
	if logger == nil {
		logger = slog.Default()
	}
	task, err := st.GetTask(ctx, taskID)
	if err != nil {
		return ReconcileResult{}, err
	}
	if task.Status != store.TaskStatusNeedsReconciliation {
		return ReconcileResult{}, fmt.Errorf("relay: task %d is not in needs_reconciliation", taskID)
	}
	site, err := st.GetSite(ctx, task.SiteID)
	if err != nil {
		return ReconcileResult{}, err
	}
	username, appPassword, err := openCredential(cipher, site)
	if err != nil {
		return ReconcileResult{}, provisionError("SITE_CREDENTIALS_INVALID", err)
	}
	if factory == nil {
		factory = defaultClientFactory(cfg)
	}
	client, err := factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		return ReconcileResult{}, err
	}

	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Duration(cfg.WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()

	result := reconcileAction(queryCtx, client, task)
	if result.Outcome != ReconcileUnknown {
		note := strings.TrimSpace(result.Detail)
		if err := st.MarkTaskReconciled(ctx, taskID, string(result.Outcome), note); err != nil {
			return ReconcileResult{}, err
		}
	}
	logger.Info("task reconciled",
		"event", "task.reconciled", "task_id", taskID, "action", task.Action,
		"outcome", string(result.Outcome))
	return result, nil
}

// reconcileAction 按动作类型查询 WordPress 状态并给出结论。
func reconcileAction(ctx context.Context, client WPClient, task store.Task) ReconcileResult {
	var payload struct {
		PostID    int64 `json:"post_id"`
		CommentID int64 `json:"comment_id"`
	}
	_ = json.Unmarshal([]byte(task.PayloadJSON), &payload)

	switch task.Action {
	case "post.publish":
		post, err := client.GetPost(ctx, payload.PostID)
		if err != nil {
			return ReconcileResult{ReconcileUnknown, "读取文章失败：" + err.Error()}
		}
		if post.Status == "publish" {
			return ReconcileResult{ReconcileSucceeded, "文章已是发布状态"}
		}
		return ReconcileResult{ReconcileNotOccurred, "文章仍是 " + post.Status + "，未产生发布副作用"}
	case "post.trash":
		post, err := client.GetPost(ctx, payload.PostID)
		if err != nil {
			return ReconcileResult{ReconcileUnknown, "读取文章失败：" + err.Error()}
		}
		if post.Status == "trash" {
			return ReconcileResult{ReconcileSucceeded, "文章已在回收站"}
		}
		return ReconcileResult{ReconcileNotOccurred, "文章仍在 " + post.Status + "，未移入回收站"}
	case "post.update":
		post, err := client.GetPost(ctx, payload.PostID)
		if err != nil {
			return ReconcileResult{ReconcileUnknown, "读取文章失败：" + err.Error()}
		}
		if post.ModifiedGMT != "" && post.ModifiedGMT >= task.CreatedAt {
			return ReconcileResult{ReconcileSucceeded, "文章更新时间晚于任务创建时间"}
		}
		return ReconcileResult{ReconcileNotOccurred, "文章未在任务创建后更新"}
	case "comment.approve", "comment.spam", "comment.trash":
		comment, err := client.GetComment(ctx, payload.CommentID)
		if err != nil {
			return ReconcileResult{ReconcileUnknown, "读取评论失败：" + err.Error()}
		}
		wantStatus := map[string]string{
			"comment.approve": "approve", "comment.spam": "spam", "comment.trash": "trash",
		}[task.Action]
		if comment.Status == wantStatus {
			return ReconcileResult{ReconcileSucceeded, "评论已是 " + wantStatus + " 状态"}
		}
		return ReconcileResult{ReconcileNotOccurred, "评论仍是 " + comment.Status}
	default:
		return ReconcileResult{ReconcileUnknown, "该动作暂不支持自动核对，请人工确认"}
	}
}

// 保证 wpclient 包被引用（Post.ModifiedGMT 等类型来自该包）。
var _ = wpclient.Post{}
