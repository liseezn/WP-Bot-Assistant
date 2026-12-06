package relay

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/channel"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// inboundMessageType 把通道事件名映射为 inbound_messages.message_type 的枚举值
// （text/image/file/voice/unknown）。
func inboundMessageType(kind string) string {
	return strings.TrimPrefix(kind, "message.")
}

// HandleMedia 处理微信原生图片/语音/文件消息：下载解密后上传媒体库或转写为草稿。
func (p *Processor) HandleMedia(ctx context.Context, in Inbound, kind string, payload map[string]any) Reply {
	requestID := newRequestID()
	p.logger.Info("media message received",
		"event", "message.received", "request_id", requestID,
		"external_message_id", in.ExternalMessageID, "message_type", kind)

	account, err := p.store.EnsureChannelAccount(ctx, ProviderDefault, ChannelAccountDefault)
	if err != nil {
		return p.internalError(requestID, "ensure channel account", err)
	}
	_, duplicate, err := p.store.RecordInbound(ctx, store.RecordInboundInput{
		ChannelAccountID:  account.ID,
		ExternalMessageID: in.ExternalMessageID,
		ExternalUserID:    in.ExternalUserID,
		MessageType:       inboundMessageType(kind),
		PayloadSHA256:     sha256Hex(fmt.Sprintf("%v", payload)),
		DedupExpiresAt: p.now().UTC().
			Add(time.Duration(p.rt().DedupRetentionHours) * time.Hour).
			Format(timeFormat),
	})
	if err != nil {
		return p.internalError(requestID, "record inbound", err)
	}
	if duplicate {
		return Reply{RequestID: requestID, Replayed: true}
	}

	principal, found, err := p.store.FindPrincipal(ctx, account.ID, in.ExternalUserID)
	if err != nil {
		return p.internalError(requestID, "find principal", err)
	}
	if !found || principal.Status != store.PrincipalStatusActive {
		code := "AUTH_PRINCIPAL_UNBOUND"
		if found {
			code = "AUTH_PRINCIPAL_REVOKED"
		}
		return p.fail(requestID, code, friendlyError(code))
	}
	sites, err := p.store.ListSitesForUser(ctx, principal.UserID)
	if err != nil || len(sites) == 0 {
		return p.fail(requestID, "PERM_SITE_SCOPE_DENIED", friendlyError("PERM_SITE_SCOPE_DENIED"))
	}
	site := sites[0]
	if defaultID, ok, _ := p.store.GetDefaultSiteID(ctx, principal.UserID); ok {
		for _, candidate := range sites {
			if candidate.ID == defaultID {
				site = candidate
				break
			}
		}
	}

	media := channel.ParseInboundMedia(payload)

	if media.FullURL == "" && media.MediaRef == "" {
		return p.fail(requestID, "CHANNEL_UNSUPPORTED_MESSAGE", "未能解析该媒体消息，请重发或改用文字。")
	}
	data, err := channel.DownloadInboundMedia(ctx, media)
	if err != nil {
		p.logger.Warn("inbound media download failed", "event", "media.download_failed",
			"request_id", requestID, "error", err.Error())
		return p.fail(requestID, "SITE_UNREACHABLE", "下载媒体失败，请重发。")
	}
	switch kind {
	case channel.EventMessageImage:
		return p.handleInboundImage(ctx, data, site, principal, requestID)
	case channel.EventMessageVoice:
		// 语音直接上传媒体库；SILK/AMR 浏览器不能播放，配置了 AUDIO_CONVERT_CMD 时先转 MP3。
		transcript := payloadString(payload, "recogn_text")
		filename := "wechat-" + requestID + extForAudio(data)
		mime := sniffAudioMime(data)
		if p.cfg.AudioConvertCmd != "" && !isWebPlayableAudio(mime) {
			if converted, convErr := convertAudio(ctx, p.cfg.AudioConvertCmd, data, extForAudio(data)); convErr == nil {
				data, mime, filename = converted, "audio/mpeg", "wechat-"+requestID+".mp3"
			} else {
				p.logger.Warn("audio conversion failed",
					"event", "media.convert_failed", "request_id", requestID, "error", convErr.Error())
			}
		}
		return p.uploadInboundMedia(ctx, data, filename, mime, "语音", transcript, site, principal, requestID)
	case channel.EventMessageFile:
		filename := payloadString(payload, "file_name")
		return p.uploadInboundMedia(ctx, data, filenameOrDefault(filename, requestID), mimeFromFilename(filename), "文件", "", site, principal, requestID)
	default:
		return p.fail(requestID, "CHANNEL_UNSUPPORTED_MESSAGE", "暂不支持该消息类型。")
	}
}

// uploadInboundMedia 把下载到的媒体上传到 WordPress 媒体库并回复 ID/URL。
func (p *Processor) uploadInboundMedia(
	ctx context.Context, data []byte, filename, mime, label, transcript string,
	site store.Site, principal store.Principal, requestID string,
) Reply {
	username, appPassword, err := p.credentials(site)
	if err != nil {
		return p.fail(requestID, "SITE_CREDENTIALS_INVALID", friendlyError("SITE_CREDENTIALS_INVALID"))
	}
	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := errorCodeOf(err, "SITE_SSRF_BLOCKED")
		return p.fail(requestID, code, friendlyError(code))
	}
	writeCtx, cancel := context.WithTimeout(ctx, 3*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	media, err := client.UploadMedia(writeCtx, wpclient.UploadMediaParams{
		Filename: filename, MimeType: mime, DataBase64: string(data),
	}, "wechat-media-"+requestID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		return p.fail(requestID, code, friendlyError(code))
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "media.uploaded", &[]string{"media"}[0], nil,
		fmt.Sprintf(`{"media_id":%d,"mime":%q}`, media.ID, media.MimeType))
	text := fmt.Sprintf("%s已上传到媒体库（ID %d）：\n%s", label, media.ID, media.URL)
	if !isWebPlayableAudio(media.MimeType) {
		text += "\n（原始格式，网页可能无法直接播放）"
	}
	if strings.TrimSpace(transcript) != "" {
		text += "\n转写：" + truncateRunes(transcript, 200)
	}
	return Reply{RequestID: requestID, Segments: splitSegments(text)}
}

// isWebPlayableAudio 判断浏览器能否直接播放该音频格式。
func isWebPlayableAudio(mime string) bool {
	switch mime {
	case "audio/mpeg", "audio/mp4", "audio/aac", "audio/ogg", "audio/wav", "audio/x-wav", "audio/webm":
		return true
	default:
		return false
	}
}

// convertAudio 用外部命令把语音转成 MP3（命令模板支持 {in}/{out} 占位符）。
func convertAudio(ctx context.Context, template string, data []byte, ext string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "wpbot-audio-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	inPath := filepath.Join(dir, "in"+ext)
	outPath := filepath.Join(dir, "out.mp3")
	if err := os.WriteFile(inPath, data, 0o600); err != nil {
		return nil, err
	}
	cmdLine := strings.ReplaceAll(template, "{in}", inPath)
	cmdLine = strings.ReplaceAll(cmdLine, "{out}", outPath)
	execCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(execCtx, "sh", "-c", cmdLine)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	converted, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	if len(converted) == 0 {
		return nil, fmt.Errorf("relay: converted file is empty")
	}
	return converted, nil
}

// sniffAudioMime 按文件头识别微信常见语音格式（SILK/AMR），兜底 audio/mpeg。
func sniffAudioMime(data []byte) string {
	head := string(data)
	switch {
	case strings.HasPrefix(head, "#!SILK_V3") || strings.HasPrefix(head, "#!SILK"):
		return "audio/silk"
	case strings.HasPrefix(head, "#!AMR"):
		return "audio/amr"
	case strings.HasPrefix(head, "ID3"):
		return "audio/mpeg"
	default:
		return "audio/mpeg"
	}
}

func extForAudio(data []byte) string {
	switch sniffAudioMime(data) {
	case "audio/silk":
		return ".silk"
	case "audio/amr":
		return ".amr"
	default:
		return ".mp3"
	}
}

// mimeFromFilename 按扩展名推断常见媒体类型。
func mimeFromFilename(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(lower, ".png"):
		return "image/png"
	case strings.HasSuffix(lower, ".gif"):
		return "image/gif"
	case strings.HasSuffix(lower, ".webp"):
		return "image/webp"
	case strings.HasSuffix(lower, ".mp3"):
		return "audio/mpeg"
	case strings.HasSuffix(lower, ".m4a"):
		return "audio/mp4"
	case strings.HasSuffix(lower, ".amr"):
		return "audio/amr"
	case strings.HasSuffix(lower, ".silk"):
		return "audio/silk"
	case strings.HasSuffix(lower, ".wav"):
		return "audio/wav"
	case strings.HasSuffix(lower, ".ogg"):
		return "audio/ogg"
	case strings.HasSuffix(lower, ".mp4"):
		return "video/mp4"
	case strings.HasSuffix(lower, ".mov"):
		return "video/quicktime"
	case strings.HasSuffix(lower, ".pdf"):
		return "application/pdf"
	case strings.HasSuffix(lower, ".zip"):
		return "application/zip"
	case strings.HasSuffix(lower, ".txt"):
		return "text/plain"
	default:
		return "application/octet-stream"
	}
}

func filenameOrDefault(name, requestID string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "wechat-file-" + requestID
	}
	return truncateRunes(name, 120)
}

// payloadString 读取 payload 里的字符串字段。
func payloadString(payload map[string]any, key string) string {
	if value, ok := payload[key].(string); ok {
		return value
	}
	return ""
}

func (p *Processor) handleInboundImage(ctx context.Context, data []byte, site store.Site, principal store.Principal, requestID string) Reply {
	mime := http.DetectContentType(data)
	ext := ".png"
	switch mime {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/gif":
		ext = ".gif"
	case "image/webp":
		ext = ".webp"
	default:
		return p.fail(requestID, "CHANNEL_UNSUPPORTED_MESSAGE", "图片格式不支持（仅 JPEG/PNG/GIF/WebP）。")
	}
	username, appPassword, err := p.credentials(site)
	if err != nil {
		return p.fail(requestID, "SITE_CREDENTIALS_INVALID", friendlyError("SITE_CREDENTIALS_INVALID"))
	}
	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := errorCodeOf(err, "SITE_SSRF_BLOCKED")
		return p.fail(requestID, code, friendlyError(code))
	}
	writeCtx, cancel := context.WithTimeout(ctx, time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	media, err := client.UploadMedia(writeCtx, wpclient.UploadMediaParams{
		Filename: "wechat-" + requestID + ext, MimeType: mime, DataBase64: string(data),
	}, "wechat-image-"+requestID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		return p.fail(requestID, code, friendlyError(code))
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "media.uploaded", &[]string{"media"}[0], nil,
		fmt.Sprintf(`{"media_id":%d,"mime":%q}`, media.ID, media.MimeType))
	return Reply{RequestID: requestID, Segments: splitSegments(fmt.Sprintf(
		"图片已上传到媒体库（ID %d）：\n%s\n\n可回复「创建文章 标题|<img src=\"%s\">」把图片插入草稿。",
		media.ID, media.URL, media.URL))}
}

func (p *Processor) handleInboundVoice(ctx context.Context, data []byte, site store.Site, principal store.Principal, requestID string) Reply {
	if p.sttClient == nil {
		return p.fail(requestID, "AI_DISABLED", "语音转写未启用：请先配置 STT Provider。")
	}
	if !p.aiEnabled() {
		return p.fail(requestID, "AI_DISABLED", "语音成文需要启用 AI（转写 + 润色）。")
	}
	text, err := p.sttClient.Transcribe(ctx, data, "wechat-"+requestID+".m4a")
	if err != nil {
		p.logger.Warn("voice transcribe failed", "event", "voice.transcribe_failed", "request_id", requestID, "error", err.Error())
		return p.fail(requestID, "AI_UPSTREAM_ERROR", "语音转写失败，请重发或改用文字。")
	}
	title, content, err := p.polishTranscript(ctx, text)
	if err != nil {
		return p.fail(requestID, "AI_UPSTREAM_ERROR", "润色失败："+err.Error())
	}
	return p.proposeVoiceDraft(ctx, title, content, site, principal, requestID)
}
