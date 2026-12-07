# 统一业务执行层（Unified Action Layer）

**版本：2.0.0｜文档修订：2026-12-07｜状态：阶段二完成——全部 8 类写动作已收敛到统一 Service（Relay 0.0.65）**

## 1. 目标

固定命令与 AI 工具调用最终都进入**同一种动作**，由服务端统一做：参数校验 → 站点/身份复核 → 风险判断 → 确认 → 幂等 → 执行 → 结果验证 → 统一回复。模型只表达意图，不能决定权限、站点或是否已确认。

## 2. 已落地（本阶段）

### 2.1 动作名与入口

- 动作名与任务表 `tasks.action` 同一词表：`post.create`、`post.update`、`post.publish`、`post.trash`、`post.attach_image`、`post.set_seo`、`media.upload`、`comment.*`。
- `actionNameForTool()`：AI 工具名 → 动作名；`actionNameForCmd()`：固定命令 → 动作名。
- 两个入口共用 `guardAction()` 门禁，日志事件统一为 `action.dispatched`（字段：`action`、`tool`、`caller=command|ai`）。

### 2.2 执行前站点权限复核

- 请求开始时解析的站点不再被信任：写操作执行前用 `ListSitesForUser` 重新校验站点归属。
- 覆盖：AI 工具写路径、命令写路径（发布/删除/新建/更新/插图/SEO/媒体/评论审核）、**任务执行器**（排队或确认期间权限被撤销时，任务以 `PERM_SITE_SCOPE_DENIED` 永久失败，不会执行）。

### 2.3 风险与确认

- `riskOf(action, targetStatus)` 给出 L0–L3；L2/L3 必须确认（见 [确认流程](../confirmation-flow.md)）。
- 已发布文章上的正文/插图/SEO 属于 L2，命令与工具两个入口行为一致。

## 3. Service 收敛进度

`internal/relay/action_service.go` 定义 `actionSpec`（`Validate` / `Payload` / `Summary` / `Execute` / `AuditEvent`）：

| 动作 | 状态 | 说明 |
|---|---|---|
| `post.attach_image` | 已收敛 | 命令 `插图` 与工具 `wp_attach_image` 共用 `performWriteAction` |
| `post.set_seo` | 已收敛 | 命令 `seo <ID>` 与工具 `wp_set_seo` 共用 `performWriteAction` |
| `post.create`（含说说） | 已收敛 | 命令 `新建` / `说说` 与工具 `wp_create_draft` / `wp_create_shuoshuo` 共用 `performWriteAction`；`type=shuoshuo` 自动拼图与来源标记 |
| `post.update` | 已收敛 | 命令 `更新` 与工具 `wp_update_post` 共用 `performWriteAction`；草稿直执行、已发布走确认（保留变更字段摘要与模型前置语） |
| `post.publish`（含定时） / `post.trash` | 已收敛 | 命令 `发布`/`定时`/`删除` 与工具 `wp_publish_post`/`wp_trash_post` 共用 `performWriteAction`；保留「已发布/已定时/在回收站」前置提示 |
| `comment.approve/spam/trash` | 已收敛 | 命令 `批准`/`垃圾`/`删除评论` 与工具 `wp_moderate_comment` 共用 `performWriteAction`；保留「已批准/已垃圾/已回收」前置提示 |
| `media.upload` | 已收敛 | 命令 `上传 <URL>` 与工具 `wp_upload_media` 共用 `performWriteAction`（`ExecuteWithProcessor` 负责下载-上传）；风险 L2 必须确认 |

`performWriteAction` 的统一流程：站点权限门禁 → 参数校验 → 读取目标 → 风险判断（L2/L3 走确认）→ 执行（带幂等键）→ 审计（保留动作专属事件，如 `post.image_attached`、`seo.updated`）→ 记录当前文章。

阶段二已完成：命令与 AI 工具对 8 类写动作（创建/更新/发布/回收/插图/SEO/评论审核/媒体上传）走同一套校验、站点复核、风险、确认、执行与审计。下一步进入阶段三（统一回复模板、偏好字段、澄清增强）。

## 4. 测试证据

- `internal/relay/action_test.go`：命令、AI 工具、任务执行器三条路径在撤销站点授权后均拒绝执行（`PERM_SITE_SCOPE_DENIED`），且不产生确认或写副作用；`TestActionServiceBothEntriesExecuteSameAction` 验证命令与工具走同一 Service 并产生相同审计。
- `internal/relay/risk_test.go`：L0–L3 判定。
- 全量 `go test ./...`：431 个测试通过。
