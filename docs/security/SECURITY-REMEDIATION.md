# 安全整改记录与清单

**版本：1.0.0｜文档修订：2026-12-07｜状态：与 Relay 0.0.76 对齐**

## 1. 已落地的控制

| 控制 | 实现位置 | 证据 |
|---|---|---|
| 站点权限复核（每次写操作） | `relay/internal/relay/action.go` `verifySiteAccess` | 单测 `action_test.go`；审计 `action.denied` |
| 风险分级 L0–L3 与确认 | `relay/internal/relay/risk.go` | `risk_test.go`、`docs/confirmation-flow.md` |
| 待核对任务不可重试 | `relay/internal/relay/reconcile.go` + 管理台 | `repo_reconcile_test.go` |
| 幂等键（写操作/上传/审核） | 各 `actionSpec` 与任务载荷 | 单测覆盖重复提交 |
| SSRF 防护与私网限制 | `relay/internal/wpclient` + `SSRF_ALLOW_PRIVATE_NETWORKS` | `docs/config-reference.md` |
| 凭据加密与最小展示 | `relay/internal/secret` | `docs/security.md` |
| 管理台会话 + CSRF + 审计 | `relay/internal/admin` | `admin_test.go` |
| 提示词注入防护 | 站点名/用户文本过滤 + 服务端重校验 | `docs/ai-tools.md` 第 6 节 |

## 2. 待办（按优先级）

1. 管理台操作二次确认（删除站点/通道）；
2. 审计日志保留期与导出；
3. 插件端上传 MIME 白名单的站点级开关；
4. iLink 验收报告归档（见 [验收模板](../ilink-report-template.md)）。

## 3. 非目标

- 不做「模型自我审批」；
- 不把站点凭据暴露给模型或微信消息。

## 4. 相关文档

- [安全](SECURITY-REMEDIATION.md)（本文件）
- [权限模型](../permissions.md)
- [隐私与保留](../privacy-and-retention.md)
