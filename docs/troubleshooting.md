# 故障排查手册

**版本：1.0.0｜文档修订：2026-12-06｜状态：已实现（Relay 0.0.47 / 插件 0.8.6）**

按「现象 → 常见原因 → 处理」组织。日志入口：管理台 **日志与诊断**，或 `docker compose logs -f relay`；任务入口：微信发 `任务 [ID]` 或管理台 **任务队列**。

## 1. WordPress 接口返回 500（`internal_server_error`）

**现象**：微信操作失败；日志出现 `wp.request_failed error_code=internal_server_error`；所有 WP 接口（`/site`、`/posts`、`/events`、配对）都失败。

**处理**

1. 看 WordPress `wp-content/debug.log` 最后一条 `PHP Fatal error`，按插件/主题定位；
2. 临时停用可疑插件（先停用其他插件，再停用 wpbot）验证是不是 WP 侧致命错误；
3. 若是本插件：确认版本 ≥ 0.8.6（启动阶段不再注册任何新增全局过滤器），必要时重装插件 zip；
4. 站点已不可用且要重新接入：管理台 **站点 → 删除 → 强制删除并清理**，再走一次配对。

## 1.1 站点/后台 500：钩子回调不存在（PHP Fatal）

**现象**：激活插件后前台首页、归档页、后台文章列表 500；`debug.log` 出现 `Uncaught TypeError: call_user_func_array(): Argument #1 ($callback) must be a valid callback, class WPBot\Assistant\Plugin does not have a method "xxx"`。

**原因**：插件向 WordPress 钩子注册了不存在的方法。

**处理**

1. 升级到插件 **≥ 0.8.9**（补回 `filter_attribution_date` / `allow_extra_upload_mimes`，并把静态钩子集中到 `Plugin::static_hooks()` 由契约测试逐个校验）；
2. 若曾在旧版本下编辑过文章，内容不受影响，重新保存即可。

## 2. 站点事件轮询一直失败（`site.events_poll_failed`）

**现象**：日志每 30 分钟一条 `site.events_poll_failed`，带 `error_code` 与 `error`。

**处理**

1. 先确认 `/events` 是否可用：发「事件」看是否返回；
2. `error_code=internal_server_error` → 按第 1 节处理 WP 致命错误；
3. `WP_NOT_SUPPORTED` / 404 → 插件版本过旧或路径前缀不一致（管理台重配 `route_secret`）；
4. 轮询失败不影响收发消息与发布，只影响「待审评论/文章变更」主动通知；
5. 连续失败会自动退避（1→2→4…分钟，上限 30 分钟），恢复后立即回到正常间隔。

## 3. 删除站点被拒绝（`SITE_IN_USE`）

**现象**：管理台删除站点失败，提示「该站点仍有任务或确认记录」。

**处理**：用「**强制删除并清理**」（`DELETE /admin/api/sites/{id}?force=1`），会清掉该站点的任务（含已完成）、确认记录与事件，然后可重新配对。仅适用于站点已失效、准备重新接入的场景。

## 4. 微信提示「没有关联站点」（`PERM_SITE_SCOPE_DENIED`）

**原因**：当前微信身份不在 `site_memberships` 里（站点重建、误删授权等）。

**处理**（无需重启）：

```bash
docker compose exec relay /app/wpbot-relay site members --site-id 1
docker compose exec relay /app/wpbot-relay site grant --site-id 1 --user-id 1 --role owner
```

## 5. 确认码相关报错

| 错误码 | 含义 | 处理 |
|---|---|---|
| `CONFIRM_NOT_FOUND` | 没有待确认操作 | 重新发起操作；确认码一次性，任务执行后即失效 |
| `CONFIRM_CODE_INVALID` | 确认码不对 | 核对 6 位码；有多个待确认时需带码 |
| `CONFIRM_EXPIRED` | 超过 TTL（默认 5 分钟） | 重新发起 |
| `CONFIRM_ALREADY_CONSUMED` | 已执行过 | 不要重复确认 |
| `CONFIRM_PAYLOAD_MISMATCH` | 参数变了 | 重新发起 |

高频操作可在管理台 **用户** 页开启「自动确认」，此后该类操作直接提交（见 [确认流程](confirmation-flow.md)）。

## 6. AI 回复异常

| 现象 | 原因 | 处理 |
|---|---|---|
| 回复里出现 `<||DSML|| ...>` 之类标记 | 模型原生的工具调用格式 | 0.0.42 起已解析并剥离；升级 Relay |
| `AI_TOOL_CALL_INVALID: arguments must be a JSON object` | 模型把参数输出成字符串 | 0.0.47 起自动解包；升级 Relay |
| 回复像「说明书」或复述输入 | 模型拿到手册后整段复述 | 0.0.47 起提示只回答要点；仍出现可发「新对话」重开上下文 |
| `AI_DISABLED` | 未启用 AI 或未配 Provider | 管理台 **运行配置** 填模型并启用 |
| `AI_INVALID_OUTPUT` | 模型输出既非 JSON 也无法当文本 | 重试；持续出现换模型 |
| 自然语言总被当成命令执行失败 | 固定命令优先匹配 | 用「帮助」看两字命令；或用更完整的自然语言 |

## 7. 微信语音/图片/文件没有反应

**现象**：发语音或图片后无回复，日志只有 `media message received`。

**处理**

1. 确认插件 ≥ 0.8.4（语音/文件上传媒体库）且站点凭据有效；
2. 看日志 `media.download_failed`：CDN 下载失败（网络/DNS）时重发；
3. 语音直接上传不转文字；如需文字，请发文字消息；
4. 单文件上限：图片 10 MiB、其它 32 MiB；
5. 文件消息若返回「暂不支持」，说明该类型不在白名单（图片/音频/视频/PDF/ZIP/文本）。

## 7.1 语音上传后无法播放 / 链接被截断

- **语音播放不了**：微信语音多为 SILK/AMR，浏览器不支持。配置 `AUDIO_CONVERT_CMD`（见[配置参考](config-reference.md)）把音频转 MP3 再上传；未配置时回复会注明「原始格式，网页可能无法直接播放」。
- **链接被截断**：Relay 分段时会在 URL 边界处换段，不再从链接中间切开；若仍出现，请把该条回复发出来。

## 7.2 `rest_no_route`（404）

插件重装后随机路径前缀会变化，Relay 仍用旧前缀 → 404。处理：管理台重新配对站点（配对码），或把插件设置页的 `route_secret` 更新到 Relay。

## 8. 管理台白屏或功能缺失

| 现象 | 原因 | 处理 |
|---|---|---|
| 登录后白屏 | 旧前端渲染崩溃 | 升级 Relay（0.0.38 起有 ErrorBoundary，出错显示错误而非白屏） |
| 看不到「自动确认」开关 | 浏览器缓存旧 JS | 静态资源已 `no-cache`；强制刷新一次 |
| 页面提示渲染出错 | 前端异常 | 把页面上的错误文本发出来，或看浏览器控制台 |

## 9. 发布任务失败

| 错误码 | 含义 | 处理 |
|---|---|---|
| `WP_NOT_SUPPORTED` | 文章类型不可见/不可写 | 插件 ≥ 0.8.1；确认类型 `show_in_rest` 或 `public` |
| `WP_UPSTREAM_ERROR` | WP 钩子抛异常（带 `exception`） | 看日志 `error` 字段；多为主题钩子对空标题/CPT 处理不当 |
| `WP_INVALID_STATUS_TRANSITION` | 目标状态非法 | 先看文章当前状态 |
| `CONFIRM_*` | 见第 5 节 | — |
| `TASK_NOT_FOUND` | 任务 ID 不存在 | 发「任务」看最近任务 |

## 9.1 任务显示「待人工核对」（needs_reconciliation）

这不等于失败：外部操作可能已生效，也可能没有。处理：

1. 管理台 **任务队列** → 对应任务点「**核对**」（不会重新执行）；
2. 结果是「已确认完成」→ 任务转成功；「确认未执行」→ 任务转失败，此时才可重试；「仍无法判断」→ 保持待核对，按任务动作人工去 WordPress 确认；
3. 禁止对这类任务点「重试」，避免重复创建文章。

## 10. 引用回复没有生效

**现象**：长按引用后回复，AI 没用到引用内容。

**排查**

1. 日志 `ai request started` 的 `quote_length` 是否 >0；
2. `quote_length=0` 表示通道没有下发 `ref_msg`；此时 Relay 会尝试解析正文里的引用标记（`[引用：…]`、`[引用]…[/引用]`、`> 引用：…`、`[Replying to: …]`）；
3. 若两者都没有，说明上游适配器把 `ref_msg` 丢了：`inbound_messages.payload` 里的 `item_types` 可确认上游下发了哪些 item；需要在渠道适配器侧把 `ref_msg.partialText` 拼进正文或放进 `quote` 字段；
4. 平台只给引用摘要（`partialText`），拿不到完整原文是上游约束；引用内容仅用于 AI 上下文，固定命令仍只解析正文。

## 11. 备份与恢复

```bash
# 备份
docker compose exec relay /app/wpbot-relay backup --to /backup/wpbot-$(date +%F).db
# 恢复：停服务 → 替换 wpbot.db → 启动（详见部署指南）
```

恢复前确认文件完整（SQLite 可用 `PRAGMA integrity_check`），并在测试环境演练。

## 引用回复处理

1. 适配器会把 iLink 的 `ref_msg` 转成 `quote` 字段；只有引用没有正文时按引用内容当正文处理（`from_ref`）。
2. 若上游把引用拼进正文，支持这些格式：
   - `[引用：片段] 正文`
   - `> 引用：片段` 换行 `正文`
   - `「片段」` 换行 `正文`
   - `片段` 换行 `——` 换行 `正文`
3. 兜底（按顺序）：
   - 原始报文里 `refer*`/`quote*`/`ref_msg`/卡片 XML `<refermsg><title>` 的文本（`quote_source=raw`）；
   - 入站 `ref_msg` 只有被引用消息 ID 时，用本地最近正文缓存反查（`quote_source=id`，缓存 256 条、进程内）；
   - 引用的是机器人自己的消息（上游不回传出站 ID）：默认**不兜底**（避免注入错误引用）；确需时设 `QUOTE_LAST_REPLY_FALLBACK=true`，按该用户 10 分钟内最近一条回复兜底（`quote_source=last_reply`）；
   - 消息 ID 超过 2^53 时按字符串/整数解析（早期 float64 会抹掉末位，导致原始报文按 ID 查不到 ref 结构 → `ref_raw` 为空）；
   - 上述缓存已持久化到 `message_texts`（迁移 0014），重启后仍可反查；日志 `channel.quote_resolved` 表示命中、`channel.quote_missing` 带 `ref_message_id` 与 `ref_raw`（原始 ref 结构，截断 800）表示没命中。
   - 解析 ID 时保留字符串形式，避免超过 2^53 的大整数精度丢失。
4. **一键诊断**：管理台「日志与诊断」页点 **「引用诊断」**（或直接访问 `GET /admin/api/diagnostics/quote`）可下载 JSON，内含版本、schema 与最近 20 条入站消息的 `ref_raw`/`has_ref`/`ref_message_id`，不用再翻滚动日志。
5. 排查：日志 `channel.quote_missing`（`item_types` / `msg_keys` / `has_ref`）说明原始报文里也没有引用字段；`channel.message_unsupported` 说明整条消息类型无法识别。把这两行发给我即可定位。
