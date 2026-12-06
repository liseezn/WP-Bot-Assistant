package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// transcribeAudio 下载音频并转写；供「转写」与「语音成文」共用。
func (p *Processor) transcribeAudio(ctx context.Context, rawURL string) (string, error) {
	data, filename, _, err := p.fetchAudio(ctx, rawURL)
	if err != nil {
		return "", fmt.Errorf("下载音频：%w", err)
	}
	if p.sttClient == nil {
		return "", errVoiceDisabled
	}
	return p.sttClient.Transcribe(ctx, data, filename)
}

var errVoiceDisabled = fmt.Errorf("语音转写未启用：请配置 STT Provider")

// handleTranscribe 只做转写：返回转写文本。
func (p *Processor) handleTranscribe(ctx context.Context, cmd command, principal store.Principal, requestID string) Reply {
	if strings.TrimSpace(cmd.mediaURL) == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "请提供音频地址：转写 <URL>")
	}
	text, err := p.transcribeAudio(ctx, cmd.mediaURL)
	if err != nil {
		p.logger.Warn("transcribe failed", "event", "voice.transcribe_failed", "request_id", requestID, "error", err.Error())
		if err == errVoiceDisabled {
			return p.fail(requestID, "AI_DISABLED", err.Error())
		}
		return p.fail(requestID, "AI_UPSTREAM_ERROR", "语音转写失败："+err.Error())
	}
	p.logger.Info("voice transcribed", "event", "voice.transcribed", "request_id", requestID, "chars", len(text))
	return Reply{RequestID: requestID, Segments: splitSegments(fmt.Sprintf("转写结果：\n%s", text))}
}

// handleVoiceDraft 完整语音链路：转写 → 润色 → 预览确认 → 保存草稿。
func (p *Processor) handleVoiceDraft(
	ctx context.Context, cmd command, site store.Site, principal store.Principal, requestID string,
) Reply {
	if strings.TrimSpace(cmd.mediaURL) == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "请提供音频地址：语音成文 <URL>")
	}
	if !p.aiEnabled() {
		return p.fail(requestID, "AI_DISABLED", "语音成文需要启用 AI（转写 + 润色）")
	}
	text, err := p.transcribeAudio(ctx, cmd.mediaURL)
	if err != nil {
		p.logger.Warn("voice draft transcribe failed", "event", "voice.transcribe_failed", "request_id", requestID, "error", err.Error())
		if err == errVoiceDisabled {
			return p.fail(requestID, "AI_DISABLED", err.Error())
		}
		return p.fail(requestID, "AI_UPSTREAM_ERROR", "语音转写失败："+err.Error())
	}
	title, content, err := p.polishTranscript(ctx, text)
	if err != nil {
		p.logger.Warn("polish failed", "event", "voice.polish_failed", "request_id", requestID, "error", err.Error())
		return p.fail(requestID, "AI_UPSTREAM_ERROR", "润色失败："+err.Error())
	}

	return p.proposeVoiceDraft(ctx, title, content, site, principal, requestID)
}

// proposeVoiceDraft 把润色后的标题/正文转换为待确认的草稿创建。
func (p *Processor) proposeVoiceDraft(
	ctx context.Context, title, content string, site store.Site, principal store.Principal, requestID string,
) Reply {
	payloadJSON, _ := json.Marshal(map[string]any{
		"type": "post", "title": title, "content": content,
	})
	action := actionPostCreate
	payloadHash, hashErr := confirm.HashPayload(action, targetTypePost, "new", string(payloadJSON))
	if hashErr != nil {
		return p.internalError(requestID, "hash payload", hashErr)
	}
	idempotencyKey := confirm.TaskIdempotencyKey(principal.ID, site.ID, action, payloadHash)
	summary := fmt.Sprintf("将保存语音转写草稿\n站点：%s\n标题：%s\n正文：%s",
		siteLine(site.Name), truncateRunes(title, 60), truncateRunes(content, 120))

	confirmation, proposeErr := p.confirmer.Propose(ctx, confirm.Proposal{
		PrincipalID:    principal.ID,
		RelayUserID:    principal.UserID,
		SiteID:         site.ID,
		ActionType:     action,
		TargetType:     targetTypePost,
		TargetID:       "new",
		PayloadJSON:    string(payloadJSON),
		Summary:        summary,
		IdempotencyKey: idempotencyKey,
	})
	if proposeErr != nil {
		return p.internalError(requestID, "propose confirmation", proposeErr)
	}
	if reply, ok := p.tryAutoConfirm(ctx, confirmation, site, principal, requestID); ok {
		return reply
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.created",
		&[]string{targetTypePost}[0], &[]string{"new"}[0],
		fmt.Sprintf(`{"action":%q,"confirmation_id":%d}`, action, confirmation.ID))

	ttl := int(p.confirmer.TTLValue() / time.Second)
	if ttl <= 0 {
		ttl = int(confirm.DefaultTTL / time.Second)
	}
	return Reply{RequestID: requestID, Segments: splitSegments(confirmationProposalText(summary, confirmation.ConfirmationCode, ttl))}
}

// polishTranscript 用 AI 把转写文本整理为 {title, content}。
func (p *Processor) polishTranscript(ctx context.Context, transcript string) (string, string, error) {
	engine := p.aiAssistant()
	if engine == nil {
		return "", "", fmt.Errorf("AI 未启用")
	}
	response, err := engine.provider.Complete(ctx, ai.Request{
		System: "你是 WordPress 文章助理。把下面的语音转写整理成一篇可发布的文章草稿。" +
			"只输出 JSON 对象，不要输出任何其它文字：{\"title\":\"标题\",\"content\":\"HTML 正文\"}。",
		User:            transcript,
		MaxOutputTokens: 2000,
	})
	if err != nil {
		return "", "", err
	}
	var out struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	body := strings.TrimSpace(response.Content)
	if start := strings.Index(body, "{"); start >= 0 {
		body = body[start:]
		if end := strings.LastIndex(body, "}"); end >= 0 {
			body = body[:end+1]
		}
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		return "", "", fmt.Errorf("解析润色结果失败")
	}
	if strings.TrimSpace(out.Title) == "" || strings.TrimSpace(out.Content) == "" {
		return "", "", fmt.Errorf("润色结果不完整")
	}
	return strings.TrimSpace(out.Title), strings.TrimSpace(out.Content), nil
}
