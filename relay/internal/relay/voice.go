package relay

import (
	"context"
	"fmt"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// handleTranscribe 下载音频并转写为文本（语音输入的“转写”环节）。
//
// 润色、预览与确认/发布依赖 AI 与既有草稿确认流程，本命令先返回转写文本；
// 微信语音消息直接触发整条链路需等 iLink 语音负载验证后接入。
func (p *Processor) handleTranscribe(ctx context.Context, cmd command, principal store.Principal, requestID string) Reply {
	if strings.TrimSpace(cmd.mediaURL) == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "请提供音频地址：转写 <URL>")
	}
	if p.sttClient == nil {
		return p.fail(requestID, "AI_DISABLED", "语音转写未启用：请配置 STT Provider")
	}
	data, filename, _, err := p.fetchAudio(ctx, cmd.mediaURL)
	if err != nil {
		p.logger.Warn("audio fetch failed", "event", "voice.fetch_failed", "request_id", requestID, "error", err)
		return p.fail(requestID, "SITE_UNREACHABLE", "下载音频失败："+err.Error())
	}
	text, err := p.sttClient.Transcribe(ctx, data, filename)
	if err != nil {
		p.logger.Warn("transcribe failed", "event", "voice.transcribe_failed", "request_id", requestID, "error", err)
		return p.fail(requestID, "AI_UPSTREAM_ERROR", "语音转写失败："+err.Error())
	}
	p.logger.Info("voice transcribed", "event", "voice.transcribed", "request_id", requestID, "chars", len(text))
	return Reply{RequestID: requestID, Segments: splitSegments(fmt.Sprintf("转写结果：\n%s", text))}
}
