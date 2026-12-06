# 产品重构实施路线（PRODUCT-REFACTOR-ROADMAP）

**版本：1.0.0｜文档修订：2026-12-06｜依据：产品体验与系统重构完整修改点文档 V1.0（基线 b17f760）**

## 阶段与状态

| 阶段 | 内容 | 优先级 | 状态 |
|---|---|---|---|
| 一 | Context V2（会话/站点隔离、当前文章、持久化） | P0 | 已完成（0.0.54，迁移 0010） |
| 一 | 待核对（needs_reconciliation）禁止直接重试 + 核对流程 | P0 | 已完成（0.0.55） |
| 一 | 风险分级落地（已发布内容修改需确认） | P0 | 待实现 |
| 一 | 幂等补齐（插图/SEO/评论回复） | P0 | 待实现 |
| 二 | 统一 Action 层（命令与 AI 同一执行路径） | P0 | 待实现 |
| 三 | 微信交互重构（指代、澄清、回复规范、偏好） | P0 | 待实现 |
| 四 | Task Orchestrator（多步骤、恢复、取消） | P1 | 待实现 |
| 五 | 管理后台重构（总览、向导、任务页） | P1 | 待实现 |
| 六 | 工具动态加载与高级能力 | P2 | 待实现 |

## 阶段一验收证据（已归档）

- 迁移 0010 `context_v2`：`relay/migrations/0010_context_v2.sql`，`docs/sql/` 镜像一致。
- 隔离与持久化：`internal/store/repo_context_test.go`、`internal/relay/context_test.go`。
- 待核对门禁与核对流程：`internal/store/repo_reconcile_test.go`、`internal/relay/reconcile_test.go`、`internal/admin/admin_test.go`（`TestTaskReconcileAPI`）。
- 全量测试：`go test ./...` 21 个包 / 417 个测试通过；`scripts/check-docs.py` 0 错误。
- 开关：`CONTEXT_V2_ENABLED`（默认开启，关闭回落内存上下文）。

## 后续每阶段的完成定义

1. 有迁移则含回滚方式；
2. 有单测/集成测试证据；
3. 有真机场景记录（版本、commit、环境、结果）；
4. 文档与 CHANGELOG 同步；
5. 不满足以上条件不标记完成。
