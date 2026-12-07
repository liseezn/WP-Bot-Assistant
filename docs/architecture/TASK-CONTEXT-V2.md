# Task Context V2（会话与上下文架构）

**版本：1.1.0｜文档修订：2026-12-07｜状态：已实现（Relay 0.0.62，迁移 0010）**

## 1. 目标

把「对话上下文」从进程内、按用户的内存缓存，升级为**按 (微信身份, 站点) 隔离的持久化上下文**，解决：

- 重启丢上下文；
- 不同站点之间混用「当前文章」；
- 无法可靠延续「这篇文章/再改改」等指代；
- 无法追踪当前任务与最近结果。

## 2. 数据模型（迁移 `0010_context_v2.sql`）

```text
conversation_sessions(id, principal_id, site_id, created_at, updated_at)
  UNIQUE(principal_id, site_id)          -- 一个身份在一个站点上一条会话
conversation_messages(id, session_id, role(user|assistant|system), content, request_id, created_at)
conversation_state(session_id PK, current_post_id, current_post_type, current_task_id,
                   last_action_type, last_result_json, updated_at)
```

- 消息只存文本（不存媒体与凭据）。
- 保留策略：每会话最多 `AI_CONTEXT_TURNS` 轮（0 = 不限，沿用现有配置），写入时裁剪最旧消息。
- 过期清理：`PurgeExpiredConversations(before)` 按 `updated_at` 删除会话（级联消息与状态）。

## 3. 隔离规则

| 维度 | 规则 |
|---|---|
| 用户之间 | 会话按 `principal_id` 隔离，不共享 |
| 微信身份 | 一个微信身份对应一个 principal，换绑后旧身份会话不可读 |
| 站点之间 | 会话按 `site_id` 隔离；站点 A 的「当前文章」不会出现在站点 B |
| 站点切换 | 切换站点后使用新站点的会话（无「当前文章」），不会误用旧站点文章 ID |
| 执行写操作 | 每次执行前重新校验身份与站点归属（Action 层，见后续阶段） |

## 4. 接口（`relay/internal/relay/context.go`）

- `History(ctx, principalID, siteID, maxTurns)` → 历史消息（正序）。
- `Append(ctx, principalID, siteID, user, assistant, requestID, maxTurns)`。
- `Reset(ctx, principalID, siteID)`：清空消息与状态（「新对话」会清空该用户所有站点会话）。
- `SetCurrentPost / CurrentPost`：当前文章（用于「这篇文章」等指代）。
- `SetCurrentTask / CurrentTask`：当前任务（确认消费或自动确认后记录；`任务` 不带 ID 时优先展示它）。
- 后续阶段追加：`pending_clarification`、`last_result` 的结构化使用。

## 5. 降级与开关

- 环境变量 `CONTEXT_V2_ENABLED`（默认 `true`）：关闭时回落到原有内存上下文（按用户）。
- 存储异常（例如 SQLite 锁冲突）时，单次请求自动回落内存上下文并记 `context.session_failed` WARN，不阻塞消息处理。

## 6. 与 AI 链路的衔接

- 历史消息作为 `History` 传给模型。
- 存在「当前文章」时，服务端在用户消息前注入 `（当前文章：#ID，类型：type）`，让模型解析「这篇文章/再加张图」。
- 存在「当前任务」时注入 `（当前任务：#ID）`，让「刚才那个任务好了吗」有确定对象。
- `新对话` 清空消息与当前文章/任务。
- 裸命令回退：`发布` / `删除`（不带 ID）优先作用于「当前文章」；没有当前文章时反问「要发布哪一篇」并列出最近 5 条候选。
- 模型仍不能决定用户/站点/权限；这些由服务端注入与校验。

## 7. 测试证据

- `internal/store/repo_context_test.go`：站点隔离、消息裁剪、清空、过期清理。
- `internal/relay/context_test.go`：跨站点隔离、`新对话` 清空、当前文章注入提示词。
- 全量 `go test ./...`：417 个测试通过。
