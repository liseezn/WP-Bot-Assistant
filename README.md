# WP Bot Assistant

**版本：1.0.0｜文档状态：V1.0 开发基线｜项目状态：规划与验证阶段**

WP Bot Assistant 是通过微信聊天窗口管理 WordPress 站点的个人 Bot。系统由微信通道适配器、Go Relay、WordPress 插件和 AI 工具执行层组成。

## 总体架构

微信用户 → iLink 通道（待验证）→ Go Relay → HTTPS → WordPress 插件 REST API → WordPress。

Relay 负责身份绑定、站点路由、权限校验、AI 编排、确认状态机、任务持久化和审计。WordPress 插件负责受控 REST API 和 WordPress 原生权限检查。AI 只提出工具调用意图，不拥有授权能力。

## 文档目录

- docs/project.md：项目定义与范围
- docs/features.md：功能规格
- docs/architecture.md：系统架构与数据流
- docs/security.md：安全设计
- docs/permissions.md：身份与权限模型
- docs/confirmation-flow.md：高风险操作确认
- docs/queue-and-recovery.md：任务、幂等与恢复
- docs/ilink-validation.md：iLink 通道验证计划
- docs/wordpress-api.md：WordPress 插件 API 约定
- docs/database-schema.md：SQLite 数据模型
- docs/deployment.md：部署与运维
- docs/privacy-and-retention.md：隐私与数据保留
- docs/testing.md：测试与验收
- docs/roadmap.md：开发路线图
- CHANGELOG.md：版本变更记录

## 当前状态

文档基线已建立；iLink 通路、WordPress 插件、Relay、AI 工具和端到端流程均需按路线图实现与验收。文档不代表软件功能已经交付。

## 开发原则

1. 先验证通道，再开发业务。
2. 默认拒绝、最小权限、凭据不进入模型上下文。
3. 所有写操作由 Relay 服务端再次授权。
4. 高风险操作使用服务端一次性确认，不信任模型提供的确认标志。
5. 消息去重、任务幂等、失败恢复和审计从首版纳入设计。
6. 只有有测试证据的能力才标记为已验证。

## 版本约定

采用语义化版本，当前基线为 1.0.0。计划中、待验证和已实现但未验收的功能必须明确标注，不能混写为已完成。
