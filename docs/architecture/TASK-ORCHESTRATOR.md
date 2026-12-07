# Task Orchestrator（多步骤任务编排）

**版本：2.2.0｜文档修订：2026-12-07｜状态：计划校验 + 落库 + 顺序执行 + 进度可见 + 跨消息补齐（Relay 0.0.83）**

## 1. 目标

把「一句话多个动作」变成可追踪、可恢复、可取消的多步骤任务：

```
用户：帮我写一篇介绍 WordPress 的文章，配一张封面图，设置 SEO，然后保存为草稿
Task #12（post.create.multi）
 ├── Step 1 生成正文（模型）
 ├── Step 2 选择/生成封面图
 ├── Step 3 上传图片
 ├── Step 4 创建草稿
 ├── Step 5 设置 SEO
 └── Step 6 回读校验
```

## 2. 数据模型（迁移 0012 `task_steps`）

| 字段 | 说明 |
|---|---|
| `task_id` | 关联 `tasks.id`（删除任务级联删除步骤） |
| `step_no` | 步骤序号（从 1 开始，`UNIQUE(task_id, step_no)`） |
| `step_type` | 步骤类型：`generate_content` / `upload_media` / `create_post` / `set_seo` / `verify_post` 等（白名单） |
| `status` | `pending` / `running` / `succeeded` / `failed` / `skipped` |
| `input_json` / `output_json` | 步骤输入与输出（只放标识与摘要，不放凭据/正文全文） |
| `error_code` | 失败错误码（用于用户可见的失败步骤提示） |

## 3. 规则

1. 每个任务最多 8 步；步骤类型必须命中白名单，模型只输出计划，服务端校验。
2. 幂等：步骤按 `(task_id, step_no)` 唯一，重复写入被忽略。
3. 恢复：Worker 领取任务时读取步骤，`succeeded` 跳过、`running` 视为中断（先核对再决定）、`pending` 继续。
4. 取消：`取消任务 <ID>` 将任务置 `cancelled`，未执行步骤不再执行。
5. 部分成功：任一步骤失败 → 任务 `failed` 并记录失败步骤；已完成步骤不回滚（由核对流程兜底）。
6. 有外部副作用的步骤（上传/创建/发布）必须带幂等键。

## 4. 当前进度

- 已实现：迁移 0012、`task_steps` 仓储（批量创建、列出、更新状态）与单测；`取消任务 [ID]` 命令与 `POST /admin/api/tasks/{id}/cancel`；`任务 <ID>` 与 `get_task_status` 展示步骤进度（步骤类型/状态/错误码）。
- 已实现（0.0.72）：模型输出 `plan`（步骤类型白名单：create_post/update_post/attach_image/upload_media/set_seo/verify_post，≤8 步）→ 服务端校验后落 `tasks(action=plan.run)` + `task_steps`；Worker 顺序执行，逐步标记 running/succeeded/failed，失败即停止并记录失败步骤；`succeeded/skipped` 在重试时跳过。
- 已实现（0.0.70/0.0.71）：管理台任务 API 返回 `steps` / `failed_step`；任务页新增「步骤」列（失败步骤或已完成数，悬停看全部步骤状态）。
- 已实现（0.0.80）：语义校验——缺关键参数（标题/正文/文章 ID/图片地址/媒体 ID）时**先问用户**，不落半成品任务。
- 已实现（0.0.83）：跨消息补齐——追问记录在 `conversation_state.pending_clarification_json`（迁移 0013），用户下一句直接作为答案补齐并继续落任务；`新对话` 清空。
- 待实现：需要模型生成正文的步骤（当前由模型在 plan 中直接给出内容参数）、跨任务依赖。
- 待实现：计划生成与校验（模型 plan → 白名单）、Worker 按步骤续跑、管理台任务页步骤界面。

## 5. 测试证据

- `internal/store/repo_task_steps_test.go`：生命周期（创建/运行/成功/失败）、幂等重放。
- 全量 `go test ./...`：447 个测试通过。
