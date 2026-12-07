# 统一业务执行层（Unified Action Layer）

**版本：1.0.0｜文档修订：2026-12-07｜状态：基础门禁已实现（Relay 0.0.57），Service 收敛进行中**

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

## 3. 待收敛（下一阶段）

| 项 | 现状 | 目标 |
|---|---|---|
| 执行体 | 命令处理器与工具执行器各自实现 | 统一 `Service`：`Validate/Execute/Summarize` 三类方法 |
| 参数校验 | 工具走 JSON Schema，命令走解析器 | 统一 Action 级校验层 |
| 回复文案 | 各处理器分别拼装 | 统一成功/失败/待确认/待核对模板 |
| 错误码 | 内部码散落 | 统一映射到对外错误码表 |

收敛顺序：`post.attach_image` / `post.set_seo`（已具备任务执行器）→ `post.create` / `post.update` → `post.publish` / `post.trash` → 评论与媒体。

## 4. 测试证据

- `internal/relay/action_test.go`：命令、AI 工具、任务执行器三条路径在撤销站点授权后均拒绝执行（`PERM_SITE_SCOPE_DENIED`），且不产生确认或写副作用。
- `internal/relay/risk_test.go`：L0–L3 判定。
- 全量 `go test ./...`：431 个测试通过。
