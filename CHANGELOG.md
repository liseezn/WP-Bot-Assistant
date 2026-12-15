## 0.0.12 — 2026-12-02

### Changed — 插件端点随机路径前缀（安全加固）

- 插件 0.6.0：激活时生成 10 位随机路径前缀，端点只注册在 `/wp-json/wpbot/v1/{route_secret}/...`，旧 `/wpbot/v1/` 返回 404。
- 随机码在插件「设置 → WP Bot Assistant」展示，并在配对时自动回传 Relay；Relay 存 `sites.route_secret`（迁移 0008），`wpclient` 按 `/wp-json/wpbot/v1/{secret}` 拼接。
- 手工注册站点新增 `--route-secret`（必填）。
- 测试：Go 338（新增路由前缀拼接/长度校验）、插件 60。

## 未发布（Unreleased）

## 1.0.10 — 2026-12-15

### Fixed — 大整数消息 ID 导致原始报文按 ID 失配

- 你提供的诊断 JSON 显示 `has_ref=true` 但 `ref_raw=null`：原始报文捕获用 float64 解析 `message_id`，超过 2^53 时末位被抹掉，按 ID 查 ref 结构必然落空；
- 改用 `json.Number.Int64()` 精确解析（字符串 ID 也支持），`ref_raw` / `ref_message_id` 现在能按真实 ID 命中；
- 回归测试 `TestIlinkRunLargeMessageIDRef`：message_id=`7538626795208550664` 时能取到引用标题与 `ref_raw`；
- 测试：Go 492（+1）。



## 1.0.9 — 2026-12-12

### Added — 一键引用诊断导出

- 新增 `GET /admin/api/diagnostics/quote`：返回版本、schema 与**最近 20 条入站消息的引用结构**（`ref_raw` 原始 JSON、`has_ref`、`ref_message_id`、`item_types`、`quote_source`），不需要再翻滚动日志。
- 管理台「日志与诊断」页新增 **「引用诊断」** 按钮（新窗口打开上述 JSON）。
- 测试：Go 491（+1）。



## 1.0.8 — 2026-12-12

### Added — 启动日志输出版本号

- `http server started` 日志增加 `version`，从日志就能确认线上跑的是哪个版本（此前只有 schema_version，无法区分 1.0.6/1.0.7）。
- 新增集成测试 `TestIlinkRunKeepsRawRef`：经真实 SDK 轮询链路验证 `ref_message_id` 与 `ref_raw` 会进入 envelope（排除「capture 没生效」的可能）。
- 测试：Go 490（+1）。



## 1.0.7 — 2026-12-12

### Fixed — 停止错误注入引用 + 输出 ref 原始结构

- 「最近回复兜底」默认关闭（`QUOTE_LAST_REPLY_FALLBACK=false`）：日志证明它会把机器人自己的上一条回复当成引用注入，导致模型答非所问。
- 引用解析只保留**按 message_id 精确反查**（持久化到 `message_texts`）；
- `channel.quote_missing` 增加 `ref_raw`：上游 ref 结构的原始 JSON（截断 800 字符），可直接定位 iLink 到底给了什么。
- 测试：Go 489（+2：兜底默认关闭、ref_raw 保留）。



## 1.0.6 — 2026-12-10

### Fixed — 引用反查持久化

- 迁移 0014 `message_texts`：持久化最近入站正文（带 message_id）与机器人出站回复文本，**重启后引用仍可反查**（此前只在内存，重启即失效 —— 日志里「启动 1 分钟内引用」必然命中不到）。
- 桥接层统一解析顺序：ref message_id 精确反查 → 该用户 10 分钟内最近机器人回复；命中记 `channel.quote_resolved`，未命中 `channel.quote_missing` 带 `ref_message_id`。
- 通道层无论是否解析出引用，都在 payload 带 `has_ref` / `ref_message_id`，便于排障。
- 测试：Go 487（+1：缓存写入/按 ID 查/最近出站/时间窗）。



## 1.0.5 — 2026-12-09

### Fixed — 引用机器人回复的兜底

- 上游发送不返回 message_id，引用机器人消息时无法按 ID 反查：新增「最近回复」兜底——该用户 10 分钟内最近一条机器人回复作为引用（`quote_source=last_reply`），仅在消息确实带 ref 时启用，普通消息不受影响。
- 测试：Go 486（+2：引用机器人回复可解析、普通消息不注入引用）。



## 1.0.4 — 2026-12-09

### Fixed — 引用回复按 ID 反查 + 管理台脚本报错

- 入站 `ref_msg` 常只带被引用消息 ID：适配器缓存最近 256 条入站正文，按 ID 反查原文（`quote_source=id`）；
- 原始报文解析改用 `UseNumber`，消息 ID 以字符串保留，避免超过 2^53 时精度丢失；
- 日志补 `ref_message_id`，仍无法解析时一眼看出缺的是原文还是 ID；
- 修复管理台「系统信息」页 `formatDuration is not defined` 报错（辅助函数作用域错误）。
- 说明：iLink sendmessage 未暴露 `ref_msg`，机器人暂不主动发引用气泡，仅解析入站引用。
- 测试：Go 484（+2）。



## 1.0.3 — 2026-12-08

### Added — 管理台「系统信息」

- 新增页面与接口 `GET /admin/api/system`：Relay 版本、Go 版本、OS/架构、启动时间与运行时长、数据库 schema（已应用/期望/是否最新）、AI 配置与限流参数、各站点 WordPress/插件版本。
- 导航「系统」分组新增「系统信息」；`/admin` 登录后可见，升级前后核对更直观。
- 测试：Go 482（+1）。



## 1.0.2 — 2026-12-08

### Fixed — 引用回复（原始报文兜底）

- 适配器包装 HTTP transport，保留 `getupdates` 原始报文，SDK 未映射的引用字段也能取到：消息级 `refer*`/`quote*`、item 级 `ref_msg`、卡片 XML `<refermsg><title>`（`quote_source=raw`）。
- 文本消息日志增加 `quote_length`；引用缺失时记录 `channel.quote_missing`（`item_types` / `msg_keys` / `has_ref`），可直接用于定位。
- 测试：Go 481（+5：原始报文解析、卡片 XML、字段诊断、适配器兜底）。



## 1.0.1 — 2026-12-07

### Fixed — 引用回复

- 新增微信「」引用与分隔线（——）正文格式解析；引用与正文同在一句时也能拆开。
- 只有 `ref_msg`、没有正文的消息不再被丢弃：按引用内容作为正文处理（`from_ref`）。
- 无法识别的消息（如 item 类型 57）记录 `channel.message_unsupported`（reason/item_types/has_ref），提示语说明可把引用内容直接打字发送。
- 测试：Go 476（+5：两种正文格式、ref-only、未知 item 诊断、纯文本不误判）。



## 1.0.0 — 2026-12-07

首个正式版。基于《产品体验与系统重构完整修改点文档 V1.0》完成六阶段重构，并补齐增强与文档。

### 阶段一 上下文 / 待核对门禁 / 风险分级

- Task Context V2（迁移 0010）：会话按（身份，站点）隔离落库，「当前文章/当前任务」由服务端注入。
- 待核对任务禁止直接重试，新增核对流程（微信与管理台）。
- 风险分级 L0–L3：已发布内容修改/插图/SEO/发布/删除/审核/上传必须确认。

### 阶段二 统一 Action 层（8/8）

- 创建/更新/发布/回收/插图/SEO/评论审核/媒体上传全部收敛到 `performWriteAction`：站点复核 → 校验 → 读目标 → 风险 → 确认 → 执行 → 审计。
- 命令与 AI 工具对同一动作行为一致；移除重复提案实现。

### 阶段三 微信交互

- 当前文章/任务指代、裸命令回退（`发布`/`删除`）、澄清反问。
- 用户内容偏好（迁移 0011）：默认文章状态/语言/写作风格，管理台可视化编辑。
- 计划缺参数跨消息补齐（迁移 0013）。

### 阶段四 Task Orchestrator

- 步骤模型（迁移 0012）、计划落库与白名单/语义校验、Worker 顺序执行与续跑、失败步骤定位、取消任务、步骤进度可见（微信 + 管理台）。

### 阶段五 管理台

- 导航分组、总览 AI 状态卡、偏好弹窗、任务取消/核对、任务步骤列、安装向导 AI 配置与自检测试。

### 阶段六 工具与文档

- 工具动态加载（≤8，`TOOL_PROMPT_DYNAMIC_ENABLED`）。
- 文档补齐：产品设计、用户流程、安全整改、v1.0 验收清单、iLink 归档目录。

### 质量门禁

- Go 471 测试、插件 72 测试、docs-check 51 篇 0 错误，CI（go/php/docker/docs-check）全绿。
- License：Apache License 2.0（`LICENSE`）。



## 0.0.85 — 2026-12-07

### Changed — CI 并发与缓存

- 5 个 workflow 全部增加 `concurrency`：同分支新推送取消未完成的 PR 运行。
- `go.yml`：`timeout-minutes: 15`，`go test ./... -count=1`（禁用测试缓存）。
- `docker.yml`：改用 Buildx + GitHub Actions 层缓存（`cache-from/to: type=gha`），保留 compose 校验与镜像命令冒烟。
- 文档：`docs/development.md` 增加「CI 并发与缓存」说明。



## 0.0.84 — 2026-12-07

### Tests — 计划与评论的端到端场景

- 新增「多步骤计划 → Worker 顺序执行」场景：3 步全部 succeeded、SEO 打到正确文章、微信任务详情显示步骤。
- 新增「评论审核 → 确认 → Worker 执行」场景：任务 action 正确、WordPress 审核调用与 ID 正确。
- 验收清单补齐对应证据；测试：Go 471（+2）。



## 0.0.83 — 2026-12-07

### Added — 跨消息补齐（awaiting_input 轻量实现）

- 迁移 `0013`：`conversation_state.pending_clarification_json`。
- 计划缺参数时记录追问；用户下一句直接作为答案补齐（标题/正文/文章 ID/图片地址/媒体 ID），补齐后继续落任务，不再经过模型。
- `新对话` 同时清空待澄清；无法识别时清空并回到正常对话。
- 测试：Go 469（+2）。



## 0.0.82 — 2026-12-07

### Tests — 端到端真实链路场景

- 新增 `internal/relay/scenario_test.go`：建草稿 → 当前文章 → 指代追封面 → 裸命令「发布」回退当前文章 → 确认码 → 任务入队 → Worker 调 WordPress 发布 → 审计链路完整。
- 验收清单补充「端到端场景证据」小节。
- 测试：Go 467（+1）。



## 0.0.81 — 2026-12-07

### Fixed — 可观测性文档与代码对齐

- 补齐未登记事件：`plan.created`、`task.cancelled`、`task.reconciled`、`tool.proposed`、`tool.denied`、`tool.executed`、`tool.failed`、`action.executed`、`user.content_preferences_changed`。
- 新增守卫测试 `TestAuditEventsDocumented`：代码中的审计事件必须在 `docs/observability.md` 登记，防止再次漂移。
- 测试：Go 466（+1）。



## 0.0.80 — 2026-12-07

### Added — 计划语义校验与澄清（重构阶段四收尾）

- `plan` 落库前校验每步必需字段（标题/正文/文章 ID/图片地址/媒体 ID）；缺失时**先追问用户**，不创建半成品任务。
- 测试：Go 465（+2：缺标题不建任务并追问、图片来源必填判定）。



## 0.0.79 — 2026-12-07

### Docs — v1.0 验收清单

- 新增 [v1.0 验收清单](docs/acceptance/V1.0-ACCEPTANCE.md)：六阶段交付、安全控制、质量门禁（Go 463 / 插件 72 / 文档 51 篇）、未完成与需决策项、复核命令。
- 文档索引与重构路线同步引用。



## 0.0.78 — 2026-12-07

### Added — 向导 AI 配置步骤（重构阶段五）

- `/setup` 新增第 6 步「配置 AI」：provider / base_url / model / API Key，保存到运行配置（Key 加密存储、不回显）。
- 新增 `POST /setup/api/ai`；未启用运行配置保存时返回 503 `CFG_NOT_ENABLED`。
- 测试：Go 462（+2：保存不泄露密钥、缺字段 400、无保存器 503）。



## 0.0.77 — 2026-12-07

### Docs — 产品与安全文档补齐（重构 §15）

- 新增 [产品设计](docs/product/PRODUCT-DESIGN.md)：定位、四类场景、交互原则、回复模板、非目标。
- 新增 [用户流程](docs/product/USER-FLOWS.md)：首次使用、写改发管、出错与核对。
- 新增 [安全整改清单](docs/security/SECURITY-REMEDIATION.md)：已落地控制与证据、待办、非目标。
- 文档索引与重构路线同步引用；docs-check 50 篇 0 错误。



## 0.0.76 — 2026-12-07

### Added — 工具动态加载（重构阶段六起步）

- 提示词按用户消息挑选工具：基础工具（get_help / wp_list_sites / wp_switch_site / get_task_status）+ 意图匹配，最多 8 个；无意图命中时回退完整清单。
- 开关 `TOOL_PROMPT_DYNAMIC_ENABLED`（默认 true）；服务端权限与 action 门禁不受影响。
- 测试：Go 460（+1）。



## 0.0.75 — 2026-12-07

### Added — 向导「自检测试」步骤（重构阶段五）

- `/setup` 新增第 7 步「自检测试」：一键调用 `POST /setup/api/check`，逐项显示通过/未通过（微信凭据、管理员口令、站点连通性、AI 配置）与「全部通过 / 有未通过项」。



## 0.0.74 — 2026-12-07

### Added — 安装向导自检接口（重构阶段五）

- 新增 `POST /setup/api/check`：检查微信凭据、管理员口令、站点连通性（最多 3 个站）、AI 配置，返回每项结果与总体 `ok`。
- 自检只读，不修改任何配置；供向导「完成测试」步骤与排障使用。
- 测试：Go 459（+2：未配置时的结果、allChecksOK 判定）。



## 0.0.73 — 2026-12-07

### Changed — 管理台导航分组与总览 AI 状态（重构阶段五起步）

- 导航按文档要求分组：总览 / 连接（微信连接、WordPress 站点、站点配对、微信绑定）/ 用户与权限 / 运行（任务记录、日志与诊断）/ 系统（系统设置）。
- 总览新增「AI」状态卡：显示模型是否启用与当前模型名。
- 页面标题与面包屑同步更新。



## 0.0.72 — 2026-12-07

### Added — 多步骤计划落库与顺序执行（重构阶段四核心）

- 助手输出支持 `plan`：步骤类型白名单（create_post/update_post/attach_image/upload_media/set_seo/verify_post），单任务 ≤8 步；服务端校验后创建 `plan.run` 任务与 `task_steps`。
- Worker 顺序执行步骤：逐步标记 running/succeeded/failed，失败即停止并记录失败步骤；重试时 `succeeded/skipped` 跳过。
- 微信：受理后回复步骤清单与「任务 <ID>」查询方式；管理台任务页步骤列同步显示进度。
- 测试：Go 457（+4：计划校验、落库、顺序执行、失败步骤）。



## 0.0.71 — 2026-12-07

### Added — 管理台任务页步骤列（重构阶段四 · PR-6 收尾）

- 任务页新增「步骤」列：有失败步骤显示「失败于 <类型>」，否则显示「已完成/总数」，悬停可看每步状态。
- 文档：Task Orchestrator 同步管理台展示进度。
- 说明：仓库改为 public 后 GitHub Actions 恢复，v0.0.70 与 v0.0.71 连续发布。



## 0.0.70 — 2026-12-07

### Added — 管理台任务 API 返回步骤（重构阶段四 · PR-6 续）

- `GET /admin/api/tasks` 每条任务新增 `steps`（序号/类型/状态/错误码）与 `failed_step`（首个失败步骤类型）。
- 测试：Go 453（+1）。



## 0.0.69 — 2026-12-07

### Added — 任务步骤进度可见（重构阶段四 · PR-6 续）

- `任务 <ID>` 与 AI 工具 `get_task_status` 在任务含多步骤时追加步骤进度（序号/类型/状态/错误码）。
- 新增 `renderTaskSteps` / `taskStepStatusLabel`，最多展示 8 行，保持回复简洁。
- 测试：Go 452（+1：任务详情包含步骤）。



## 0.0.68 — 2026-12-07

### Added — 取消任务（重构阶段四 · PR-6 续）

- 新增命令 `取消任务 [ID]`：默认取消「当前任务」；只允许取消排队中/等待重试的任务，运行中返回「已开始执行，不能取消」。
- 管理台任务页对 `queued`/`retry_wait` 显示「取消」按钮；新增 `POST /admin/api/tasks/{id}/cancel`（审计 `task.cancelled`）。
- 文档：Task Orchestrator 同步取消能力说明。
- 测试：Go 451（+4：仓储取消、两条命令、管理台 API）。



## 0.0.67 — 2026-12-07

### Added — 多步骤任务步骤模型（重构阶段四起步）+ 偏好界面

- 迁移 `0012`：`task_steps`（task_id+step_no 唯一，状态 pending/running/succeeded/failed/skipped）。
- 仓储：批量创建（幂等）、列出、更新状态（开始/成功/失败/跳过），含单测。
- 管理台用户页新增「偏好」按钮：可视化编辑默认文章状态、语言、写作风格。
- 文档：新增 [Task Orchestrator](docs/architecture/TASK-ORCHESTRATOR.md)（步骤模型、恢复、取消规则）。
- 测试：Go 447（+1）。



## 0.0.66 — 2026-12-07

### Added — 用户内容偏好（重构阶段三 · PR-5 续）

- 迁移 `0011`：`user_preferences` 增加 `default_post_status`（draft/pending）、`default_language`、`writing_style`。
- 创建草稿时应用默认文章状态（只允许 draft/pending，避免绕过发布确认）；写作风格与语言注入 AI 提示。
- 管理台 API：`PATCH /admin/api/users/{id}` 支持上述字段（校验状态、截断长度、审计 `user.content_preferences_changed`）；用户列表返回偏好字段。
- 测试：Go 446（+4：存储往返、默认状态生效、提示注入、管理台 API）。



## 0.0.65 — 2026-12-07

### Added — 媒体上传收敛，阶段二完成（8/8）

- `media.upload` 收敛：命令 `上传 <URL>` 与 AI 工具 `wp_upload_media` 共用 `performWriteAction`；新增 `ExecuteWithProcessor` 支持「下载-上传」两步执行。
- 媒体上传统一为 L2（必须确认），摘要含文件名/类型/大小；确认后由任务执行器下载并写入媒体库。
- 修复工具 `wp_upload_media` 此前因提案构建为空返回 `PERM_TOOL_NOT_ALLOWED` 的问题。
- 阶段二完成：创建/更新/发布/回收/插图/SEO/评论审核/媒体上传 8 类写动作全部走同一套校验、站点复核、风险、确认、执行与审计。
- 测试：Go 442（+1：媒体上传双入口一致）。



## 0.0.64 — 2026-12-07

### Added — 评论审核收敛到统一 Service（重构阶段二 · PR-4 收尾其一）

- `comment.approve/spam/trash` 收敛：命令 `批准`/`垃圾`/`删除评论` 与 AI 工具 `wp_moderate_comment` 共用 `performWriteAction`。
- 评论类动作统一走「读目标 → 前置提示（已批准/已垃圾/已回收）→ 风险判断 → 确认 → 审计（`comment.moderated`）」。
- 移除 `commentToolProposal` 与工具侧重复审核实现；`actionTarget` 统一承载文章/评论目标。
- 测试：Go 441（+2：双入口一致、已批准前置提示）。



## 0.0.63 — 2026-12-07

### Added — 裸命令回退与澄清反问（重构阶段三 · PR-5 续）

- `发布` / `删除` 不带 ID 时：优先作用于「当前文章」；没有当前文章则反问「要发布哪一篇」并列出最近 5 条候选（含状态），并提示 `发布 <ID>` 用法。
- 候选为空时提示先「新建 标题|正文」。
- 新增统一回复文案工具（成功/失败/澄清），后续逐步替换各处拼装。
- 测试：Go 439（+3）。



## 0.0.62 — 2026-12-07

### Added — 当前任务指代（重构阶段三 · PR-5 起步）

- 确认消费/自动确认后记录「当前任务」（`conversation_state.current_task_id`）。
- 提示词注入 `（当前任务：#ID）`：让「刚才那个任务好了吗」有确定对象。
- `任务` 命令不带 ID 时优先展示当前任务；`新对话` 清空当前文章与当前任务。
- 测试：Go 436（+3）。



## 0.0.61 — 2026-12-07

### Added — 更新收敛到统一 Service（重构阶段二 · PR-4 续）

- `post.update` 收敛：命令 `更新` 与 AI 工具 `wp_update_post` 共用 `performWriteAction`。
- 行为保持：草稿直执行、已发布/定时/私密走确认（含「变更字段」摘要）；回收站前置提示保留；模型前置语（intro）保留在回复前。
- 移除命令与工具两侧重复的更新提案实现（`proposeUpdateAction` 等）。
- 测试：Go 433（+1：命令与工具在已发布更新上行为一致）。



## 0.0.60 — 2026-12-07

### Added — 发布/回收收敛到统一 Service（重构阶段二 · PR-4 续）

- `post.publish`（含定时发布）与 `post.trash` 收敛：命令 `发布`/`定时`/`删除` 与 AI 工具 `wp_publish_post`/`wp_trash_post` 共用 `performWriteAction`。
- 保留原有前置提示（已发布、已定时、回收站中）与确认摘要话术；定时发布仍支持站点时区解析与「必须晚于当前 60 秒」校验。
- 移除工具侧重复的发布/回收提案实现。
- 测试：Go 432 全绿（发布/定时/删除/前置提示/工具确认用例通过）。



## 0.0.59 — 2026-12-07

### Added — 创建（含说说）收敛到统一 Service（重构阶段二 · PR-4 续）

- `post.create` 收敛：命令 `新建` / `说说` 与 AI 工具 `wp_create_draft` / `wp_create_shuoshuo` 都走 `performWriteAction`（同一校验/风险/执行/审计）。
- 说说创建保留原有行为：`type=shuoshuo` 自动拼图（`image` 参数）、`source=wechat`、回复带「发布/查看」指引；审计沿用 `shuoshuo.created`。
- 移除工具执行器里重复的创建实现。
- 测试：Go 432 保持通过（创建/草稿相关用例全部通过）。



## 0.0.58 — 2026-12-07

### Added — 插图/SEO 收敛到统一 Service（重构阶段二 · PR-4 续）

- 新增 `actionSpec`（`Validate`/`Payload`/`Summary`/`Execute`/`AuditEvent`）与 `performWriteAction`：命令与 AI 工具共用同一套校验、风险判断、确认、执行与审计。
- `post.attach_image`、`post.set_seo` 完成收敛：`插图` 与 `wp_attach_image`、`seo <ID>` 与 `wp_set_seo` 行为一致（草稿直执行、已发布走确认）。
- 移除工具执行器与提案构建里的重复实现；审计沿用 `post.image_attached`/`seo.updated`。
- 测试：Go 432（+1：双入口走同一 Service）。



## 0.0.57 — 2026-12-07

### Added — 统一业务执行层（重构阶段二 · PR-4 基础）

- 新增 `actionCall` / `actionNameForTool` / `actionNameForCmd`：命令与 AI 工具映射到同一套动作名（与 `tasks.action` 同词表）。
- 新增 `guardAction`：写操作执行前重新校验站点归属（命令、AI 工具、任务执行器三条路径），撤销授权后返回 `PERM_SITE_SCOPE_DENIED` 且不产生副作用；统一日志 `action.dispatched` / `action.denied`。
- 任务执行器在执行前复核 `ListSitesForUser`：排队/确认期间被撤权的任务以永久失败结束，不会写入 WordPress。
- 文档：新增 [统一业务执行层](docs/architecture/UNIFIED-ACTION-LAYER.md)。
- 测试：Go 431（+3）。



## 0.0.56 — 2026-12-06

### Added — 风险分级落地（重构阶段一 · PR-3）

- 新增 `riskOf(action, targetStatus)`：L0 只读 / L1 草稿写 / L2 已发布内容修改 / L3 删除与批量；同一动作在草稿上是 L1，已发布上升为 L2。
- 已发布文章上的**插图**（`wp_attach_image` / `插图`）与 **SEO**（`wp_set_seo` / `seo <ID>`）改为先确认再执行；草稿上仍直接执行。
- 新增任务执行器：`post.attach_image`、`post.set_seo`（确认后由 Worker 执行，带幂等键）。
- 测试：Go 428（+5）。



## 0.0.55 — 2026-12-06

### Fixed — 待核对任务禁止直接重试 + 核对流程（重构阶段一 · PR-2）

- `RetryTask` 收紧为只接受 `failed`/`cancelled`；`needs_reconciliation` 直接重试返回 409（避免重复创建文章/重复上传）。
- 新增核对流程 `ReconcileTask`：对 `post.publish`/`post.trash`/`post.update`/`comment.*` 查询 WordPress 真实状态，输出 `succeeded`/`not_occurred`/`unknown` 三态并落库（`store.MarkTaskReconciled`）。
- 管理台：新增 `POST /admin/api/tasks/{id}/reconcile`（审计 `task.reconciled`）；任务页待核对行只显示「核对」按钮。
- 测试：Go 423（+6）。



## 0.0.54 — 2026-12-06

### Added — Task Context V2（重构阶段一）

- 新增迁移 `0010_context_v2`：`conversation_sessions`（按 principal+site 唯一）、`conversation_messages`、`conversation_state`（当前文章/任务/最近结果）。
- 会话上下文落 SQLite：重启不丢；不同站点、不同微信身份互不可见；「新对话」清空该用户全部站点会话。
- 「当前文章」服务端注入：创建/更新/插图/说说成功后记录，下一条消息自动带 `（当前文章：#ID）`，让「这篇文章/再改改」有确定对象。
- 开关 `CONTEXT_V2_ENABLED`（默认开启；存储异常自动回落内存上下文并记 WARN）。
- 文档：新增 [Task Context V2](docs/architecture/TASK-CONTEXT-V2.md)、[产品重构路线](docs/roadmap/PRODUCT-REFACTOR-ROADMAP.md)。
- 测试：Go 417（+7）。



## 0.0.53 — 2026-12-06

### Fixed — `<tool_call>` 泄露 + 引用标记兜底

- 解析 `<tool_call>{"name":…,"arguments":…}</tool_call>`（以及 `<function_call>`）为真正的工具调用，并从回复中剥离标记，不再把 XML 发给用户。
- 引用兜底：上游适配器把引用拼进正文时（`[引用：…]`、`[引用]…[/引用]`、`> 引用：…`、`[Replying to: …]`），Relay 会拆出引用作为 AI 上下文，正文用于命令解析。
- 无引用时把 `item_types` 写入 `inbound_messages.payload`，用于确认上游是否下发了 `ref_msg`。
- 测试：Go 410（+3）。



## 0.0.52 — 2026-12-06

### Fixed — 链接截断 + 语音播放 + 路径前缀 404

- **链接不再被截断**：分段按换行/空格与 URL 边界切分，URL 不会从中间断开。
- **语音可播放**：新增 `AUDIO_CONVERT_CMD`（`{in}`/`{out}`），配置后把 SILK/AMR 语音转 MP3 再上传；未配置时回复注明原始格式无法网页播放，并附带微信自带转写文本。
- **路径前缀 404**：`rest_no_route` 现在提示「插件重装后路径前缀变了，请重新配对」。
- 测试：Go 407（+2）。



## 0.0.51 — 2026-12-06

### Fixed — 插件致命错误（钩子回调不存在）

- 插件 0.8.9 补回缺失的 `Plugin::filter_attribution_date()` 与 `Plugin::allow_extra_upload_mimes()`：此前向 `get_the_date`/`get_the_time`/`upload_mimes` 注册了不存在的方法，导致前台 500、后台文章列表致命错误、媒体上传失败、`wp_update_post` 500。
- 静态钩子集中到 `Plugin::static_hooks()`，契约测试（T72）逐个校验回调可调用，防止同类问题复发。
- 测试：Go 405、插件 72（+1）。



## 0.0.50 — 2026-12-06

### Fixed — 更新 500 可诊断 + 长回复不再丢失

- 插件 0.8.8：`PATCH /posts/{id}` 整段 `try/catch`，未预期异常返回带 `exception` 的 `WP_UPSTREAM_ERROR`，不再裸 500。
- Relay：`error` 日志全部改为字符串（管理台可见真实原因）；`sendSegments` 增加单段 ≤500 字符兜底，长回复（如媒体列表）不会再因超限整条被拒。
- 媒体列表每页改为 5 条，避免回复过长。
- 测试：Go 405、插件 71。



## 0.0.49 — 2026-12-06

### Added — 插图（媒体 ID / URL）

- 插件 `POST /posts/{id}/image`：按 `media_id` 或 `url` 把 `<figure><img></figure>` 追加到正文；媒体不存在返回 `WP_OBJECT_NOT_FOUND`。
- Relay：命令 `插图 <文章ID> <媒体ID|URL>`、AI 工具 `wp_attach_image`（22 个工具）。
- `wp_update_post` 失败日志补全 `error` 原文（此前被日志面板丢弃）。
- 测试：Go 405（+2）、插件 71（+1）。



## 0.0.48 — 2026-12-06

### Docs — 文档全面同步

- 新增 [故障排查手册](docs/troubleshooting.md)（WP 500、事件轮询、确认码、AI 回复、媒体、白屏、发布失败、备份恢复）。
- README / 项目定义 / 路线图 / 测试 / 数据库 / 确认流程 / 权限 / iLink 验证 / 使用教程 / 开发指南全部按当前实现更新：19 端点、21 工具、403 Go 测试、70 插件测试、迁移 0001–0009、自动确认、强制删除、引用回复、博友圈、媒体列表。
- 修正插件 zip 名称与错误码登记（`SITE_IN_USE`）、观测事件（`media.uploaded`、`seo.updated`）。



## 0.0.47 — 2026-12-06

### Added — 媒体列表、说说配图、来源标记移位、参数容错

- **媒体列表**：插件 `GET /media`（分页 + 类型）；Relay 命令 `媒体 [页]` 与工具 `wp_list_media`（21 个工具）。
- **说说配图**：`wp_create_shuoshuo` 支持 `image` 参数，正文自动拼 `<figure><img>`。
- **来源标记**：`POST /posts` 支持 `source`；微信 Bot 说说把「来自微信BOT」显示在日期/阅读量区域（`get_the_date` 过滤），不再写进正文。
- **参数容错**：工具参数被模型序列化成字符串（`"{\"title\":...}"`）时自动解包，修复 `AI_TOOL_CALL_INVALID`。
- 管理台静态资源改为 `no-cache`，升级后不再跑旧前端（自动确认开关看不到的问题）。
- 引用回复：AI 请求日志增加 `quote_length` 便于确认引用是否进入上下文；系统提示要求回答简明、不整段复制手册。
- 测试：Go 403（+4）、插件 70（+1）。



## 0.0.46 — 2026-12-06

### Added — 强制删除站点 + 微信引用回复

- **强制删除站点**：站点有历史任务/确认记录时，后台删除会提示「强制删除并清理」，一并清理任务、确认记录与事件（`DELETE /admin/api/sites/{id}?force=1`）；适用于 WordPress 已失效、准备重新接入。
- **微信引用回复**：入站消息带 `quote`（被引用消息摘要），Relay 把它作为上下文传给 AI；命令解析仍只用正文。
- 测试：Go 399（+5）。



## 0.0.45 — 2026-12-06

### Fixed — 插件启动不再挂全局过滤器 + 错误可见

- 插件 0.8.5：把 `upload_mimes` 过滤器从插件启动移到真正上传时注册，避免启动阶段异常导致整站 500；新增启动冒烟测试（8 个控制器、Friends_Controller）。
- Relay：所有 `error` 日志改成字符串（管理台日志面板此前丢弃 `slog.Any("error", err)`，看不到原因）；`site.events_poll_failed` 增加 `error_code`。
- 测试：Go 394、插件 69。



## 0.0.44 — 2026-12-05

### Fixed — 站点授权 CLI + 事件轮询退避

- 新增 `site grant --site-id --user-id --role` 与 `site members --site-id`：修复「账号没有关联站点（PERM_SITE_SCOPE_DENIED）」时无处授权的问题。
- 站点事件轮询失败改为指数退避（1→2→4…分钟，上限 30 分钟），WARN 只在首次与每 10 次输出，日志带 `failures` 与 `next_interval_seconds`，不再每分钟刷屏。
- 测试：Go 395（+4）。



## 0.0.43 — 2026-12-05

### Added — 语音/文件直传 + 博友圈（See Friends）

- **语音直接上传**：微信语音/文件不再转文字，直接上传到媒体库并返回 ID/URL。
- **多格式上传**：`/media` 支持图片、音频（mp3/m4a/amr/silk/ogg/wav）、视频（mp4/mov/webm）、PDF/ZIP/文本；图片上限 10 MiB、其它 32 MiB；注册 silk/amr/m4a/opus 上传类型。`上传 <URL>` 同步支持任意媒体。
- **博友圈**：插件新增 `GET /friend-posts` 读取 See Friends 插件的友链 RSS 聚合；Relay 新增命令 `博友圈 [N]` 与工具 `wp_list_friend_posts`（20 个工具）。
- 测试：Go 391、插件 68（+1 博友圈）。



## 0.0.42 — 2026-12-05

### Fixed — 语音用微信自带转写 + 任务状态 + 工具调用标记不再泄露

- **语音**：入站语音优先使用微信自带的转写文本（`voice_item.text`），不再强制下载音频走 STT；仅当微信未给转写时才回落到 STT。
- **任务状态**：新增命令 `任务 [ID]` 与 AI 工具 `get_task_status`（19 个工具），可直接回答「发布成功了吗/失败原因」。
- **DSML 泄露**：模型返回原生工具调用标记（DeepSeek `<||DSML|| ...>`）时解析为 tool_call 并剥离标记，不再把原始 XML 发给用户；无法解析时也不会外泄。
- 测试：Go 391（+5）。



## 0.0.41 — 2026-12-05

### Added — AI 能力扩展、使用手册进上下文、按用户自动确认

- **AI 工具 14 → 18**：新增 `get_help`（内置使用手册）、`wp_list_sites`、`wp_switch_site`、`wp_list_events`。
- **使用文档进 AI 上下文**：`relay/internal/relay/knowledge/usage.md` 内置，AI 回答「怎么发布/确认码/媒体/SEO/绑定」时先查手册再答；系统提示要求不编造功能。
- **按用户自动确认**：迁移 0009 `user_preferences.auto_confirm`；后台「用户」页可开关；开启后该用户发布/删除/审核/更新/媒体/SEO 直接提交任务（审计 `confirmation.auto_confirmed`），默认关闭。
- 管理台新增 `PATCH /admin/api/users/{id}`（审计 `user.auto_confirm_changed`）；用户列表返回 `auto_confirm`。
- 修复 `wp_upload_media` 的 `url` 参数曾被「禁止字段」误拒；`wp_switch_site`/`wp_list_events` 参数改为 `site`。
- 测试：Go 386（+6）、插件 67。



## 0.0.40 — 2026-12-05

### Fixed — 发布 500 根因 + AI SEO（Yoast）

- **发布 500 根因**：REST 请求默认未加载 `wp-admin/includes/post.php`，直接调用 `wp_check_post_lock()` 触发 PHP 致命错误（WP 返回“此站点遇到了致命错误”）。插件改为按需 `require_once` 并兜底 `false`。
- **AI SEO**：插件新增 `POST /posts/{id}/seo`（写入 `_yoast_wpseo_title` / `_yoast_wpseo_metadesc` / `_yoast_wpseo_focuskw`）；Relay 新增命令 `seo <ID>`（AI 生成标题/描述/关键词并写入）与工具 `wp_set_seo`。
- 测试：Go 380（+3 SEO 解析/命令/执行）、插件 67（+1 SEO 写入 + 路由）。



## 0.0.39 — 2026-12-05

### Fixed — 发布任务 500 可诊断

- 插件 0.8.2：发布/回收/更新文章时用 `try/catch (Throwable)` 包裹 `wp_update_post`/`wp_trash_post`，WordPress 钩子抛错时返回带 `exception` 的 `WP_UPSTREAM_ERROR`，而不是裸 500。
- Relay：`task.failed` 日志新增 `error`（插件错误原文），可直接定位失败原因。
- 测试：Go 377、插件 66。



## 0.0.38 — 2026-12-05

### Fixed — 管理台登录后白屏（生产级改造）

- **根因**：`Icon` 组件按 `[tag, attrs]` 解析 Lucide 图标，而 Lucide 实际结构是 `[tag, attrs, children]`，导致 React 渲染抛出 minified #130（element type invalid）→ 无错误边界 → 整页白屏。
- 修正图标解析（兼容两种结构），并加 **ErrorBoundary + 全局 error 兜底**：出错显示错误信息而不是白屏。
- **生产级构建**：JSX 在构建期预编译为 `static/admin_app.js`，运行时不再加载 Babel（-2.8MB）也不依赖 `unsafe-eval`；CSP 收紧为 `script-src 'self'`。
- 新增 `scripts/build-admin.sh`（改动前端时重新编译）；已用 jsdom 冒烟测试 11 个页面 + 登录页，全部渲染正常。
- 测试：Go 377、插件 66。



## 0.0.37 — 2026-12-05

### Changed — token/上下文可设 0 不限制 + 管理台静态资源本地化

- `AI_MAX_OUTPUT_TOKENS`：范围改为 0–1000000，**0 = 不限制**（请求不下发 `max_tokens`）；后台输入框同步放开 8192 上限。
- `AI_CONTEXT_TURNS`：范围改为 0–10000，**0 = 不限制**（保留全部上下文轮次）；后台输入框同步放开。
- 修复后台 0 值显示被回退为默认值的问题。
- 管理台图标修复：React/ReactDOM/Lucide/Babel 改为**随 Relay 内置**（`/admin/static/`），不再依赖外网 CDN；CSP 收敛为 `'self'`。
- 测试：Go 377（新增静态资源用例）。



## 0.0.36 — 2026-12-05

### Fixed — 对话失效、说说发布与原生媒体

- **AI 输出容错**：模型把 JSON 包在 ```json 代码块里、前后带说明、或直接回自然语言时不再报 `AI_INVALID_OUTPUT`；提取第一个 JSON 对象解析，纯文本按回复返回。
- **public 类型读写**：插件 `GET /posts/{id}`、`PATCH`、回收站等路径改为 `show_in_rest || public`，修复 Argon `shuoshuo` 发布时报 `WP_NOT_SUPPORTED`。
- **原生媒体**：入站 `message_type` 映射为 `image/voice/file`，修复图片/语音消息 `record inbound` 内部错误。
- **空标题**：无标题草稿（说说）不再显示 `《》`。
- 测试：Go 376（容忍解析、媒体类型、JSON 提取）、插件 66（shuoshuo 读取）。



## 0.0.35 — 2026-12-05

### Changed — 微信 Bot 固定功能重设计：对话优先 + 两字命令兜底

- **对话优先**：AI 开启时，除安全/账号命令外的全部消息先交给模型（带多轮上下文 + 工具）；模型失败且命令可识别时回落到固定链路。
- **两字命令**：`说说`、`新建 <标题>|<正文>`、`更新 <ID>|<正文>`、`发布 <ID>`、`定时 <ID> <时间>`、`删除 <ID>`、`文章 [ID]`、`草稿 [页]`、`站点`、`评论 [ID]`、`批准/垃圾/删除评论`、`上传/转写/语音`、`确认/取消/绑定/解绑/帮助/能力`、`切换 <ID>`、`事件`、`待审`、`新对话`。
- **安全命令永远确定性**：`确认/取消/绑定/解绑/帮助/新对话` 以及无工具覆盖的 `站点列表/切换站点/转写/语音成文/站点事件` 不进模型。
- **帮助分层**：`帮助` 一屏概览，`帮助 文章` 等按分组查看明细。
- **新增**：`更新 <ID>|<正文>` 修改草稿正文（已发布文章转确认）；`文章` 无 ID 列出最近文章。
- 测试：Go 371（新增两字命令解析、AI 路由用例）。



## 0.0.34 — 2026-12-05

### Added — 创建文章/说说草稿命令 + 微信原生媒体

- 新命令 `创建文章 <标题>|<正文>`（正文可空）与 `说说草稿 <内容>`，创建草稿后直接返回 **ID、编辑链接、发布/查看命令**。
- `说说 <内容>` 的回复同样给出 ID、编辑链接与发布方式。
- 微信原生**图片消息**：下载并解密 CDN 媒体 → 上传 WordPress 媒体库 → 回复媒体 ID 与 URL（可直接插入草稿）。
- 微信原生**语音消息**：下载解密 → STT 转写 → AI 润色 → 生成草稿确认码。
- 通道层新增入站媒体下载/解密（AES-128-ECB，兼容 base64 与图片 hex 密钥）。
- 测试：Go 370（新增创建命令、媒体解密用例）。



## 0.0.33 — 2026-12-04

### Fixed — AI 自然语言在后台开启后仍不生效

- 根因：`buildAssistant` 用启动时的环境变量 `AI_ENABLED` 判断，后台「配置」热开启 AI 不会构造编排器，自然语言永远回落到固定命令。
- 修复：只要注入了模型客户端就构造编排器；是否启用改由运行期 `ai.enabled` 在分发层判断，后台开启后立即生效（无需重启）。
- 保留配置错误校验：环境变量 `AI_ENABLED=true` 但未注入 provider 仍拒绝启动。

### Added — 说说来源标记

- 经微信 Bot 发布的说说（`说说 <内容>` 与 AI `wp_create_shuoshuo`）在正文末尾追加「来自微信BOT」标记（已有则不重复）。

### Changed — 管理台界面重写

- 按用户提供的单文件 React 版本重写 `/admin`：左侧分组导航、暗色控制台风格、移动端自适应。
- CSP 相应放开 `fastly.jsdelivr.net` 与 `unsafe-eval`（React/Babel/Lucide 由 CDN 加载）；接口契约不变。



## 0.0.32 — 2026-12-04

### Fixed — sendmessage 单请求多 item 导致 invalid arguments（根因）

- 日志证据：短回复（1 段）全部 `channel.sent` 成功；长回复（帮助文本被拆成 2 段 → item_list 含 2 个 item）全部 `ret=-2 invalid arguments`。
- 按协议「出站单条 item 一条消息」：多分段回复改为逐段发送，每请求只带 1 个 text item；任一失败即停止并返回已投递段数。
- 测试：Go 366（更新多分段→两次请求断言）。



## 0.0.31 — 2026-12-04

### Changed — 发送拒绝日志带完整请求

- `ilink: sendmessage rejected` 日志增加 `base_url`、`to`、`has_context_token` 与 `request_body`（完整请求 JSON），便于逐字段核对协议差异。



## 0.0.30 — 2026-12-04

### Fixed — 补齐 bot_agent + 修正 ret=0 语义（对照腾讯官方协议）

- `base_info` 补 `bot_agent: wpbot-relay/0.0.30`（官方客户端 buildBaseInfo() 始终携带，缺失被判 invalid arguments）。
- 修正响应语义：官方 sendmessage 成功响应为 `{"ret":0,"errmsg":""}`，**不含 message_id**；`ret=0` 即送达（Sent），不再误判「无 message_id = 未送达」。
- 依据：[Tencent openclaw-weixin 官方协议文档](https://github.com/Tencent/openclaw-weixin/blob/main/docs/protocol.md) 的 sendMessage 章节。



## 0.0.29 — 2026-12-04

### Fixed — 对齐 openclaw-weixin 2.4.6 协议头与版本

- sendmessage 补上 `iLink-App-Id: bot` 与 `iLink-App-ClientVersion: 132102`（0x00020406 = 2.4.6）两个客户端标识头。
- `base_info.channel_version` 由旧 SDK 的 `2.0.0` 改为 `2.4.6`（协议对 sendmessage 校验严格，旧版本被判 invalid arguments）。
- 依据：dsh-wechat-bridge 对 Tencent/openclaw-weixin 2.4.6 的逐字段移植对照（实测 2.4.6 头环境 + channel_version=2.4.6 → ack 带 message_id）。



## 0.0.28 — 2026-12-04

### Fixed — 按协议补齐 sendmessage 请求体

- 请求体补上 `msg.from_user_id`（bot 外发为空）、`msg.client_id`（时间戳+随机，出站唯一）与顶层 `base_info.channel_version=2.0.0`（与 getupdates 一致）。
- 修复 `ret=-2 invalid arguments`（缺失 base_info/from_user_id/client_id 所致）。
- 新增 `channel.send_request` debug 日志，可直接核对发出的原始 JSON。



## 0.0.27 — 2026-12-03

### Fixed — 移除 client_id（导致 invalid arguments）

- 移除 sendmessage 请求体里的 `client_id`：该字段导致上游 `ret=-2 invalid arguments`。现与 lib-x/ilink SDK 请求形状一致。
- `ret=0` 无 `message_id` 由「发送失败」改为「已发出但无法确认」（`channel.send_unknown`，不重试、不刷屏）。
- 新增 `CHANNEL_INVALID_ARGUMENTS`（参数非法，不重试）。



## 0.0.26 — 2026-12-03

### Fixed — sendmessage 拒绝按语义分类（不再盲目重试）

- 发送拒绝按 errmsg 分类：`ret=-2 prepare failed/unknown error` → `CHANNEL_QUOTA_EXHAUSTED`（立即弃投不重试）；`-12/rate/freq` → 限流（退避）；`-14` → 会话过期。日志带 `ret/errcode/errmsg`。

### Added — 后台日志增强 + 移动端 + AI 上下文可配

- 管理台「日志」显示结构化字段（ret/errmsg/error_code 等），并加「复制」「下载」按钮。
- 导航在移动端切换为下拉分组（微信/账号/运维），头部自适应。
- AI 多轮上下文轮数可配（`AI_CONTEXT_TURNS` 或后台「配置」页 `ai.context_turns`，默认 10，范围 1–50）；回复语气改为自然口语化。
- 测试：Go 366（新增发送失败分类、配额用例）。



## 0.0.25 — 2026-12-03

### Added — AI 自然语言多轮上下文 + 说说工具

- AI 自然语言新增对话上下文：每用户保留最近 6 轮（user/assistant），模型可理解「刚才那条」「接着说」等指代；`新对话` 清除上下文。
- 新工具 `wp_create_shuoshuo`（R1）：把「发一条说说：…」映射为 shuoshuo 草稿；`wp_create_draft` 的 title 改为可选。
- 上下文为进程内、按用户隔离、只存文本、重启清空（不落库，避免正文持久化）。
- 测试：Go 364（新增上下文传递/重置、说说工具、AI history 组装）。



## 0.0.24 — 2026-12-03

### Added — Argon 主题「说说」接入

- 插件 0.8.0：创建文章 `type` 支持 public 内容类型（Argon `shuoshuo` 说说未开 REST 也可用）；`title` 改为可选，支持无标题短文。
- Relay：新命令 `说说 <内容>` —— 以 `shuoshuo` 类型创建说说草稿，再 `发布 <ID>` 公开（沿用确认流程）。
- 审计 `shuoshuo.created`；帮助文本补充 `说说` 与 `上传媒体`。
- 测试：Go 360（新增命令解析/创建用例）、插件 65（新增 shuoshuo 空标题创建）。



## 0.0.23 — 2026-12-03

### Changed — 会话过期进入终态并提示重新扫码

- 适配器检测到 iLink 会话过期（errcode -14）后返回 `ErrSessionExpired`；监督器进入「凭据过期」终态，不再当作「意外停止」刷屏。
- `/admin` 通道页显示红色横幅「会话已过期，需要重新扫码」，并提示先扫码再启动。
- `GET /admin/api/ilink/status` 增加 `credential_expired` 字段；审计事件 `channel.credential_expired_terminal`。
- 测试：Go 358（新增监督器终态用例）。



## 0.0.22 — 2026-12-03

### Fixed — 补齐 sendmessage 必需头与 client_id（定位 ret=0 无 message_id）

- 发送补上 `AuthorizationType: ilink_bot_token` 与 `X-WECHAT-UIN`（防重放，每请求随机）——此前自行构造时漏掉，可能被上游 ack 后静默丢弃。
- `msg` 增加 `client_id`（客户端生成、出站唯一，用 request_id）——协议要求，缺失时服务器 ack 但不签发 message_id。
- `channel.sent` 的 `message_id` 现在是真实送达凭据。



## 0.0.21 — 2026-12-03

### Fixed — sendmessage 缺 message_id 判为未送达

- iLink 适配器不再用 SDK 的 Send（只查 ret），改为自行构造 `sendmessage` 并校验响应：`ret=0` 但缺 `message_id` 视为未送达（`CHANNEL_NOT_DELIVERED`，不自动重试）；`ret=-14` 判凭据过期。
- `channel.sent` 增加 `message_id`；上游 `ret!=0` 记录 `errmsg`。

### Added — 管理台日志标签页

- 新增内存日志环形缓冲（`internal/logring`，最近 500 条）与 `GET /admin/api/logs`；`/admin` 新增「日志」标签页，实时展示最近 200 条、每 3 秒刷新。
- 测试：Go 357（新增 message_id 判定、凭据过期、日志捕获、日志 API）。



## 0.0.20 — 2026-12-03

### Changed — 回复投递诊断（排查“已发送但微信不显示”）

- `channel.sent` 增加 `has_context_token`；回复缺少会话上下文时记录 `channel.reply_no_context`（iLink 依赖 context_token 路由到具体会话）。



## 0.0.19 — 2026-12-02

### Added — 语音输入完整链路（转写→润色→预览→确认→草稿）

- 新命令 `语音成文 <音频URL>`：转写 → AI 润色为 {标题, HTML 正文} → 预览确认 → 保存草稿（`post.create` 任务，确认后执行）。
- `转写 <音频URL>` 保留为纯转写；未启用 AI/STT 时返回明确提示。
- 执行器新增 `post.create`（草稿）；润色失败写 `voice.polish_failed`。
- 测试：Go 353（新增语音成文链路）。



## 0.0.18 — 2026-12-02

### Fixed — 站点事件轮询 400（since 毫秒精度）

- 事件轮询初始 `since` 从 `...SS.000Z`（毫秒）改为 `...SSZ`（秒），符合插件严格校验，消除新站点首轮 `site.events_poll_failed` 的 `WP_INVALID_PARAM` 刷屏。
- 回复成功投递新增 `channel.sent` 日志（此前成功静默，无法确认是否已发出）。

### Added — 语音转写基础（STT）

- 新增 `internal/stt`（OpenAI 兼容 `/audio/transcriptions`，复用 AI BaseURL/APIKey，默认 `whisper-1`）。
- 新命令 `转写 <音频URL>`（`语音转写`）：下载音频（SSRF 校验/≤25MiB）→ 转写 → 返回文本；未配置 STT 返回 `AI_DISABLED`。
- 润色→预览→确认→发布复用既有草稿/发布确认流程；微信语音消息直传待 iLink 语音负载验证。
- 测试：Go 352（新增 STT 客户端/校验、命令解析、转写处理）。



## 0.0.17 — 2026-12-02

### Added — Relay 媒体上传命令与工具

- `wpclient.UploadMedia` 调用 `POST /media`；新命令 `上传媒体 <URL>`（`上传图片 <URL>`）下载 https 图片 → 确认 → 创建附件。
- 新工具 `wp_upload_media`（R2，确认，`upload_files`，`media.upload` 任务）；下载复用 SSRF 校验、不跟随重定向、≤5 MiB。
- 执行器新增 `media.upload`（重新下载后上传，幂等键复用）。
- 测试：Go 348（新增 UploadMedia、命令解析、提议/下载失败、摘要）。



## 0.0.16 — 2026-12-02

### Added — 插件图片上传端点 /media

- 插件 0.7.0 新增 `POST /media`：接收 base64 图片（`image/jpeg|png|gif|webp`），要求 `upload_files`，创建 WordPress 附件并返回 id/url。
- 支持幂等（`media.upload` scope）、按用户限流、请求体/解码尺寸双重校验；未知字段/非法 MIME/非法 base64 拒绝。
- 仓储/管理台无改动；Relay 上传命令与微信图片接入后续版本接入。
- 测试：插件 64（新增 T61–T64 成功/权限/校验/幂等）。



## 0.0.15 — 2026-12-02

### Added — 管理台用户/身份管理与任务重试

- 新增「用户」「身份」标签页：查看用户列表与已绑定微信身份；身份可一键「解绑」（`principal.revoked` 审计）。
- 任务列表失败/取消/待对账可点「重试」重新入队（`task.retried` 审计）。
- 新接口：`GET /admin/api/users`、`GET /admin/api/principals`、`POST /admin/api/principals/{id}/revoke`、`POST /admin/api/tasks/{id}/retry`（登录 + CSRF）。
- 仓储新增 `ListUsers`/`ListPrincipals`/`RevokePrincipalByID`/`RetryTask`（含不可重试/不存在状态码）。
- 测试：Go 345（新增用户/身份/解绑/重试仓储与 API）。



## 0.0.14 — 2026-12-02

### Added — P1 站点事件查询

- 新命令 `站点事件`（`事件` / `events`）：查看当前站点最近事件（`comment.pending`、`post.updated`），含摘要与发生时间。
- 仓储新增 `ListSiteEventsForSite`（按站点倒序，复用 event_id 去重与索引）。
- 微信主动推送依赖 iLink 主动消息能力，未验证，暂以查询命令替代（已在功能规格标注）。
- 帮助文本同步；测试：Go 342（新增命令解析 + 渲染）。



## 0.0.13 — 2026-12-02

### Added — P1 定时发布与时区处理

- 新命令 `定时发布 <ID> <时间>`：按站点 IANA 时区解析本地时间并换算 UTC `date_gmt`，走确认流程后写 `status=future`。
- 支持 `YYYY-MM-DD HH:MM[:SS]`、`YYYY-MM-DDTHH:MM[:SS]`、`HH:MM`（当日）；至少 60 秒后；非法时区回落 UTC。
- 确认摘要显示「站点时间」；插件侧 `date_gmt` 校验沿用既有实现。
- 帮助文本与路线图/功能规格同步；测试：Go 340（新增命令解析 + 时区换算）。




## 0.0.11 — 2026-12-02

### Added — 站点列表编辑名称/备注与删除

- 迁移 `0007_site_note.sql`：sites 增加 `note` 列。
- 管理台站点列表新增「编辑」（名称/备注）与「删除」；删除前若有任务/确认记录返回 409（建议停用而非删除）。
- 新接口：`PATCH /admin/api/sites/{id}`、`DELETE /admin/api/sites/{id}`（登录 + CSRF）。
- 审计新增 `site.updated` / `site.deleted`；后台界面重构为标签页 + 卡片 + 状态徽标 + Toast。
- 测试：Go 337（新增站点元数据/删除约束 + 管理台 PATCH/DELETE）。



## 0.0.10 — 2026-12-02

### Added — P1 多站点切换

- 迁移 `0006_user_preferences.sql`：用户默认站点偏好。
- 新命令：`站点列表`（列出可用站点与当前）、`切换站点 <ID>`（设置默认站点）；未设置时按最小 site_id 确定性路由。
- 多站点时回复自动附「本次使用：《站点》」提示；切换写 `site.switched` 审计。
- 测试：Go 335（新增多站点切换路由/越权拒绝/偏好持久化）。



## 0.0.9 — 2026-12-02

### Added — 管理台站点操作、任务与审计

- 站点列表新增「检查」「停用/启用」：检查会真实访问 `/health`、`/site` 并回写状态/版本/时区。
- 新增「最近任务」（状态、尝试次数、错误码）与「最近审计」（事件、主体、结果、错误码）只读面板。
- 新接口：`POST /admin/api/sites/{id}/check`、`POST /admin/api/sites/{id}/status`、`GET /admin/api/tasks`、`GET /admin/api/audit`（登录；写操作 + CSRF）。
- 审计新增 `site.checked` / `site.check_failed` / `site.status_changed`；测试：Go 333。



## 0.0.8 — 2026-12-02

### Fixed — 容器重启后通道静默停止导致“不回复”

- 启动时若 iLink 凭据文件已存在，自动启动通道（不再要求必须设置 `ILINK_SDK`）；管理台「停止通道」只对当前进程有效，重启后恢复。
- 自动启动失败只告警，不影响管理台；可在 `/admin` 查看 `last_error` 后重新扫码/启动。
- 测试：Go 332（新增凭据文件探测）。



## 未发布（Unreleased）

### Docs — 使用教程（2026-12-02）

- 新增 [使用教程](docs/usage-tutorial.md)：微信绑定/解绑、命令表、发布与评论审核的确认流程、任务结果查看、管理台日常、故障提示对照、安全建议与已知限制。
- 文档索引与 README 增加入口。


## 0.0.7 — 2026-12-02

### Added — 管理台站点列表、耗时诊断与 AI 连接测试

- `/admin` 新增 **站点列表**：ID、名称、URL、状态、插件版本、最近检查时间（不返回凭据引用）。
- 新增 **最近消息耗时**：内存保留最近 20 条 `message.processed` 的 request_id/耗时/结果，用于定位回复慢。
- 新增 **测试 AI 连接**：用当前运行配置做一次最小模型调用，返回模型名、耗时与错误；失败写 `ai.test_failed`。
- 新接口（登录态；写操作 + CSRF）：`GET /admin/api/sites`、`GET /admin/api/timings`、`POST /admin/api/ai/test`。
- 文档补充排障：回复慢先看耗时面板，AI 不工作先点测试。
- 测试：Go 331（新增站点/耗时/AI 测试 API）。



## 0.0.6 — 2026-12-02

### Added — 管理台生成微信绑定码

- `/admin` 新增「微信绑定」：生成一次性绑定码（8 位，默认绑定当前管理员，TTL 10 分钟、单次使用），页面显示「在微信里发送：绑定 XXXX-XXXX」。
- 新接口：`POST /admin/api/binding-code`（登录 + CSRF，`user_id` 可省略，`ttl_seconds` 60–3600）。
- 审计 `binding.code_created`；数据库仍只存 SHA-256，重复生成使旧码失效。
- 微信提示「你的微信尚未绑定」时无需 CLI，直接在后台生成即可；CLI `wpbot-relay bind code` 仍可用。
- 测试：Go 330（新增管理台绑定码 API：CSRF、格式、哈希落库、越权用户）。



## 0.0.5 — 2026-11-30

### Fixed — 通道启动读取空凭据路径 & 二维码编码内容错误

- `ILINK_CREDENTIAL_REF` 为空时，扫码登录保存到默认 `/data/ilink/token.json`，但适配器启动拿到空路径（`stat : no such file`）。现在启动通道与扫码登录共用同一解析结果，默认路径一致。
- 二维码内容改为官方页面 URL（`qrcode_img_content`/`scan_url`），不再编码原始 `qrcode` token：此前微信扫码只会显示一串字符，无法进入授权流程。`qrcode` 仅作兜底。
- 新增二维码内容选择测试；Go 329 测试。



## 0.0.4 — 2026-11-30

### Added — 管理台运行时启停 iLink 通道

- 新增 `internal/channelrt.Supervisor`：同一时刻单个适配器实例，Start/Stop 串行化，停止等待退出，运行错误记录为 `last_error`。
- 管理台 `/admin` 新增「启动通道 / 停止通道」按钮与状态（凭据、运行中、最近错误）；扫码成功后点启动即可收发，**无需重启**。
- 新增接口：`POST /admin/api/ilink/start`、`POST /admin/api/ilink/stop`（登录 + CSRF）；状态接口增加 `running/controllable/last_error`。
- `ILINK_SDK` 改为可选自动启动：设置后容器启动会尝试启动通道，凭据缺失/无效只告警，不再阻止服务启动；未设置时可在管理台手动启动。
- 审计新增 `channel.start_requested` / `channel.stop_requested`；部署/配置/教程/1Panel 文档同步；Go 328 测试（新增 3）。



### Docs — 1Panel 界面操作部署教程（2026-11-30）

- 新增 [1Panel 界面操作教程](docs/1panel-ui-tutorial.md)：容器→镜像/编排、容器终端取令牌、网站反向代理与密码访问（`/pair` 不加密）、`/setup`、`/admin`、插件配对、计划任务备份、界面升级与排障。
- 新增 `deploy/1panel/docker-compose.ui.yml`（无变量、可直接粘贴）。
- 文档索引与 README 增加入口。


### Docs — Docker Compose 编排部署教程（2026-11-29）

- 新增 [Docker Compose 编排部署教程](docs/docker-compose-tutorial.md)：仓库 Compose 与 1Panel 编排两条路径、插件 ZIP 安装、`/setup` 向导、`/admin` 配置/配对、反向代理与 `/pair` 暴露、备份升级与排障清单。
- 文档索引与 README 增加入口。


### Added — 管理台 iLink 二维码登录（2026-11-29）

- `/admin` 新增 iLink 区域：获取二维码、轮询扫码状态、显示凭据/通道状态；扫码成功后凭据写入 0600 文件。
- 新增接口：`GET /admin/api/ilink/status`、`POST /admin/api/ilink/login`（登录 + CSRF）、`GET /admin/api/ilink/login/{id}`。
- 管理台登录与安装向导共用 `channel.LoginAndSave`，避免两套登录实现漂移；适配器启停仍需设置 `ILINK_SDK` 并重启（页面有提示）。
- 新增 1 个 Go 测试（合计 321）：iLink 状态鉴权、CSRF 要求、二维码会话轮询。


### Added — 运行配置热更新（2026-11-29）

- 新增 `internal/settings`：环境变量为基线、`app_settings` 覆盖值在启动时加载并校验；保存时先构建候选运行快照，校验通过才落库并原子切换，失败不改变现有配置。
- 敏感值（`AI_API_KEY`）用 `ENCRYPTION_KEY` 密封入库，管理台接口只返回是否已配置；保存动作写 `settings.updated` 审计（只记键名）。
- 热更新范围：AI（模型/端点/Key/超时/输出上限，保存后重建 Provider）、限流、确认 TTL、去重保留、WP 超时/分页、SSRF 私网开关、站点事件轮询间隔；监听地址/数据库/密钥/iLink 等仍需重启。
- `Processor`/`EventPoller` 改为读取热更新快照；确认服务 TTL 与限流器支持无锁竞态的安全更新。
- `/admin` 增加「运行配置」表单（含敏感值留空不修改），并显示哪些键覆盖了环境变量。
- 可观测性新增 3 个事件（共 82 个）；配置参考新增热更新章节，安全设计/教程/README 同步。
- 新增 4 个 Go 测试（合计 319）：默认值/保存/持久化/敏感值加密、非法配置拒绝、订阅通知、管理台设置 API 与 CSRF。

### Added — 管理台登录与安全基础（2026-11-29）

- 迁移 `0005_admin.sql`：`admin_credentials`（PBKDF2 派生值）、`admin_sessions`（token 哈希 + CSRF）、`app_settings`（热更新配置，后续接入）、`pairing_codes`（WP 配对码，后续接入）。
- 新增 `/admin` 管理台登录页与 API：登录/会话/退出；Cookie HttpOnly + SameSite=Strict，生产自动 Secure；写操作要求 CSRF；登录失败按 IP+显示名限流。
- 口令使用标准库 `crypto/pbkdf2`（SHA-256，60 万次迭代）+ 随机盐；改密强制旧会话下线。
- 安装向导创建管理员时要求设置管理口令；CLI 新增 `admin set-password --user-id <ID> --password-file <文件|->`。
- 可观测性新增 5 个管理台安全事件（共 79 个）；数据库设计、安全设计、部署教程、部署指南与 README 同步。
- 新增 9 个 Go 测试（合计 315）：口令派生/校验、会话生命周期/过期、登录限流、管理台登录/CSRF/退出、CLI 改密。

### Added — 一键启动与 Web 安装向导（2026-11-29）

- 新增 `wpbot-relay up` 容器入口：首次启动生成 32 字节加密密钥文件（`/data/secrets/encryption.key`，0600）→ 应用迁移 → 启动服务；镜像默认 `CMD ["up"]`。
- 新增 Web 安装向导 `/setup`（[internal/setup](relay/internal/setup/)）：首次安装时自动生成一次性令牌（`/data/setup-token`），浏览器完成创建管理员、注册站点（真实 `/health` + `/site` 校验）、扫码登录 iLink、生成微信绑定码、完成安装（删除令牌并关闭向导）。
- 安全：全部写操作要求 `X-Setup-Token`（常量时间比较）；安装完成后 API 返回 410；页面带严格 CSP；令牌与凭据只写 0600 文件、不回显日志。
- 站点注册逻辑抽到 `relay.RegisterSite`（CLI 与向导共用），补上文档承诺的健康检查与站点信息校验，失败不入库。
- Docker Compose 简化：`env_file` 可选（Compose ≥2.24）、加密密钥自动生成、一条 `docker compose up -d --build` 即可启动；新增 `deploy` 默认 `ENCRYPTION_KEY_FILE`。
- 新增 11 个 Go 测试（合计 307）：密钥生成、向导令牌/管理员/站点/绑定码/iLink 轮询/完成关闭、站点注册校验。
- 文档：部署教程改为「方式 A Web 向导 / 方式 B CLI」双轨，部署指南、可观测性（新增 3 个事件，共 74 个）、README、开发者指南同步。

### Added — 真实 iLink 通道适配器（lib-x/ilink v0.2.0）

- 选型 [ADR-0009](docs/adr/0009-ilink-sdk-selection.md)：对比 `lib-x/ilink`（MIT、零依赖、v0.2.0）与 `the-yex/wechat-ilink-sdk`（Apache-2.0、CGO sqlite3 示例依赖、无 tag）后选择前者；[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) 随附 MIT 声明。
- `relay/internal/channel/ilink.go`：消息 → `channel.Envelope`（message_id/context_token/create_time_ms 映射，群聊忽略，媒体只传引用），回复 → `sendmessage`（`Reply.ConversationRef` 透传 context_token），会话失效（errcode=-14）转 `session.credential_expired`。
- 凭据：`channel login` 扫码登录并原子写入 0600 JSON；启动校验文件权限与 `bot_token` 非空。
- 配置：实现 `ILINK_SDK`（白名单 `lib-x/ilink@v0.2.0`）、`ILINK_CREDENTIAL_REF`；`ILINK_SESSION_FILE`/`ILINK_RECONNECT_BACKOFF_MS` 暂为保留配置（已校验未接线，原因见配置参考）。
- `serve` 在 `ILINK_SDK` 非空时启动适配器与 Bridge；适配器异常退出则以失败码退出进程。
- 测试：假 iLink 服务端覆盖消息转换、发送、会话失效、发送失败、群聊忽略、媒体映射、凭据权限，新增 12 个 Go 测试（合计 296）。
- 文档：通道契约、iLink 验证计划、配置参考、部署指南、开发者指南、README、路线图同步；**IL-01 至 IL-12 仍为 NOT TESTED**，真实通道能力未获验证。

### Docs — P0 验收证据对照（2026-11-29）

- 测试与验收计划增加「当前证据」列：区分自动化覆盖与需要真实环境的 NOT TESTED，并给出测试规模（284 Go / 58 插件契约）。
- README 与路线图 Phase 2 状态补充绑定码与解绑能力。

### Added — 一次性绑定码与解绑（2026-11-29）

- 迁移 `0004_binding_codes.sql`：`binding_codes` 表只存 `code_hash`（SHA-256），状态 pending/consumed/revoked/expired，记录消费产生的 principal；同一用户重新生成时旧码在同一事务内置为 revoked。
- `store` 新增 `CreateBindingCode`、`ConsumeBindingCode`（一码一用、过期落库、拒绝改绑其他用户）与 `RevokePrincipal`（幂等解绑）。
- 新增 `internal/bindingcode`：8 位无歧义字符码生成、`ABCD-EFGH` 展示规范化、SHA-256 哈希。
- 聊天命令：`绑定`（说明）、`绑定 <码>`（自助绑定，未绑定身份唯一可执行命令）、`解绑`（立即撤销访问）；绑定尝试按外部身份限流，失败记 `message.rejected` 审计。
- CLI：`bind code --user-id <ID> [--ttl 600]` 生成一次性绑定码（明文只输出一次，日志与审计只记录 ID 与过期时间）、`unbind --external-user-id <ID>`。
- 可观测性登记 `binding.code_created`（共 71 个事件）；文档同步数据库设计、开发者指南与命令表。
- 新增 15 个 Go 测试（合计 284）：绑定码生命周期/过期/一码一用/防改绑、聊天绑定与解绑、CLI 生成与撤销。

### Docs — 状态标签与实现清单校正（2026-11-29）

- API 参考、配置参考、文档索引去掉「未实现/设计基线」表述，改为「已实现（未在真实环境验收）」并指向实现状态章节。
- 开发者指南目录树与用途表更新：`channel`/`ai`/`tool`/`deploy` 已创建，移除重复与不存在的 `confirmation/` 项。
- 任务动作词表补齐 `post.update` 与三个评论动作。
- README 开发原则改为「先固定并验证通道契约」，Phase 4 状态更新为部署文件已就绪、外部验收未完成。
- 路线图 Phase 4 增加当前状态说明。

### Added — 部署、备份恢复与运维命令（2026-11-29）

- `deploy/Dockerfile`：多阶段构建（`golang:1.26-alpine` → `alpine:3.22`），`CGO_ENABLED=0`、非 root、只读根文件系统、内置 `HEALTHCHECK`（调用二进制 `healthcheck` 子命令，不依赖 curl）。
- `deploy/docker-compose.yml`：单机 Compose（数据卷、端口仅发布到环回、`cap_drop: ALL`、`no-new-privileges`、tmpfs `/tmp`）。
- `.dockerignore` 与 `.github/workflows/docker.yml`：镜像构建与 `version`/`healthcheck` 冒烟。
- CLI 新增 `backup --to <绝对路径>`：基于 SQLite `VACUUM INTO` 的在线一致性快照，目标必须不存在、权限自动收紧为 `0600`。
- CLI 新增 `healthcheck`：请求本机 `/healthz`，供容器健康检查使用。
- 文档：[部署指南](docs/deployment.md) 重写（拓扑、构建、密钥、启动、健康检查、备份恢复演练、升级回滚、反向代理、发布门槛）；配置参考新增第 9 节「实现状态」，明确 `ILINK_*`、`DEBUG_LOG_MESSAGE_BODY`、保留期类变量尚未实现。
- 可观测性登记 `db.backup_created`、`db.backup_failed`、`admin.healthcheck_ok`、`admin.healthcheck_failed`（共 70 个事件）。
- 新增 4 个 Go 测试（合计 269）：备份一致性/权限/非法目标、健康检查成功与失败。

### Added — 通道适配器接口与本地联调通道（2026-11-29）

- [relay/internal/channel](relay/internal/channel/)：统一事件信封（`schema_version` 主版本、必填字段、event_type 枚举、payload 上限、RFC3339 时间）与校验；出站 `Reply` 请求、三态结果（`sent`/`failed`/`unknown`）与通道域错误分类。
- `Sender`：可重试错误指数退避 + ±20% 抖动、遵守 `Retry-After`、单次等待超过 300 秒转最终失败；`unknown` 不自动重发；永久失败不重试。
- `Fake`（测试替身）与 `Stdio`（逐行 JSON 事件/回复）两个适配器；新增 CLI `wpbot-relay channel stdio`，与 `serve` 共用任务 Worker 与事件轮询。
- [relay/internal/relay/bridge.go](relay/internal/relay/bridge.go)：把 `message.text` 接入业务处理器，回复按分段交回适配器；会话事件更新暂停状态；被拒事件、凭据失效与最终发送失败写审计。
- 单账号约束：`channel_account_id` 非 `default` 的事件按 `CHANNEL_MESSAGE_INVALID` 拒收，避免串号。
- 文档同步：通道契约标记接口层实现状态，可观测性登记 8 个通道事件（共 66 个），开发者指南补 stdio 联调与当前仓库状态，README/路线图更新。
- 新增 25 个 Go 测试（合计 265）。

### Added — Relay 内容更新工具（2026-11-29）

- `wpclient` 新增 `UpdatePost`（`PATCH /posts/{id}`）：幂等键必填、`X-WPBot-Expected-Version` 乐观并发透传、指针字段区分“未提供”与“清空分类/标签”。
- AI 工具 `wp_update_post` 接通：先读目标文章再分流——`draft`/`pending` 就地 PATCH（R1，幂等键按入站消息派生），`publish`/`future`/`private` 生成 `post.update` 一次性确认并由任务队列执行，`trash` 状态提示先恢复。
- 执行器新增 `post.update` 动作（复用任务重试/恢复与审计链路）；确认摘要展示站点、文章当前状态与变更字段。
- 新增 12 个 Go 顶层测试（合计 240），覆盖 PATCH 客户端契约、按状态分流的确认/就地执行、任务执行与审计。
- 文档同步：AI 工具契约标记 11 个工具全部接通并写明实现分流，路线图/README/开发指南更新测试数量与阶段状态。

### Added — 插件 PATCH 与限流（2026-11-29）

- 插件 0.4.0：新增 `PATCH /posts/{id}`（`posts.update` 幂等作用域）：更新标题/正文/摘要/别名/分类法，`type` 与公开状态不可通过本端点变更（`409 WP_INVALID_STATUS_TRANSITION`）、`X-WPBot-Expected-Version` 乐观并发（`409 WP_VERSION_CONFLICT`）、他人编辑锁（`409 WP_POST_LOCKED`）、写入后回读校验。
- 插件新增按用户固定窗口限流（默认 60 请求/分钟，`wpbot_rate_limit` 调节、`wpbot_rate_limit_now` 测试时钟），超限返回 `429 WP_RATE_LIMITED`，携带 `Retry-After` 响应头与 `details.retry_after`；对 `wpbot/v1` 全部端点生效。
- 契约测试从 50 增至 58 个（PATCH 幂等/状态流转/版本冲突/锁/越权/上游失败 + 限流窗口与配额桶）。
- 文档同步：API 参考补充限流实现细节与 PATCH 状态语义，路线图与 README 更新插件端点与测试数量。

### Added — AI 编排层（2026-11-29）

- [relay/internal/ai](relay/internal/ai/)：OpenAI 兼容 Chat Completions 客户端（`temperature=0`、响应体积上限、429/5xx/鉴权/超时映射为 `AI_RATE_LIMITED`/`AI_PROVIDER_ERROR`/`AI_TIMEOUT`，错误信息不回显响应正文与 API Key）与可编程 `Fake` Provider。
- [relay/internal/tool](relay/internal/tool/)：11 个工具注册表（风险等级、确认要求、端点、动作词表）与 JSON Schema 子集校验（未知字段、注入字段 `site_id`/`principal_id`/凭据、类型、枚举、长度、数值范围、控制字符、整数数组、规范化 JSON 哈希）；`wp_update_post` 先登记为不可用，等待插件 PATCH 端点。
- [relay/internal/relay/assistant.go](relay/internal/relay/assistant.go)：单轮自然语言编排——固定命令优先（确认/取消不经过模型），严格 JSON 解析，读工具经 `wpclient` 执行并渲染确定性结果，写工具（发布/回收站/评论审核）只创建待确认记录，`wp_create_draft` 就地创建并派生幂等键。
- 审计新增 `tool.proposed` / `tool.executed` / `tool.denied` / `tool.failed` 与 `ai.request_failed`；日志使用已登记的 `ai.request_started`、`ai.tool_proposed`、`tool.validation_failed`。
- 配置新增 `AI_ENABLED`（默认 `false`）并接通 `AI_PROVIDER` / `AI_BASE_URL` / `AI_API_KEY` / `AI_MODEL` / `AI_TIMEOUT_MS` / `AI_MAX_OUTPUT_TOKENS`；`AI_ENABLED=true` 时缺必填项拒绝启动，非法 Base URL（非 HTTPS、内嵌凭据、带查询串）拒绝启动。
- `wpclient` 新增 `CreatePost`（POST /posts，创建草稿，幂等键必填）。
- 文档同步：AI 工具契约标记实现状态与落地细节，配置参考补 `AI_ENABLED` 与必填条件，路线图/README 更新阶段状态，新增 56 个 Go 测试（合计 228 个顶层测试）。

### Added — 评论审核与站点事件（2026-11-29）

- 插件 0.3.0：新增 `GET /comments`、`GET /comments/{id}`、`POST /comments/{id}/approve|spam|trash` 与 `GET /events`（派生 `comment.pending`、`post.updated`，`event_id` 稳定可重算）；契约测试 50 个。
- Relay 评论命令：`待审评论`、`评论 <ID>`（只读），`批准 <ID>`、`垃圾 <ID>`、`删除评论 <ID>`（写，经确认与任务执行）。
- Relay 执行器支持 `comment.approve` / `comment.spam` / `comment.trash` 动作。
- [relay/internal/relay/events.go](relay/internal/relay/events.go)：站点事件轮询器（按站点游标、`event_id` 去重落库、失败不推进游标、缺失 `next_since` 视为契约异常）。
- [relay/migrations/0003_site_events.sql](relay/migrations/0003_site_events.sql)：`site_event_cursors` 与 `site_events` 表。
- [relay/internal/store](relay/internal/store/)：事件与游标仓储、活动站点列表查询。
- `wpclient` 新增评论（列表/详情/审核）与事件轮询方法。
- 配置新增 `SITE_EVENTS_POLL_SECONDS`（默认 60s，10–3600）；`serve` 同时启动事件轮询器。
- CLI 新增 `events list`。
- 文档同步：API 参考补评论/事件细节与实现子集，数据库设计补两张事件表，可观测性登记 3 个新事件，开发指南补评论命令与事件排障。

### Added — 确认与写路径（2026-11-29）

- 插件新增 `POST /posts/{id}/publish` 与 `POST /posts/{id}/trash`：幂等、能力检查（文章/页面分别解析 `publish_posts`/`publish_pages`、`delete_post`/`delete_page`）、写后复核、`force_delete` 与 `EMPTY_TRASH_DAYS=0` 的硬删除防护；插件版本 0.2.0，契约测试 43 个。
- [relay/internal/confirm](relay/internal/confirm/)：确认码（crypto/rand 6 位）、参数摘要、一次性消费、过期与取消；消费与任务创建在同一事务内。
- [relay/internal/task](relay/internal/task/)：单进程 Worker、指数退避 + 抖动、遵守 Retry-After、执行超时进入 `needs_reconciliation`、启动时回收超时 running 任务、panic 隔离。
- [relay/internal/store](relay/internal/store/)：任务与确认仓储（`repo_tasks.go`、`repo_confirmations.go`），幂等键与唯一约束兜底。
- [relay/internal/relay](relay/internal/relay/)：`发布 <ID>` / `删除 <ID>` 提案确认、`确认 <码>` / `取消 <码>`、任务执行器（发布/回收站）；写命令只经确认创建任务。
- [relay/migrations/0002_confirmation_payload.sql](relay/migrations/0002_confirmation_payload.sql)：确认记录增加 `payload_json`（执行所需最小参数，不含凭据与正文）。
- CLI：`task list` / `task show`；`serve` 同时启动任务 Worker。
- `wpclient` 新增 `PublishPost`/`TrashPost`（写请求复用错误信封、体量上限与幂等头）。
- 文档同步：API 参考补发布/删除端点细节，确认流程与数据库设计补 `payload_json`，队列文档补动作词表，可观测性登记 9 个新事件。

### Added — Relay 业务层（2026-11-29）

- [relay/internal/store](relay/internal/store/)：仓储层（用户、通道账号与绑定、站点与成员、入站去重、审计），幂等与唯一约束由数据库保证。
- [relay/internal/secret](relay/internal/secret/)：AES-256-GCM 凭据封装（`v1:` 前缀、随机 nonce、密钥只从环境变量或 Secret 文件加载）。
- [relay/internal/wpclient](relay/internal/wpclient/)：`wpbot/v1` 客户端，含 SSRF 校验与安全拨号（防 DNS rebinding）、HTTPS/证书/超时处理、插件错误信封映射、响应体上限。
- [relay/internal/relay](relay/internal/relay/)：消息处理闭环——去重（`channel_account_id + external_message_id`）、身份与站点解析、固定命令（帮助/站点/草稿/文章/能力）、确定性中文回复与分段、限流、安全拒绝审计；写操作命令明确拒绝（Phase 3 再开放）。
- [relay/internal/httpapi](relay/internal/httpapi/)：`POST /dev/message` 本地联调端点，仅 `APP_ENV=dev` 且监听环回时注册；请求体 64 KiB、字段长度与未知字段校验。
- [relay/cmd/wpbot-relay](relay/cmd/wpbot-relay/)：新增 `user add`、`site add`、`site list`、`bind` 子命令（Application Password 从文件/stdin 读取并加密入库），`serve` 启动时强制校验密钥。
- 配置新增 `ENCRYPTION_KEY`/`ENCRYPTION_KEY_FILE`、`WP_HTTP_TIMEOUT_MS`、`WP_MAX_BODY_BYTES`、`WP_PER_PAGE_MAX`、`SSRF_ALLOW_PRIVATE_NETWORKS`、`DEDUP_RETENTION_HOURS`、`RATE_LIMIT_PER_MINUTE`，启动即校验。
- 文档同步：`docs/development.md` 补联调命令与排障项，`docs/observability.md` 登记 13 个新事件与 dev 端点边界。

### Added — 开发启动（2026-11-29）

- [relay/](relay/)：Go Relay 骨架。模块 `github.com/liseezn/wp-bot-assistant/relay`，纯 Go SQLite 驱动 `modernc.org/sqlite`，自研只向前迁移器（checksum 防漂移），`log/slog` 结构化日志，CLI 提供 `serve`、`migrate status`、`migrate up`、`version`，HTTP 提供 `/healthz`、`/readyz`、`/metrics` 与 request id 透传；34 个 Go 测试（含 config/store/migrate/httpapi）通过。
- [relay/migrations/0001_init.sql](relay/migrations/0001_init.sql)：迁移权威版本；[docs/sql/0001_init.sql](docs/sql/0001_init.sql) 降为文档镜像，由检查脚本做语句级比对。
- [wp-plugin/wpbot-assistant/](wp-plugin/wpbot-assistant/)：Phase 1 WordPress 插件骨架，实现 `health`、`site`、`capabilities`、`posts` 查询与草稿创建；统一 `WP_*` 错误信封、`X-Request-Id`、`Idempotency-Key` 重放/冲突、请求体上限与未知字段拒绝；自带 WP 函数桩与契约测试（不依赖 PHPUnit/composer）。
- [docs/ilink-verification-plan.md](docs/ilink-verification-plan.md)：Phase 0 操作方案（候选评估矩阵、时间盒、探针设计、证据规范、判定规则与替代路径）。
- [docs/ilink-report-template.md](docs/ilink-report-template.md)：iLink 验证报告模板（IL-01…IL-12 结论汇总、逐项记录、许可证审查与签字）。
- [docs/adr/0007-engineering-baseline.md](docs/adr/0007-engineering-baseline.md)：工程基线（模块、驱动、迁移、日志、CLI、插件形态、测试与 CI）。
- [docs/adr/0008-license-proposal.md](docs/adr/0008-license-proposal.md)：许可证提议（GPL-2.0-or-later，**待 Owner 确认**，未生效，故未添加 `LICENSE`）。
- [.github/workflows/go.yml](.github/workflows/go.yml)、[.github/workflows/php.yml](.github/workflows/php.yml)：Go 与 PHP CI（gofmt/vet/build/test；`php -l` + 契约测试，PHP 8.1/8.3 矩阵）。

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

- 本次只交付骨架与文档：Phase 1 插件与 Phase 2 Relay 均**未在真实环境验收**，不宣称任何 P0 功能可用。
- 任何能力声明仍以 iLink 验证报告与 T-xxx 验收证据为准。
- 许可证尚未确定，插件与文档不得对外声明 GPL/MIT 等许可。

## 0.0.3 — 2026-11-30

### Fixed — iLink 二维码无法显示

- 原因：iLink SDK 的 `qrcode_img_content` 是微信网页地址（`text/html`），不是图片；管理台/向导把它当 `<img src>`，浏览器加载成空白。
- 修复：Relay 用 `github.com/skip2/go-qrcode` 根据原始 `qrcode` 在本地渲染 PNG：
  - `GET /admin/api/ilink/qr/{id}`（需登录）；
  - `GET /setup/api/ilink/qr/{id}`（需 `X-Setup-Token`，前端 fetch+blob）。
- 页面同时保留“在微信页面打开”兜底链接；CSP `img-src` 允许 `self`。
- 新增二维码 PNG 断言（PNG 魔数、401 未授权）；版本 0.0.3。




## 0.0.2 — 2026-11-29

预发布版本，新增 WordPress 配对（方案 A）与管理台 iLink 二维码，并附带插件 ZIP。

**新增**

- Relay `POST /pair`：一次性配对码（SHA-256、10 分钟、单次使用、按 IP 限流）→ 真实 `/health`/`/site` 校验 → 站点与成员入库 → 凭据 AES-256-GCM 加密；管理台「WordPress 配对」生成 `wpbot1:<base64url>` 字符串。
- 插件 0.5.0：「设置 → WP Bot Assistant → 连接 Relay」粘贴字符串后自动创建专用 Application Password 并回调 Relay；失败自动撤销密码；支持解除本机连接。
- 管理台 iLink 二维码：`/admin` 获取二维码/轮询/凭据状态，与安装向导共用登录实现。
- 插件 ZIP：`plugin-zip` 工作流在 tag 发布时构建并附加 `wpbot-assistant-<version>.zip`。
- 审计新增 `pairing.code_created` / `pairing.completed` / `pairing.failed`；Go 325 测试、插件 60 契约测试。

**未验证 / 未包含**

- 真实 WordPress 站点配对、真实 iLink 账号、真实模型联调、生产环境演练仍未执行。
- 许可证待 Owner 决策，本版本按「保留所有权利」预发布。

## 1.0.0 — 2026-11-27

### Added

- 建立 WP Bot Assistant V1.0 产品与工程文档基线。
- 明确微信通道、Go Relay、WordPress 插件和 AI 工具层的职责边界。
- 定义身份绑定、权限、服务端确认、幂等、任务恢复和审计原则。
- 将 iLink SDK 与通道能力列为前置验证事项。

### Notes

- 本版本是文档与开发基线，不代表软件功能已经完成或发布。
