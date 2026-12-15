# WP Bot Assistant

**版本：1.2.0｜文档修订：2026-12-06｜文档状态：预发布基线｜项目状态：功能可用（Relay 0.0.47 / 插件 0.8.6，预发布）**

WP Bot Assistant 是通过微信聊天窗口管理 WordPress 站点的个人 Bot。系统由微信通道适配器、Go Relay、WordPress 插件和 AI 工具执行层组成。

## 当前能力（Relay 1.0.10 / 插件 0.8.9）

- **对话优先**：AI 开启时直接说人话（「发条说说：今天不错」「看看最近草稿」）；`确认/取消/绑定/解绑/帮助/新对话` 等安全命令永远确定性执行。
- **两字命令兜底**：`说说` `新建` `更新` `发布` `定时` `删除` `文章` `草稿` `媒体` `博友圈` `任务` `站点` `切换` `事件` `待审` `上传` `转写` `seo` `帮助`。
- **媒体**：微信直接发图片/语音/文件 → 自动上传媒体库（语音不转文字）；`媒体 [页]` 列出附件；`上传 <URL>` 支持图片/音频/视频/PDF/ZIP。
- **内容**：文章草稿/更新/发布/定时/删除、Argon 说说（可配图）、Yoast SEO（`seo <ID>` 由 AI 生成并写入）。
- **博友圈**：读取 [See Friends](https://github.com/liseezn/see-friends) 插件的友链 RSS 聚合（`博友圈 [N]`）。
- **引用回复**：微信「引用」的消息作为 AI 上下文。
- **任务与审计**：异步任务状态查询（`任务 [ID]`）、站点事件轮询、全量审计日志。
- **管理台**：预编译 React 单页（`/admin`），运行配置热更新、用户「自动确认」开关、站点强制删除与重新接入。

## 质量基线

- Go 顶层测试 **403** 个、插件契约测试 **70** 个、`scripts/check-docs.py` 0 错误。
- 插件 **19** 个 REST 端点、AI 工具 **21** 个、迁移 **9** 个（`0001`–`0009`）。
- 真实 WordPress 站点、真实微信通道与生产环境验收按 [测试与验收计划](docs/testing.md) 继续归档。

## 总体架构

微信用户 → iLink 通道（待验证）→ Go Relay → HTTPS → WordPress 插件 REST API → WordPress。

Relay 负责身份绑定、站点路由、权限校验、AI 编排、确认状态机、任务持久化和审计。WordPress 插件负责受控 REST API 和 WordPress 原生权限检查。AI 只提出工具调用意图，不拥有授权能力。

## 从哪开始

| 你的目的 | 入口 |
|---|---|
| 了解全部文档与阅读路径 | [docs/README.md](docs/README.md) |
| 了解产品范围与成功标准 | [docs/project.md](docs/project.md) |
| 准备写代码 | [docs/development.md](docs/development.md) → [docs/architecture.md](docs/architecture.md) |
| 实现插件或 Relay，先看契约 | [docs/api-reference.md](docs/api-reference.md)、[docs/ai-tools.md](docs/ai-tools.md)、[docs/error-codes.md](docs/error-codes.md) |
| 参与贡献或评审 | [CONTRIBUTING.md](CONTRIBUTING.md) |
| 部署与运维 | [docs/deployment.md](docs/deployment.md)、[docs/config-reference.md](docs/config-reference.md) |
| 关键决策的背景 | [docs/adr/README.md](docs/adr/README.md) |

## 文档目录

**产品与范围**

- [项目定义](docs/project.md)：目标、非目标、术语与成功标准
- [功能规格](docs/features.md)：P0/P1 功能与验收要求
- [开发路线图](docs/roadmap.md)：Phase 0–4 与退出条件

**架构与安全**

- [系统架构](docs/architecture.md)：组件、数据流、网络拓扑
- [Task Context V2](docs/architecture/TASK-CONTEXT-V2.md)：会话与上下文隔离、持久化与降级
- [统一业务执行层](docs/architecture/UNIFIED-ACTION-LAYER.md)：动作门禁、站点复核与收敛计划
- [产品重构路线](docs/roadmap/PRODUCT-REFACTOR-ROADMAP.md)：阶段、依赖与验收证据
- [安全设计](docs/security.md)：威胁与控制、SSRF、发布门槛
- [权限模型](docs/permissions.md)：角色与每次操作必须验证的条件
- [确认流程](docs/confirmation-flow.md)：高风险操作的服务端确认状态机
- [隐私与数据保留](docs/privacy-and-retention.md)：数据类别、第三方模型、保留周期

**契约（实现前必须先冻结）**

- [WordPress 插件 API 约定](docs/wordpress-api.md)：插件职责与设计原则
- [API 参考](docs/api-reference.md)：19 个端点的详细契约
- [OpenAPI 规范](docs/openapi/wpbot-v1.yaml)：机器可读的 `wpbot/v1`
- [AI 工具契约](docs/ai-tools.md)：白名单工具、JSON Schema 与执行规则
- [通道合约](docs/channel-contract.md)：适配器与 Relay 的事件契约
- [错误码目录](docs/error-codes.md)：稳定错误码与用户提示

**数据与任务**

- [数据库设计](docs/database-schema.md)：SQLite 逻辑模型
- [初始 DDL](docs/sql/0001_init.sql)：10 张核心表与迁移表的可执行 schema（设计基线）
- [任务、幂等与恢复](docs/queue-and-recovery.md)：去重、幂等边界、崩溃恢复

**部署与运维**

- [部署教程](docs/deploy-tutorial.md)：从零开始的单机 Compose / 1Panel 分步教程
- [故障排查手册](docs/troubleshooting.md)：WP 500、事件轮询、确认码、AI 回复、媒体、白屏、发布失败
- [使用教程](docs/usage-tutorial.md)：绑定微信、命令表、发布/审核确认、解绑换绑与故障对照
- [Docker Compose 编排教程](docs/docker-compose-tutorial.md)：Compose/1Panel 编排、插件配对、反向代理与升级
- [1Panel 界面操作教程](docs/1panel-ui-tutorial.md)：纯 1Panel 界面部署（镜像、编排、反代、配对、备份）
- [部署指南](docs/deployment.md)：拓扑、流程、备份与回滚
- [配置参考](docs/config-reference.md)：全部配置项与密钥管理
- [可观测性](docs/observability.md)：日志、审计、指标、健康检查
- [iLink 验证计划](docs/ilink-validation.md)：IL-01…IL-12 与决策门槛

**质量与协作**

- [测试与验收](docs/testing.md)：测试层次与 T-001…T-015
- [开发者指南](docs/development.md)：环境、目录、命令与排障
- [贡献指南](CONTRIBUTING.md)：分支、提交、PR 清单与文档规范
- [架构决策记录](docs/adr/README.md)：ADR-0001…0006
- [CHANGELOG](CHANGELOG.md)：版本变更记录

## 仓库结构

```text
.
├── README.md                  # 本文件
├── CONTRIBUTING.md            # 贡献与文档规范
├── CHANGELOG.md               # 变更记录
├── .env.example               # 环境变量占位模板（无真实值）
├── .gitignore / .gitattributes
├── .github/workflows/         # CI：docs-check、go、php、docker
├── relay/                     # Go Relay（业务层、AI 编排、通道接口、任务队列、CLI）
│   ├── cmd/wpbot-relay/       # serve、migrate、channel stdio、backup、healthcheck、version
│   ├── internal/              # config/store/httpapi/relay/ai/tool/channel/confirm/task/secret/wpclient
│   └── migrations/            # 权威 DDL（docs/sql 为文档镜像）
├── deploy/                    # Dockerfile、单机 Compose 与 1Panel 编排模板
├── wp-plugin/wpbot-assistant/ # WordPress 插件（19 个端点 + 限流）
│   ├── includes/              # 控制器、错误信封、幂等、请求上下文
│   └── tests/                 # WP 函数桩 + 自写契约测试
├── docs/                      # 全部设计与契约文档
│   ├── README.md              # 文档索引与阅读路径
│   ├── adr/                   # 架构决策记录（ADR-0001…0008）
│   ├── openapi/               # 机器可读 API 契约
│   └── sql/                   # DDL 文档镜像
└── scripts/                  # check-docs.py、build-plugin-zip.sh
```

`deploy/` 已提供 Dockerfile 与单机 Compose 示例，部署与备份流程见 [部署指南](docs/deployment.md)。

## 快速安装（1.0.10）

1. **装插件**：从 [Release v1.0.0](https://github.com/liseezn/WP-Bot-Assistant/releases/tag/v1.0.10) 下载 `wpbot-assistant-0.8.6.zip`，WordPress 后台 → 插件 → 安装插件 → 上传插件 → 启用。
2. **建账号**：创建一个专用 WordPress 用户（可稍后用「连接 Relay」自动创建应用密码，无需手工生成）。
3. **起 Relay**：`docker compose -f deploy/docker-compose.yml up -d --build`（或按 [1Panel 模板](deploy/1panel/README.md)）。
4. **走向导**：取 `/data/setup-token`，浏览器打开 `/setup`，完成管理员、站点、iLink 与绑定码；之后登录 `/admin` 管理运行配置、iLink 二维码与 WP 配对字符串。

## 当前状态

- 文档基线与开发契约已建立：架构、权限、确认、任务、错误码、API、工具、通道、配置、可观测性。
- **Phase 0（通道验证）**：操作方案与报告模板已就绪；上游已选定 `lib-x/ilink v0.2.0`（MIT）并完成适配器，但 **IL-01…IL-12 尚未实测**，真实通道能力仍未验证。
- **Phase 1（WordPress 插件）**：已实现 19 个端点（health、site、capabilities、posts 查询/详情/草稿创建/PATCH 更新/发布/回收站/SEO、comments 查询/详情/批准/垃圾/回收、events 轮询、media 上传与列表、friend-posts 博友圈聚合）与按用户限流，通过 `php -l` 与 70 个契约测试，已在真实站点日常使用。
- **Phase 2（Go Relay）**：业务层与写路径已落地，通过 403 个 Go 顶层测试：**一次性绑定码（聊天自助绑定）与解绑**、配置校验、SQLite 迁移（0001–0005）与仓储、凭据加密（AES-256-GCM）、WordPress 客户端（SSRF/安全拨号/错误映射）、消息去重、身份与站点解析、只读命令、服务端确认状态机、任务队列 + Worker、**评论审核（读 + 写，写经确认）**、**站点事件轮询（游标 + event_id 去重）**、审计、CLI 与 `/dev/message` 联调端点、**Channel Adapter 接口与 Bridge（含 Fake 与 stdio 本地联调通道）**。**已接入**：iLink 适配器（`lib-x/ilink@v0.2.0`，已用真实微信账号日常使用）。
- **Phase 3（AI 工具）**：AI 编排层已落地（`internal/ai` OpenAI 兼容客户端 + `internal/tool` **21 工具**注册表 + JSON Schema 子集校验 + 确认优先路由 + DSML 原生工具调用兼容 + 引用回复上下文 + 按用户自动确认），默认关闭（`AI_ENABLED=false`），已用真实模型（DeepSeek）联调。
- **Phase 4（部署发布）**：Dockerfile、单机 Compose、**一键启动（`up`：自动生成密钥 + 迁移）**、**Web 安装向导（`/setup`）**、**管理台登录（`/admin`：PBKDF2 + 会话 + CSRF + 限流）与运行配置热更新**、**管理台 iLink 二维码登录与运行时启停通道**、**管理台微信绑定码/站点列表/消息耗时诊断/AI 连接测试**、**多站点切换（站点列表/切换站点）**、**插件 ZIP 安装包（Release assets）**、备份/健康检查命令与 CI 镜像构建已就绪；**真实 WordPress 站点验收、真实模型联调、iLink 报告与生产环境验收未完成**。
- 文档与骨架代码均不代表功能已交付；任何能力声明必须附验证证据。

## 开发原则

1. 先固定并验证通道契约；真实适配器上线前不得宣称通道能力。
2. 默认拒绝、最小权限、凭据不进入模型上下文。
3. 所有写操作由 Relay 服务端再次授权。
4. 高风险操作使用服务端一次性确认，不信任模型提供的确认标志。
5. 消息去重、任务幂等、失败恢复和审计从首版纳入设计。
6. 只有有测试证据的能力才标记为已验证。

## 本地文档检查

修改文档后运行：

```bash
python3 scripts/check-docs.py
```

检查项：文档头与文本卫生、相对链接、错误码登记、API 参考与 OpenAPI 一致性、AI 工具注册、初始 DDL 可执行性、ADR 索引、孤儿文档、配置项登记。PR 必须通过。

## 版本约定

采用语义化版本，当前发布基线为 **0.0.1**（插件 0.5.0、Relay 0.0.1）。计划中、待验证和已实现但未验收的功能必须明确标注，不能混写为已完成。文档修订单独记录于 [CHANGELOG](CHANGELOG.md)。

## 许可

本项目采用 [Apache License 2.0](LICENSE)，允许商用与二次开发；分发时请保留版权与许可声明。
