# 系统架构

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线**

## 1. 组件

### Channel Adapter
封装 iLink SDK 或协议实现，将微信消息转换为内部统一事件；负责连接、重连和凭据生命周期。不得承载 WordPress 业务规则或直接调用 AI。

### Go Relay
系统业务可信边界。管理身份绑定、站点、权限、工具、确认、任务、审计和 SQLite 持久化。

### WordPress 插件
提供版本化 REST API，使用 WordPress 原生用户与 capabilities 执行最终权限检查。插件不处理微信长轮询，也不直接调用 AI。

### AI Provider
接收最小化上下文，返回自然语言和候选工具调用。模型输出始终视为不可信输入。

## 2. 数据流

1. Channel Adapter 接收消息并生成标准事件。
2. Relay 校验来源与消息 ID，执行去重。
3. Relay 根据绑定关系解析用户和站点。
4. AI 生成回复或工具调用意图。
5. Relay 校验 schema、权限、站点和目标对象。
6. 高风险动作创建确认记录并等待用户确认。
7. Worker 调用 WordPress 插件 API。
8. 保存任务结果、审计事件并返回微信。

## 3. 网络拓扑

V1.0 推荐 Relay 主动轮询 WordPress 插件事件接口，避免要求用户向 Relay 开放公网入站端口。

- Relay 到 WordPress：HTTPS 出站。
- Relay 到 iLink：按所选 SDK/协议建立连接。
- WordPress 到 Relay：V1.0 默认不要求主动回调。
- 若未来使用 Webhook，必须具备 HTTPS、HMAC、时间戳、nonce、防重放、重试和失败记录。

## 4. 数据边界

- 微信凭据、WordPress Application Password、模型 API Key 不进入模型上下文。
- AI 只接收完成任务所需的最少内容。
- 所有对象引用必须带 site_id。
- 内部时间统一 UTC；站点业务时间遵从 WordPress 时区。

## 5. 部署

初版使用单机 Docker Compose：Relay 与持久化 SQLite 卷。WordPress 可在外部主机或独立容器运行。SQLite 不得放在临时容器文件系统中。
