# Changelog

本项目采用语义化版本。软件尚未发布，以下“未发布”条目均为文档与契约变更，不代表功能可用。

## 未发布（Unreleased）

### Added — 开发者契约（2026-11-29）

- [docs/README.md](docs/README.md)：文档索引、阅读路径、编号约定、一致性规则、待补文档清单。
- [docs/development.md](docs/development.md)：开发者入门、规划目录结构、工具链、本地流程、排障与安全红线。
- [CONTRIBUTING.md](CONTRIBUTING.md)：分支模型、Conventional Commits、PR 检查清单、文档写作规范、安全报告方式。
- [docs/config-reference.md](docs/config-reference.md)：配置项全表、敏感项、分环境建议、密钥轮换与启动校验。
- [docs/api-reference.md](docs/api-reference.md)：`wpbot/v1` 15 个端点的参数、响应、幂等、上限与错误清单。
- [docs/openapi/wpbot-v1.yaml](docs/openapi/wpbot-v1.yaml)：与 API 参考一致的 OpenAPI 3.1 契约。
- [docs/ai-tools.md](docs/ai-tools.md)：11 个白名单工具的 JSON Schema、确认要求、输出裁剪与禁止能力。
- [docs/channel-contract.md](docs/channel-contract.md)：适配器事件信封、收发语义、能力矩阵占位与安全要求。
- [docs/error-codes.md](docs/error-codes.md)：75 个稳定错误码、HTTP 映射、可重试性与用户提示。
- [docs/observability.md](docs/observability.md)：日志字段与脱敏、事件清单、审计要求、指标、健康检查、告警与排障剧本。
- [docs/sql/0001_init.sql](docs/sql/0001_init.sql)：10 张核心表与迁移表的初始 DDL（设计基线）。
- [docs/adr/](docs/adr/README.md)：ADR-0001…0006，记录 SQLite 队列、Application Password、主动轮询、服务端确认、文档状态标签、先验证通道六项决策。
- [scripts/check-docs.py](scripts/check-docs.py)：文档一致性检查，覆盖链接、错误码、端点、工具、DDL、YAML、孤儿文档与配置项。

### Changed

- 统一全部文档的版本头为 `**版本｜文档修订｜状态**` 格式，并补充修订日期。
- [README.md](README.md)：改为按“从哪开始 / 文档目录 / 仓库结构 / 当前状态”组织，补文档检查命令。
- [docs/wordpress-api.md](docs/wordpress-api.md)：端点表补齐至 15 个，详细契约移交 API 参考与 OpenAPI，避免重复维护。

### Notes

- 本条目是文档与契约补充，**不改变**“规划与验证阶段、尚无代码”的项目状态。
- 任何能力声明仍以 iLink 验证报告与 T-xxx 验收证据为准。

## 1.0.0 — 2026-11-27

### Added

- 建立 WP Bot Assistant V1.0 产品与工程文档基线。
- 明确微信通道、Go Relay、WordPress 插件和 AI 工具层的职责边界。
- 定义身份绑定、权限、服务端确认、幂等、任务恢复和审计原则。
- 将 iLink SDK 与通道能力列为前置验证事项。

### Notes

- 本版本是文档与开发基线，不代表软件功能已经完成或发布。
