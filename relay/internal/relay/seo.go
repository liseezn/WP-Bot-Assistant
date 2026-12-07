package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// handleSEO 处理「seo <ID>」：读取文章 → 模型生成 SEO 字段 → 写入 Yoast。
func (p *Processor) handleSEO(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	if cmd.postID <= 0 {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "用法：seo 66")
	}
	engine := p.aiAssistant()
	if engine == nil || !p.aiEnabled() {
		return p.fail(requestID, "AI_DISABLED", "SEO 生成需要启用 AI（配置页开启并填好模型）。")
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

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	post, err := client.GetPost(readCtx, cmd.postID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		return p.fail(requestID, code, friendlyError(code))
	}

	prompt := fmt.Sprintf("标题：%s\n\n正文：%s", post.Title, truncateRunes(post.Content, 3000))
	response, aiErr := engine.provider.Complete(ctx, ai.Request{
		System: "你是中文 SEO 专家。根据文章生成 Yoast SEO 字段，只输出 JSON 对象，不要任何其它文字：" +
			`{"seo_title":"不超过 60 个字符","seo_description":"不超过 160 个字符","focus_keyword":"一个核心关键词"}`,
		User:            prompt,
		MaxOutputTokens: p.rt().AIMaxOutputTokens,
	})
	if aiErr != nil {
		code := ai.CodeOf(aiErr)
		if code == "" {
			code = ai.CodeProviderError
		}
		return p.fail(requestID, code, friendlyError(code))
	}
	fields, parseErr := parseSEOFields(response.Content)
	if parseErr != nil {
		return p.fail(requestID, "AI_INVALID_OUTPUT", friendlyError("AI_INVALID_OUTPUT"))
	}

	// 走统一动作层：与 AI 工具 wp_set_seo 完全相同的风险判断、确认与执行。
	return p.performWriteAction(ctx, actionPostSetSEO, actionArgs{
		PostID:         cmd.postID,
		SEOTitle:       fields.seoTitle,
		SEODescription: fields.seoDescription,
		FocusKeyword:   fields.focusKeyword,
	}, actionCall{Action: actionPostSetSEO, Caller: "command"}, "seo-"+requestID, site, principal, requestID)
}

type seoFields struct {
	seoTitle       string
	seoDescription string
	focusKeyword   string
}

// parseSEOFields 解析模型输出（容忍代码块/前后说明）并裁剪到 Yoast 建议长度。
func parseSEOFields(content string) (seoFields, error) {
	raw := strings.TrimSpace(content)
	if obj := extractFirstJSONObject(raw); obj != "" {
		raw = obj
	}
	var parsed struct {
		Title        string `json:"seo_title"`
		Description  string `json:"seo_description"`
		FocusKeyword string `json:"focus_keyword"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return seoFields{}, err
	}
	fields := seoFields{
		seoTitle:       truncateRunes(strings.TrimSpace(parsed.Title), 60),
		seoDescription: truncateRunes(strings.TrimSpace(parsed.Description), 160),
		focusKeyword:   truncateRunes(strings.TrimSpace(parsed.FocusKeyword), 40),
	}
	if fields.seoTitle == "" && fields.seoDescription == "" {
		return seoFields{}, fmt.Errorf("relay: empty seo fields")
	}
	return fields, nil
}
