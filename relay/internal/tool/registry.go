// Package tool 定义 Relay 暴露给模型的封闭工具集合与参数校验。
//
// 契约见 docs/ai-tools.md：工具清单是封闭集合，未登记的名称一律拒绝；参数按
// JSON Schema 子集校验（只支持本项目实际用到的关键字），未知字段直接拒绝；
// site_id、principal_id、凭据等由 Relay 注入，模型既不能提供也不能覆盖。
//
// 本包只做“语法与形状”校验，不判断用户是否有权调用某个工具——授权由 relay 包
// 结合绑定关系、站点角色与 WordPress capability 在调用前重新确认。
package tool

import (
	"encoding/json"
	"strings"
)

// Risk 是工具风险等级（docs/ai-tools.md 第 2 节）。
type Risk int

const (
	// RiskReadOnly 是 R0：只读，不改变站点状态。
	RiskReadOnly Risk = iota
	// RiskLowWrite 是 R1：低风险写，影响范围小且可轻易撤销（草稿）。
	RiskLowWrite
	// RiskHighWrite 是 R2：高风险写，对外可见或涉及删除，默认要求确认。
	RiskHighWrite
)

// String 返回契约里的等级写法（R0/R1/R2）。
func (r Risk) String() string {
	switch r {
	case RiskReadOnly:
		return "R0"
	case RiskLowWrite:
		return "R1"
	case RiskHighWrite:
		return "R2"
	default:
		return "R?"
	}
}

// Write 报告该工具是否会改变站点状态。
func (r Risk) Write() bool { return r != RiskReadOnly }

// 工具名常量：与 docs/ai-tools.md 注册表逐字一致。
const (
	ToolGetSite         = "wp_get_site"
	ToolGetCapability   = "wp_get_capabilities"
	ToolListPosts       = "wp_list_posts"
	ToolGetPost         = "wp_get_post"
	ToolCreateDraft     = "wp_create_draft"
	ToolUpdatePost      = "wp_update_post"
	ToolPublishPost     = "wp_publish_post"
	ToolTrashPost       = "wp_trash_post"
	ToolListComments    = "wp_list_comments"
	ToolGetComment      = "wp_get_comment"
	ToolModerateComment = "wp_moderate_comment"
	ToolUploadMedia     = "wp_upload_media"
	ToolCreateShuoshuo  = "wp_create_shuoshuo"
	ToolSetSEO          = "wp_set_seo"
	ToolGetHelp         = "get_help"
	ToolListSites       = "wp_list_sites"
	ToolSwitchSite      = "wp_switch_site"
	ToolListEvents      = "wp_list_events"
	ToolGetTask         = "get_task_status"
	ToolListFriendPosts = "wp_list_friend_posts"
	ToolListMedia       = "wp_list_media"
	ToolAttachImage     = "wp_attach_image"
)

// Definition 是一个工具的完整契约。
//
// MinRole 只用于提示与审计（例如“该操作至少需要编辑角色”），不作为授权依据；
// 真正的判断在 relay 与 WordPress 侧完成。
type Definition struct {
	Name                 string
	Summary              string
	Risk                 Risk
	RequiresConfirmation bool
	MinRole              string
	Endpoint             string
	// Action 是写工具对应的任务动作名（docs/ai-tools.md、tasks.action 同一词表）；
	// 读工具或就地执行的写工具为空。
	Action     string
	TargetType string
	// Available 为 false 表示契约已登记但本版尚未接通端点（例如 Phase 2 的
	// wp_update_post）。这类工具不进入提示词，被调用时按未登记处理。
	Available bool
	Schema    Schema
}

// Registry 是只读工具注册表。
type Registry struct {
	defs  map[string]Definition
	order []string
}

// NewRegistry 按给定顺序建立注册表；同名工具以后者为准（调用方应避免重复）。
func NewRegistry(defs ...Definition) *Registry {
	registry := &Registry{defs: make(map[string]Definition, len(defs))}
	for _, def := range defs {
		if _, exists := registry.defs[def.Name]; !exists {
			registry.order = append(registry.order, def.Name)
		}
		registry.defs[def.Name] = def
	}
	return registry
}

// Get 按名字查工具；未登记返回 false。
func (r *Registry) Get(name string) (Definition, bool) {
	def, ok := r.defs[name]
	return def, ok
}

// All 按注册顺序返回全部工具（含尚未接通的）。
func (r *Registry) All() []Definition {
	out := make([]Definition, 0, len(r.order))
	for _, name := range r.order {
		out = append(out, r.defs[name])
	}
	return out
}

// Available 按注册顺序返回本版可调用的工具。
func (r *Registry) Available() []Definition {
	out := make([]Definition, 0, len(r.order))
	for _, name := range r.order {
		if r.defs[name].Available {
			out = append(out, r.defs[name])
		}
	}
	return out
}

// coreTools 是任何场景都会出现在提示词里的基础工具。
var coreTools = []string{
	ToolGetHelp, ToolListSites, ToolSwitchSite, ToolGetTask,
}

// intentTools 把用户意图关键词映射到工具名（按出现顺序叠加）。
var intentTools = []struct {
	keywords []string
	tools    []string
}{
	{[]string{"发布", "上线", "定时", "schedule", "publish"}, []string{ToolPublishPost, ToolGetPost}},
	{[]string{"删除", "回收", "trash", "delete"}, []string{ToolTrashPost, ToolGetPost}},
	{[]string{"更新", "改", "修改", "标题", "正文", "update"}, []string{ToolUpdatePost, ToolGetPost}},
	{[]string{"图", "封面", "插图", "image", "picture"}, []string{ToolAttachImage, ToolUploadMedia, ToolListMedia}},
	{[]string{"seo", "关键词", "描述", "标题优化"}, []string{ToolSetSEO, ToolGetPost}},
	{[]string{"评论", "审核", "批准", "垃圾", "comment"}, []string{ToolModerateComment, ToolListComments}},
	{[]string{"新建", "草稿", "文章", "写一篇", "draft", "post"}, []string{ToolCreateDraft, ToolGetPost, ToolListPosts}},
	{[]string{"说说", "动态", "shuoshuo", "moments"}, []string{ToolCreateShuoshuo}},
	{[]string{"博友圈", "友链", "friend"}, []string{ToolListFriendPosts}},
	{[]string{"事件", "诊断", "日志", "event"}, []string{ToolListEvents}},
	{[]string{"媒体", "附件", "media", "上传"}, []string{ToolListMedia, ToolUploadMedia}},
}

// PromptFor 按用户消息挑选相关工具，最多返回 maxPromptTools 个。
//
// 目标（重构文档 §9）：微信场景里工具清单越短越稳。这里只影响提示词，
// 服务端权限校验与 action 门禁不依赖本函数。
func (r *Registry) PromptFor(userText string) string {
	lower := strings.ToLower(userText)
	selected := make(map[string]bool, len(coreTools)+8)
	order := make([]string, 0, len(coreTools)+8)
	add := func(name string) {
		if len(order) >= maxPromptTools || selected[name] {
			return
		}
		if def, ok := r.defs[name]; !ok || !def.Available {
			return
		}
		selected[name] = true
		order = append(order, name)
	}
	for _, name := range coreTools {
		add(name)
	}
	for _, intent := range intentTools {
		matched := false
		for _, keyword := range intent.keywords {
			if strings.Contains(lower, keyword) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		for _, name := range intent.tools {
			add(name)
		}
	}
	if len(order) == len(coreTools) {
		// 没有命中任何意图：退回完整清单，避免模型缺少工具。
		return r.Prompt()
	}
	return r.renderPrompt(order)
}

// maxPromptTools 是动态提示词最多包含的工具数。
const maxPromptTools = 8

// renderPrompt 渲染指定工具名的清单（与 Prompt 同一格式）。
func (r *Registry) renderPrompt(names []string) string {
	var b strings.Builder
	b.WriteString("可用工具（只能从清单中选择，不能发明新工具）：")
	for _, name := range names {
		def := r.defs[name]
		confirm := "无需确认"
		if def.RequiresConfirmation {
			confirm = "需要用户确认"
		}
		b.WriteString("\n- ")
		b.WriteString(def.Name)
		b.WriteString("｜")
		b.WriteString(def.Risk.String())
		b.WriteString("｜")
		b.WriteString(confirm)
		b.WriteString("｜")
		b.WriteString(def.Summary)
		b.WriteString("\n  参数：")
		b.WriteString(def.Schema.JSON())
	}
	return b.String()
}

// Prompt 渲染系统提示词里的工具清单：名字、风险、确认要求、用途与参数 Schema。
// Schema 与实际校验使用同一份定义，避免“提示词里说一套、校验时做一套”。
func (r *Registry) Prompt() string {
	var b strings.Builder
	b.WriteString("可用工具（只能从清单中选择，不能发明新工具）：")
	for _, def := range r.Available() {
		confirm := "无需确认"
		if def.RequiresConfirmation {
			confirm = "需要用户确认"
		}
		b.WriteString("\n- ")
		b.WriteString(def.Name)
		b.WriteString("｜")
		b.WriteString(def.Risk.String())
		b.WriteString("｜")
		b.WriteString(confirm)
		b.WriteString("｜")
		b.WriteString(def.Summary)
		b.WriteString("\n  参数：")
		b.WriteString(def.Schema.JSON())
	}
	return b.String()
}

// Default 返回 V1.0 的 11 个工具（docs/ai-tools.md 第 2 节注册表）。
func Default() *Registry {
	return NewRegistry(
		Definition{
			Name:      ToolGetSite,
			Summary:   "查看站点名称、WordPress/插件版本与时区",
			Risk:      RiskReadOnly,
			MinRole:   "read_only",
			Endpoint:  "GET /site",
			Available: true,
			Schema:    Schema{},
		},
		Definition{
			Name:      ToolGetCapability,
			Summary:   "查看当前账号在站点上的角色与关键能力",
			Risk:      RiskReadOnly,
			MinRole:   "read_only",
			Endpoint:  "GET /capabilities",
			Available: true,
			Schema:    Schema{},
		},
		Definition{
			Name:      ToolListPosts,
			Summary:   "列出文章（可按状态、关键词过滤，最近修改在前）",
			Risk:      RiskReadOnly,
			MinRole:   "read_only",
			Endpoint:  "GET /posts",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "type", Kind: KindString, MaxLength: 32, Default: "post", HasDefault: true},
				{Name: "status", Kind: KindString, Enum: []string{
					"draft", "pending", "publish", "private", "future", "trash", "any",
				}, Default: "any", HasDefault: true},
				{Name: "search", Kind: KindString, MaxLength: 100},
				{Name: "page", Kind: KindInteger, Minimum: 1, Maximum: 100, Default: int64(1), HasDefault: true},
				{Name: "per_page", Kind: KindInteger, Minimum: 1, Maximum: 10, Default: int64(5), HasDefault: true},
				{Name: "orderby", Kind: KindString, Enum: []string{"date", "modified", "id"},
					Default: "date", HasDefault: true},
				{Name: "order", Kind: KindString, Enum: []string{"asc", "desc"},
					Default: "desc", HasDefault: true},
			}},
		},
		Definition{
			Name:      ToolGetPost,
			Summary:   "查看文章详情（标题、状态、摘要、可选正文）",
			Risk:      RiskReadOnly,
			MinRole:   "read_only",
			Endpoint:  "GET /posts/{id}",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "post_id", Kind: KindInteger, Required: true, Minimum: 1},
				{Name: "include_content", Kind: KindBoolean, Default: true, HasDefault: true},
			}},
		},
		Definition{
			Name:      ToolCreateDraft,
			Summary:   "创建草稿（只能创建草稿，不会公开）",
			Risk:      RiskLowWrite,
			MinRole:   "editor",
			Endpoint:  "POST /posts",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "type", Kind: KindString, MaxLength: 32, Default: "post", HasDefault: true},
				{Name: "title", Kind: KindString, MinLength: 1, MaxLength: 200},
				{Name: "content", Kind: KindString, Required: true, MinLength: 1, MaxLength: 20000},
				{Name: "excerpt", Kind: KindString, MaxLength: 500},
				{Name: "slug", Kind: KindString, MaxLength: 200},
				{Name: "content_format", Kind: KindString, Enum: []string{"html", "blocks"},
					Default: "html", HasDefault: true},
				{Name: "categories", Kind: KindIntArray, MaxItems: 20, ItemMinimum: 1},
				{Name: "tags", Kind: KindIntArray, MaxItems: 30, ItemMinimum: 1},
			}},
		},
		Definition{
			Name:      ToolUpdatePost,
			Summary:   "更新已有文章（不含发布状态变更）",
			Risk:      RiskLowWrite,
			MinRole:   "editor",
			Endpoint:  "PATCH /posts/{id}",
			Available: true,
			Schema: Schema{MinProperties: 2, Fields: []Field{
				{Name: "post_id", Kind: KindInteger, Required: true, Minimum: 1},
				{Name: "title", Kind: KindString, MinLength: 1, MaxLength: 200},
				{Name: "content", Kind: KindString, MinLength: 1, MaxLength: 20000},
				{Name: "excerpt", Kind: KindString, MaxLength: 500},
				{Name: "slug", Kind: KindString, MaxLength: 200},
				{Name: "content_format", Kind: KindString, Enum: []string{"html", "blocks"}},
				{Name: "categories", Kind: KindIntArray, MaxItems: 20, ItemMinimum: 1},
				{Name: "tags", Kind: KindIntArray, MaxItems: 30, ItemMinimum: 1},
				{Name: "expected_modified_gmt", Kind: KindString, MaxLength: 40},
			}},
		},
		Definition{
			Name:                 ToolPublishPost,
			Summary:              "发布或定时发布文章（高风险，必须确认）",
			Risk:                 RiskHighWrite,
			RequiresConfirmation: true,
			MinRole:              "admin",
			Endpoint:             "POST /posts/{id}/publish",
			Action:               "post.publish",
			TargetType:           "post",
			Available:            true,
			Schema: Schema{Fields: []Field{
				{Name: "post_id", Kind: KindInteger, Required: true, Minimum: 1},
				{Name: "schedule_gmt", Kind: KindString, MaxLength: 40},
			}},
		},
		Definition{
			Name:                 ToolTrashPost,
			Summary:              "把文章移入回收站（可恢复，高风险，必须确认）",
			Risk:                 RiskHighWrite,
			RequiresConfirmation: true,
			MinRole:              "admin",
			Endpoint:             "POST /posts/{id}/trash",
			Action:               "post.trash",
			TargetType:           "post",
			Available:            true,
			Schema: Schema{Fields: []Field{
				{Name: "post_id", Kind: KindInteger, Required: true, Minimum: 1},
			}},
		},
		Definition{
			Name:      ToolListComments,
			Summary:   "列出评论（默认待审核）",
			Risk:      RiskReadOnly,
			MinRole:   "reviewer",
			Endpoint:  "GET /comments",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "status", Kind: KindString, Enum: []string{"hold", "approve", "spam", "trash", "all"},
					Default: "hold", HasDefault: true},
				{Name: "post_id", Kind: KindInteger, Minimum: 1},
				{Name: "page", Kind: KindInteger, Minimum: 1, Maximum: 100, Default: int64(1), HasDefault: true},
				{Name: "per_page", Kind: KindInteger, Minimum: 1, Maximum: 10, Default: int64(5), HasDefault: true},
			}},
		},
		Definition{
			Name:      ToolGetComment,
			Summary:   "查看评论详情（含所属文章与脱敏作者信息）",
			Risk:      RiskReadOnly,
			MinRole:   "reviewer",
			Endpoint:  "GET /comments/{id}",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "comment_id", Kind: KindInteger, Required: true, Minimum: 1},
			}},
		},
		Definition{
			Name:                 ToolModerateComment,
			Summary:              "审核评论：批准、标记垃圾或移入回收站（高风险，默认需确认）",
			Risk:                 RiskHighWrite,
			RequiresConfirmation: true,
			MinRole:              "reviewer",
			Endpoint:             "POST /comments/{id}/approve",
			TargetType:           "comment",
			Available:            true,
			Schema: Schema{Fields: []Field{
				{Name: "comment_id", Kind: KindInteger, Required: true, Minimum: 1},
				{Name: "action", Kind: KindString, Required: true,
					Enum: []string{"approve", "spam", "trash"}},
			}},
		},
		Definition{
			Name:                 ToolUploadMedia,
			Summary:              "上传图片到媒体库（高风险写，必须确认）",
			Risk:                 RiskHighWrite,
			RequiresConfirmation: true,
			MinRole:              "editor",
			Endpoint:             "POST /media",
			Action:               "media.upload",
			TargetType:           "media",
			Available:            true,
			Schema: Schema{Fields: []Field{
				{Name: "url", Kind: KindString, Required: true, MaxLength: 2048},
				{Name: "filename", Kind: KindString, MaxLength: 200},
				{Name: "alt_text", Kind: KindString, MaxLength: 200},
			}},
		},
		Definition{
			Name:      ToolListFriendPosts,
			Summary:   "查看博友圈（See Friends 友链 RSS 聚合）最新文章",
			Risk:      RiskReadOnly,
			MinRole:   "read_only",
			Endpoint:  "GET /friend-posts",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "limit", Kind: KindInteger, Minimum: 1, Maximum: 20, Default: int64(10), HasDefault: true},
			}},
		},
		Definition{
			Name:      ToolGetTask,
			Summary:   "查询异步任务状态（发布/删除等是否完成、失败原因）",
			Risk:      RiskReadOnly,
			MinRole:   "read_only",
			Endpoint:  "本地",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "task_id", Kind: KindInteger, Minimum: 1},
			}},
		},
		Definition{
			Name:      ToolGetHelp,
			Summary:   "查询本站功能与用法说明（命令、确认流程、媒体/语音、SEO、绑定、故障）",
			Risk:      RiskReadOnly,
			MinRole:   "read_only",
			Endpoint:  "-",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "topic", Kind: KindString, Enum: []string{
					"命令", "发布", "确认", "媒体", "语音", "SEO", "说说", "绑定", "故障", "全部",
				}, Default: "全部", HasDefault: true},
			}},
		},
		Definition{
			Name:      ToolListSites,
			Summary:   "列出当前微信身份可操作的 WordPress 站点",
			Risk:      RiskReadOnly,
			MinRole:   "read_only",
			Endpoint:  "-",
			Available: true,
			Schema:    Schema{},
		},
		Definition{
			Name:      ToolSwitchSite,
			Summary:   "切换默认站点（后续操作默认作用到该站点）",
			Risk:      RiskLowWrite,
			MinRole:   "editor",
			Endpoint:  "-",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "site", Kind: KindInteger, Required: true, Minimum: 1},
			}},
		},
		Definition{
			Name:      ToolListEvents,
			Summary:   "查看当前站点最近事件（待审评论、文章变更）",
			Risk:      RiskReadOnly,
			MinRole:   "reviewer",
			Endpoint:  "-",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "site", Kind: KindInteger, Minimum: 1},
				{Name: "limit", Kind: KindInteger, Minimum: 1, Maximum: 20, Default: int64(10), HasDefault: true},
			}},
		},
		Definition{
			Name:      ToolSetSEO,
			Summary:   "写入 Yoast SEO 标题/描述/焦点关键词（低风险写）",
			Risk:      RiskLowWrite,
			MinRole:   "editor",
			Endpoint:  "POST /posts/{id}/seo",
			Available: true,
			Schema: Schema{MinProperties: 2, Fields: []Field{
				{Name: "post_id", Kind: KindInteger, Required: true, Minimum: 1},
				{Name: "seo_title", Kind: KindString, MaxLength: 200},
				{Name: "seo_description", Kind: KindString, MaxLength: 500},
				{Name: "focus_keyword", Kind: KindString, MaxLength: 200},
			}},
		},
		Definition{
			Name:      ToolCreateShuoshuo,
			Summary:   "发布一条说说（Argon 主题 shuoshuo 无标题短文，先存草稿）",
			Risk:      RiskLowWrite,
			MinRole:   "editor",
			Endpoint:  "POST /posts",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "content", Kind: KindString, Required: true, MinLength: 1, MaxLength: 2000},
				{Name: "image", Kind: KindString, MaxLength: 1000},
			}},
		},
		Definition{
			Name:      ToolAttachImage,
			Summary:   "把图片插入文章正文（媒体 ID 或图片 URL）",
			Risk:      RiskLowWrite,
			MinRole:   "editor",
			Endpoint:  "POST /posts/{id}/image",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "post_id", Kind: KindInteger, Required: true, Minimum: 1},
				{Name: "media_id", Kind: KindInteger, Minimum: 1},
				{Name: "url", Kind: KindString, MaxLength: 1000},
				{Name: "alt", Kind: KindString, MaxLength: 200},
				{Name: "caption", Kind: KindString, MaxLength: 200},
			}},
		},
		Definition{
			Name:      ToolListMedia,
			Summary:   "列出媒体库附件（图片/音频/视频/文件）",
			Risk:      RiskReadOnly,
			MinRole:   "editor",
			Endpoint:  "GET /media",
			Available: true,
			Schema: Schema{Fields: []Field{
				{Name: "page", Kind: KindInteger, Minimum: 1, Maximum: 100, Default: int64(1), HasDefault: true},
				{Name: "per_page", Kind: KindInteger, Minimum: 1, Maximum: 50, Default: int64(10), HasDefault: true},
				{Name: "type", Kind: KindString, Enum: []string{"image", "audio", "video", "file", "all"}, Default: "all", HasDefault: true},
			}},
		},
	)
}

// marshal 把 JSON 结构编码为紧凑字符串；编码失败时返回 "{}"（结构体只含受支持类型）。
func marshal(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
