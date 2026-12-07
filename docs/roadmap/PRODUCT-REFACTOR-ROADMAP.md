# 产品重构实施路线（PRODUCT-REFACTOR-ROADMAP）

**版本：1.0.0｜文档修订：2026-12-06｜依据：产品体验与系统重构完整修改点文档 V1.0（基线 b17f760）**

## 阶段与状态

| 阶段 | 内容 | 优先级 | 状态 |
|---|---|---|---|
| 一 | Context V2（会话/站点隔离、当前文章、持久化） | P0 | 已完成（0.0.54，迁移 0010） |
| 一 | 待核对（needs_reconciliation）禁止直接重试 + 核对流程 | P0 | 已完成（0.0.55） |
| 一 | 风险分级落地（已发布内容修改需确认） | P0 | 已完成（0.0.56） |
| 一 | 幂等补齐（插图/SEO 已完成；评论回复待实现） | P0 | 部分完成 |
| 二 | 统一 Action 层（命令与 AI 同一执行路径） | P0 | 已完成（0.0.57–0.0.65）：8 类写动作全部收敛 |
| 三 | 微信交互重构（指代、澄清、回复规范、偏好） | P0 | 进行中：指代（0.0.62）、澄清反问（0.0.63）、用户偏好字段与注入（0.0.66）；统一回复模板铺开、管理台界面字段待做 |
| 四 | Task Orchestrator（多步骤、恢复、取消） | P1 | 进行中：步骤模型（0.0.67）、取消任务（0.0.68）、步骤进度（0.0.69 微信 / 0.0.70 管理台 API）已落地；计划落库与顺序执行（0.0.72）、取消（0.0.68）、步骤可见（0.0.69–0.0.71）已完成；多轮等待与跨任务依赖待做 |
| 五 | 管理后台重构（总览、向导、任务页） | P1 | 待实现 |
| 六 | 工具动态加载与高级能力 | P2 | 待实现 |

## 阶段一验收证据（已归档）

- 迁移 0010 `context_v2`：`relay/migrations/0010_context_v2.sql`，`docs/sql/` 镜像一致。
- 隔离与持久化：`internal/store/repo_context_test.go`、`internal/relay/context_test.go`。
- 待核对门禁与核对流程：`internal/store/repo_reconcile_test.go`、`internal/relay/reconcile_test.go`、`internal/admin/admin_test.go`（`TestTaskReconcileAPI`）。
- v1.0 验收清单：[acceptance/V1.0-ACCEPTANCE.md](../acceptance/V1.0-ACCEPTANCE.md)。
- 产品与安全文档：[产品设计](../product/PRODUCT-DESIGN.md)、[用户流程](../product/USER-FLOWS.md)、[安全整改清单](../security/SECURITY-REMEDIATION.md)。
- 多步骤任务步骤模型：`internal/store/repo_task_steps_test.go`、`docs/architecture/TASK-ORCHESTRATOR.md`。
- 当前任务指代：`internal/relay/context_test.go`（确认后记录、`任务` 回退展示、`新对话` 清空、提示词注入）。
- 统一门禁：`internal/relay/action_test.go`（命令/工具/任务执行器撤销授权后均拒绝）、`docs/architecture/UNIFIED-ACTION-LAYER.md`。
- 风险分级：`internal/relay/risk_test.go`、`internal/relay/assistant_test.go`（已发布插图需确认/草稿直执行）、`internal/relay/seo_test.go`（SEO 两种状态）。
- 全量测试：`go test ./...` 21 个包 / 417 个测试通过；`scripts/check-docs.py` 0 错误。
- 开关：`CONTEXT_V2_ENABLED`（默认开启，关闭回落内存上下文）。

## 后续每阶段的完成定义

1. 有迁移则含回滚方式；
2. 有单测/集成测试证据；
3. 有真机场景记录（版本、commit、环境、结果）；
4. 文档与 CHANGELOG 同步；
5. 不满足以上条件不标记完成。
