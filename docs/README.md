# 文档索引

**版本：1.1.0｜文档修订：2026-12-06｜状态：文档基线（Relay 0.0.47 / 插件 0.8.6，预发布）**

本文件是 WP Bot Assistant 文档集的总入口。新增、重命名或废弃文档时必须同步更新本索引（规则见第 6 节）。

## 1. 文档地图

### 1.1 产品与范围

| 文档 | 内容 | 主要读者 | 状态 |
|---|---|---|---|
| [项目定义](project.md) | 目标、非目标、术语、状态标签、成功标准 | 所有人 | 基线 |
| [功能规格](features.md) | P0/P1/Later 功能与验收要求 | 产品、开发 | 基线 |
| [开发路线图](roadmap.md) | 分阶段推进与退出条件 | 所有人 | 基线 |
| [产品重构路线](roadmap/PRODUCT-REFACTOR-ROADMAP.md) | 产品重构六阶段、依赖与验收证据 | 所有人 | 进行中 |
| [产品设计](product/PRODUCT-DESIGN.md) | 定位、四类场景、交互原则与回复模板 | 产品、开发 | 基线 |
| [用户流程](product/USER-FLOWS.md) | 首次使用、写改发管、出错与核对 | 产品、支持 | 基线 |
| [v1.0 验收清单](acceptance/V1.0-ACCEPTANCE.md) | 六阶段与安全控制逐项对照证据 | 产品、评审 | 正式版 |
| [iLink 验收归档](ilink/README.md) | 真实扫码验收的归档流程与判定标准 | 运维、验收 | 进行中 |

### 1.2 架构与安全

| 文档 | 内容 | 主要读者 | 状态 |
|---|---|---|---|
| [系统架构](architecture.md) | 组件、数据流、网络拓扑、数据边界 | 开发、评审 | 基线 |
| [Task Context V2](architecture/TASK-CONTEXT-V2.md) | 会话隔离、持久化、当前文章与降级 | 开发、评审 | 已实现 |
| [统一业务执行层](architecture/UNIFIED-ACTION-LAYER.md) | 动作门禁、站点复核、收敛计划 | 开发、评审 | 进行中 |
| [安全设计](security.md) | 威胁与控制、凭据、SSRF、发布门槛 | 开发、安全评审 | 基线 |
| [权限模型](permissions.md) | 主体资源、角色、每次操作必须验证的 7 项 | 开发、评审 | 基线 |
| [确认流程](confirmation-flow.md) | 高风险动作、状态机、确认记录、并发与重放 | 开发、评审 | 基线 |
| [隐私与保留](privacy-and-retention.md) | 数据类别、第三方模型、保留周期、解绑删除 | 产品、法务、开发 | 基线 |

### 1.3 契约（实现前必须先冻结）

| 文档 | 内容 | 主要读者 | 状态 |
|---|---|---|---|
| [WordPress 插件 API 约定](wordpress-api.md) | 插件职责、命名空间、认证与请求原则 | 插件开发 | 基线 |
| [API 参考](api-reference.md) | 19 个端点的参数、响应、错误、幂等与上限 | 插件/Relay 开发 | 已实现 |
| [OpenAPI 规范](openapi/wpbot-v1.yaml) | 机器可读的 `wpbot/v1` 契约 | 工具链、联调 | 设计基线 |
| [AI 工具契约](ai-tools.md) | 21 个白名单工具、JSON Schema、执行与裁剪规则 | Relay 开发、Prompt 编写 | 已实现 |
| [通道合约](channel-contract.md) | 适配器与 Relay 的事件信封、收发语义 | 通道开发 | 设计基线 |
| [错误码目录](error-codes.md) | 稳定错误码、HTTP 映射、用户提示 | 所有开发 | 已实现 |

### 1.4 数据与任务

| 文档 | 内容 | 主要读者 | 状态 |
|---|---|---|---|
| [数据库设计](database-schema.md) | SQLite 逻辑模型、约束与索引、迁移要求 | 开发 | 基线 |
| [初始 DDL](sql/0001_init.sql) | 10 张核心表 + 迁移表的可执行 schema | 开发 | 设计基线 |
| [任务、幂等与恢复](queue-and-recovery.md) | 任务状态机、去重、幂等边界、崩溃恢复 | 开发、运维 | 基线 |

### 1.5 部署与运维

| 文档 | 内容 | 主要读者 | 状态 |
|---|---|---|---|
| [故障排查手册](troubleshooting.md) | 按现象排查：WP 500、事件轮询、确认码、AI 回复、媒体、白屏、发布失败 | 运维、值班 | 已实现 |
| [部署教程](deploy-tutorial.md) | 从零开始的单机 Compose 分步教程（含 iLink 登录与绑定） | 运维、首次部署者 | 教程 |
| [Docker Compose 编排教程](docker-compose-tutorial.md) | Compose/1Panel 编排、插件配对、反向代理、备份升级 | 运维、首次部署者 | 教程 |
| [1Panel 界面操作教程](1panel-ui-tutorial.md) | 纯界面点击：拉镜像、建编排、反代与密码、向导、插件配对、备份升级 | 运维、首次部署者 | 教程 |
| [部署指南](deployment.md) | 拓扑、部署流程、备份、升级回滚 | 运维 | 基线 |
| [配置参考](config-reference.md) | 全部配置项、敏感项、分环境建议 | 运维、开发 | 设计基线 |
| [可观测性](observability.md) | 日志字段、事件、审计、指标、健康检查、告警 | 开发、运维 | 设计基线 |
| [iLink 验证计划](ilink-validation.md) | IL-01…IL-12 测试项与决策门槛 | 通道负责人 | 待验证 |
| [Phase 0 验证方案](ilink-verification-plan.md) | 候选 SDK 评估矩阵、时间盒、探针设计、证据规范与判定规则 | 通道负责人 | 基线 |
| [iLink 验证报告模板](ilink-report-template.md) | 按 IL-01…IL-12 逐项记录证据、结论与签字 | 通道负责人 | 模板 |

### 1.6 质量与协作

| 文档 | 内容 | 主要读者 | 状态 |
|---|---|---|---|
| [测试与验收](testing.md) | 测试层次、T-001…T-015 验收用例 | 开发、测试 | 基线 |
| [开发者指南](development.md) | 环境、目录结构、常用命令、排障、安全红线 | 新开发者 | 设计基线 |
| [贡献指南](../CONTRIBUTING.md) | 分支、提交、PR 清单、文档写作规范 | 所有贡献者 | 基线 |
| [架构决策记录](adr/README.md) | ADR-0001…0006 与决策流程 | 所有人 | 已接受 |
| [文档检查脚本](../scripts/check-docs.py) | 链接、错误码、端点、DDL、YAML 一致性校验；CI 同源 | 贡献者 | 已实现 |
| [CI 工作流](../.github/workflows/) | `docs-check`（文档一致性）、`go`（gofmt/vet/build/test）、`php`（lint/契约测试，8.1/8.3）、`docker`（镜像构建与冒烟） | 贡献者 | 已启用 |

## 2. 阅读路径

| 你是 | 建议顺序 |
|---|---|
| 第一次了解项目 | [README](../README.md) → [项目定义](project.md) → [功能规格](features.md) → [路线图](roadmap.md) |
| 准备写代码 | [开发者指南](development.md) → [系统架构](architecture.md) → [贡献指南](../CONTRIBUTING.md) → 对应契约文档 |
| 实现 WordPress 插件 | [API 参考](api-reference.md) → [OpenAPI](openapi/wpbot-v1.yaml) → [数据库设计](database-schema.md) → [安全设计](security.md) |
| 实现 Relay / AI 编排 | [AI 工具契约](ai-tools.md) → [权限模型](permissions.md) → [确认流程](confirmation-flow.md) → [错误码目录](error-codes.md) |
| 实现通道适配器 | [通道合约](channel-contract.md) → [iLink 验证计划](ilink-validation.md) → [任务与恢复](queue-and-recovery.md) |
| 做安全评审 | [安全设计](security.md) → [权限模型](permissions.md) → [确认流程](confirmation-flow.md) → [隐私与保留](privacy-and-retention.md) |
| 做部署与运维 | [部署教程](deploy-tutorial.md) → [部署指南](deployment.md) → [配置参考](config-reference.md) → [可观测性](observability.md) |
| 参与验收 | [测试与验收](testing.md) → [路线图](roadmap.md) → [iLink 验证计划](ilink-validation.md) |

## 3. 编号与命名约定

| 类型 | 格式 | 示例 | 说明 |
|---|---|---|---|
| 通道验证项 | `IL-nn` | `IL-03` | 定义于 [iLink 验证计划](ilink-validation.md)，不得复用编号 |
| 验收用例 | `T-nnn` | `T-007` | 定义于 [测试与验收](testing.md) |
| 架构决策 | `ADR-nnnn` | `ADR-0003` | 定义于 [ADR 索引](adr/README.md) |
| 错误码 | `DOMAIN_REASON` | `CONFIRM_EXPIRED` | 定义于 [错误码目录](error-codes.md) |
| 工具名 | `wp_<动词><对象>` | `wp_create_draft` | 定义于 [AI 工具契约](ai-tools.md) |
| 文档文件名 | `kebab-case.md` | `queue-and-recovery.md` | 放 `docs/`；ADR 放 `docs/adr/`；机器可读契约放 `docs/openapi/`、`docs/sql/` |

## 4. 状态与版本

- 每篇文档在标题下空一行后，固定写元数据行 `**版本：x.y.z｜文档修订：YYYY-MM-DD｜状态：<标签>**`（标题后的第一个非空行）。
- 状态标签只能取 [项目定义](project.md) 第 5 节的取值：`已验证`、`已实现`、`计划中`、`待验证`、`不在范围`，外加文档自身的 `基线`、`设计基线`、`草案`。
- 未在真实环境验收的能力不得出现“可用”“已支持”等结论性表述；状态标签必须与验证证据一致。
- 契约类文档（API 参考、OpenAPI、工具契约、通道合约、错误码）的变更以代码落地为准，但**文档先行**：先改文档再改代码。

## 5. 一致性规则

1. **单一来源**：端点路径以 [API 参考](api-reference.md) + [OpenAPI](openapi/wpbot-v1.yaml) 为准；错误码以 [错误码目录](error-codes.md) 为准；表结构以 `relay/migrations/` 迁移文件为准（[初始 DDL](sql/0001_init.sql) 仅为文档镜像，由检查脚本强制同步），语义以 [数据库设计](database-schema.md) 为准。
2. **不得复写**：其他文档需要上述清单时用链接引用，不要复制表格后各自维护。
3. **同步提交**：契约文档与其对应实现、OpenAPI、测试用例必须在同一提交内更新。
4. **可校验**：`python3 scripts/check-docs.py` 检查文档头与文本卫生、链接、错误码登记、端点一致性、AI 工具注册、DDL 可执行性、YAML 结构、ADR 索引、配置项登记与孤儿文档；PR 必须通过（CI 同源）。
5. **不夸大**：功能状态变化必须同时更新 [features.md](features.md)、[testing.md](testing.md) 与 [CHANGELOG](../CHANGELOG.md)。

## 6. 新增与废弃文档

1. 在 `docs/` 下创建 `kebab-case.md`，标题下写版本与状态头。
2. 在本文第 1 节对应分组登记一行（文档、内容、读者、状态）。
3. 更新根 [README](../README.md) 的文档目录。
4. 在 [CHANGELOG](../CHANGELOG.md) 记录（新增、重命名、废弃）。
5. 废弃文档保留至少一个发布周期，在文件顶部标注“已被 X 取代”，并从索引中标记为废弃，不从 Git 历史删除。

## 7. 待补文档

以下内容当前缺失，已在路线图中隐含要求，需在对应阶段补齐：

| 文档 | 负责阶段 | 说明 |
|---|---|---|
| 用户手册 / FAQ | Phase 2 | 微信端绑定、查询、发布、评论审核的逐步说明 |
| iLink 验证报告 | Phase 0 | 模板已就绪（[报告模板](ilink-report-template.md)）；落地文件为 `docs/ilink-verification-report.md`，需由 Phase 0 实测填写 |
| 站点评测与上线检查单 | Phase 4 | 真实站点接入前的逐项核对 |
| 发布记录模板 | Phase 4 | 版本、镜像、迁移、验收证据、回滚方案 |
| 威胁模型细化（STRIDE） | Phase 4 | 在 [安全设计](security.md) 基础上做资产-边界-控制映射 |
| 许可证选择 | 待定 | 仓库尚未声明许可证，影响 SDK 选型与分发，需 Owner 决策 |
| 工具链基线确认 | Phase 1 | Go/PHP 下限已写入 `relay/go.mod` 与插件 header（[ADR-0007](adr/0007-engineering-baseline.md)）；仍待补 `.tool-versions` 与真实站点 WordPress 版本确认 |

## 8. 文档维护责任

| 角色 | 负责文档 |
|---|---|
| 项目 Owner | 项目定义、路线图、ADR、许可证决策 |
| 通道负责人 | 通道合约、iLink 验证计划与报告 |
| 插件负责人 | API 参考、OpenAPI、数据库设计、初始 DDL |
| Relay 负责人 | AI 工具契约、权限、确认、任务与恢复、错误码 |
| 运维 | 部署、配置、可观测性 |
| 全体 | 本索引、贡献指南、CHANGELOG 的及时更新 |

### 1.7 使用指南

| 文档 | 内容 | 主要读者 | 状态 |
|---|---|---|---|
| [使用教程](usage-tutorial.md) | 绑定微信、命令表、发布/审核确认、解绑换绑、管理台日常与故障对照 | 使用者、管理员 | 教程 |
