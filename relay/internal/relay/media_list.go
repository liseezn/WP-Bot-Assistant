package relay

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// handleMediaList 处理「媒体 [页]」：列出媒体库附件。
func (p *Processor) handleMediaList(ctx context.Context, page int, mediaType string, site store.Site, requestID string) Reply {
	if page <= 0 {
		page = 1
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
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	list, err := client.ListMedia(callCtx, page, 10, mediaType)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		return p.fail(requestID, code, friendlyError(code))
	}
	return Reply{RequestID: requestID, Segments: splitSegments(renderMediaList(site.Name, list, page))}
}

// renderMediaList 渲染附件列表（每行：ID · 类型 · 标题 · 日期 · URL）。
func renderMediaList(siteName string, list wpclient.MediaList, page int) string {
	if len(list.Items) == 0 {
		return fmt.Sprintf("%s媒体库第 %d 页没有附件。", siteLine(siteName), page)
	}
	lines := make([]string, 0, len(list.Items)+1)
	lines = append(lines, fmt.Sprintf("%s媒体库第 %d 页（共 %d 条）：", siteLine(siteName), page, list.Total))
	for _, item := range list.Items {
		kind := mediaKind(item.Mime)
		date := ""
		if len(item.Date) >= 10 {
			date = item.Date[:10]
		}
		lines = append(lines, fmt.Sprintf("· #%d [%s] %s %s\n  %s", item.ID, kind, truncateRunes(item.Title, 40), date, item.URL))
	}
	return strings.Join(lines, "\n")
}

func mediaKind(mime string) string {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return "图片"
	case strings.HasPrefix(mime, "audio/"):
		return "音频"
	case strings.HasPrefix(mime, "video/"):
		return "视频"
	case strings.HasPrefix(mime, "application/pdf"):
		return "PDF"
	default:
		return "文件"
	}
}
