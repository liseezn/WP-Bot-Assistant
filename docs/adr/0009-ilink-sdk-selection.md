# ADR-0009 iLink SDK 选型（lib-x/ilink）

**状态：已接受｜日期：2026-11-29｜决策者：项目 Owner（已确认复用上游适配代码）**

## 背景

- V1.0 需要真实的微信 iLink 通道。`docs/ilink-validation.md` 要求先完成 Phase 0 验证，再宣称通道能力。
- 项目此前规划「复用上游项目的 iLink 适配代码」，但仓库内未登记具体上游。Owner 确认按候选对比后选择更合适者接入。
- 本仓库 Go 侧是零第三方运行时依赖（仅 `modernc.org/sqlite` 纯 Go 驱动）与 `CGO_ENABLED=0` 静态构建；新增依赖必须满足：许可证清晰、无 CGO、依赖树小、可固定版本、可测试（可注入 HTTP 端点）。
- 仓库许可证尚未定案（[ADR-0008](0008-license-proposal.md) 提议 GPL-2.0-or-later，尚未生效）。

## 候选对比（2026-11-29 核查）

| 维度 | [lib-x/ilink](https://github.com/lib-x/ilink) | [the-yex/wechat-ilink-sdk](https://github.com/the-yex/wechat-ilink-sdk) |
|---|---|---|
| 许可证 | MIT（`LICENSE`，Copyright (c) 2026 lib-x） | Apache-2.0（仓库 LICENSE；README 徽章写 MIT，存在不一致） |
| Go 版本 | 1.22 | 1.25 |
| 运行时依赖 | **无**（`go.mod` 仅 module + go 指令） | 根模块引入 `testify`、`go-qrcode`；示例使用 `mattn/go-sqlite3`（CGO） |
| 可固定版本 | `v0.2.0`，tag → commit `434c084c` | 无 tag，只能固定伪版本 `v0.0.0-20260327…` |
| 最近提交 | 2026-05-09（与 v0.2.0 同日） | 2026-03-27 |
| 仓库规模 | 16 个文件，约 39 KiB | 78 个文件，约 28 MiB（含示例与资源） |
| API 形态 | 单包：`StartLogin`/`Wait`、`NewClient`、`ListenAndServe`、`Send`/`Reply`、媒体上传；`WithBaseURL`/`WithHTTPClient` 可注入 | 多包：`ilink`、`login`、`media`、`event`、plugins，功能更多（自动重登录、事件、SQLite token store） |
| 协议对齐 | `@tencent-weixin/openclaw-weixin@2.1.3`；`channelVersion=2.0.0` | 自带 `docs/protocol.md`，协议实现更完整 |
| 社区信号 | 2 stars / 0 forks | 20 stars / 1 fork |
| 适配我们契约的成本 | 低：事件转换 + 发送封装各约百行 | 中：包结构多、需绕开 CGO 依赖与无 tag 版本 |

## 决策

采用 **`github.com/lib-x/ilink v0.2.0`**（commit `434c084c1e0e1c0c0e0704143aa2aff5a3e6dfa9`）作为真实 iLink 适配器的上游实现，并在 `relay/go.mod` 固定版本、`go.sum` 锁定校验和。

理由：

1. **许可证与依赖最干净**：MIT、零运行时依赖、无 CGO，不影响 `CGO_ENABLED=0` 镜像构建，也不与 ADR-0008 的任一方向冲突。
2. **可测试**：`WithBaseURL` 与 `WithHTTPClient` 让适配器可以用 httptest 假站点做确定性测试，不必真实扫码登录。
3. **API 面小且贴合契约**：`Message.MessageID/From/ContextToken/Items` 可直接映射 `channel.Envelope`；`Send` 接受 `ContextToken`，与 `Reply.ConversationRef` 对应。
4. **可固定**：有 tag 与发布记录，供应链风险低于无版本的伪版本依赖。

不采用 `the-yex/wechat-ilink-sdk` 的原因：无 tag 发布、根模块引入 CGO 的 sqlite3（示例）与未使用依赖、许可证声明不一致、仓库体积大且 API 面多；其协议文档可作为交叉参考，但不引入代码。

## 后果

- `ILINK_SDK` 白名单新增 `lib-x/ilink@v0.2.0`（[配置参考](../config-reference.md) 3.4）；未登记值拒绝启动。
- 凭据以 0600 JSON 文件注入（`bot_token` + 可选 `baseurl`），由 `wpbot-relay channel login` 扫码生成；隧道与镜像不烘焙凭据。
- 适配器只做协议转换：群聊消息（V1.0 未验证）忽略并记 `message.rejected`；媒体只传引用不内联；会话失效（errcode=-14）转 `session.credential_expired` 事件。
- 上游无游标持久化能力：重启后的消息补偿语义待 IL-05 验证；在验证前不得宣称「重启不丢消息」。
- 上游对轮询错误使用固定 2 秒退避，`ILINK_RECONNECT_BACKOFF_MS` 暂为保留配置（已校验但未接线），需在适配器自研轮询或上游提供配置后才生效。
- 许可证合规：分发本仓库时随附 `THIRD_PARTY_NOTICES.md` 中的 MIT 声明；若最终采用 GPL-2.0-or-later，MIT 代码可按 GPL 兼容方式分发。
- 本 ADR **不构成** Phase 0 验证结论：IL-01 至 IL-12 仍为 NOT TESTED，真实通道能力未获验证。
