# 开发路线图

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线**

按依赖顺序推进，每阶段必须满足退出条件，不能以代码提交数量判断完成。

## Phase 0：通道验证

选择并审查 iLink SDK/协议实现，完成独立 Demo，测试登录、文本收发、去重、重连、重启恢复和凭据过期，记录许可证、版本和证据。

当前状态：操作方案与报告模板已就绪（[Phase 0 验证方案](ilink-verification-plan.md)、[报告模板](ilink-report-template.md)），尚未开始实测；验证结论仍为待验证。

退出条件：核心 IL-01 至 IL-07 通过。未通过时暂停依赖通道的业务开发（Phase 2 起）；不依赖通道的 Phase 1（WordPress 插件最小 API）可并行推进，但不得据此宣称端到端能力可用。判定依据见 [ADR-0006](adr/0006-validate-channel-before-development.md)。

## Phase 1：WordPress 插件最小 API

当前状态：15 个端点已实现（health、site、capabilities、posts 查询/草稿创建/详情/PATCH 更新/发布/回收站、comments 查询/审核、events），含错误信封、幂等、请求 ID 与按用户限流（默认 60/分钟），`php -l` 与 58 个契约测试通过；**尚未在真实测试站点验收**，媒体上传未实现。

实现健康检查、站点信息、文章查询和草稿创建；使用原生认证与 capability；定义 API 版本、错误格式和请求 ID。

退出条件：真实测试站点集成测试通过，越权访问被拒绝。

## Phase 2：Go Relay 基础

当前状态：底座与业务层已实现（配置校验、SQLite 迁移与仓储、凭据加密、WordPress 客户端、消息去重、身份/站点解析、只读命令闭环、审计、CLI；dev 联调端点），任务队列、确认状态机与服务端 Worker 已提前落地；**Channel Adapter 接口与 Bridge 已实现（Fake 与 stdio 本地联调通道）**、**一次性绑定码与解绑（聊天自助绑定）**，真实 iLink 适配器等待 Phase 0 报告；284 个 Go 顶层测试；尚未连接真实 WordPress 站点做验收。

接入 Channel Adapter；实现身份绑定、站点注册、SQLite 迁移、消息去重、会话、审计和 WordPress 客户端。

退出条件：微信消息可触发只读查询并准确回复，重启后状态一致。

## Phase 3：AI 工具与确认

当前状态：确认状态机、任务持久化、单进程 Worker（重试退避、崩溃恢复、NEEDS_RECONCILIATION）、「发布/移入回收站」「评论批准/垃圾/回收」「已发布文章内容更新」写路径、站点事件轮询（游标 + 去重）、AI 编排层（OpenAI 兼容 Provider + 11 工具全部接通 + JSON Schema 子集校验 + 确认优先路由）均已落地并通过测试；284 个 Go 顶层测试。**真实站点验收与真实模型联调未开始**。

接入经官方文档核实的 AI Provider 和模型 ID；建立工具注册表与 JSON Schema 校验；实现服务端权限、确认状态机、任务持久化和恢复。

退出条件：草稿、发布确认、权限拒绝、过期确认和重复消息测试通过。

## Phase 4：试运行与发布

当前状态：Dockerfile、单机 Compose、`backup`/`healthcheck` 命令、镜像构建 CI 与[部署指南](deployment.md)已就绪；**真实 WordPress 站点验收、真实模型联调、iLink 验证报告、生产环境演练与许可证决策尚未完成**。

完成 Docker Compose、健康检查、日志、备份恢复、升级回滚、安全测试、隐私核查和微信端人工验收。

退出条件：P0 验收全部通过并形成发布记录。

## V1.0 交付边界

交付一条经过验证的微信通道、授权 WordPress 站点、只读查询、草稿创建、受控写操作、服务端确认、消息去重、任务恢复、审计、Docker 部署与备份说明。未通过验证的通道能力必须从交付说明中移除。
