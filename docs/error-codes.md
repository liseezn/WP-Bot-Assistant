# 错误码目录

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线（未实现）**

本文定义 Relay、Channel Adapter、WordPress 插件和 AI 编排层共用的稳定错误码。错误码是契约：一旦对外使用，只能新增，不能改名或改变语义；废弃走标记流程（见第 9 节）。

代码落地前，本目录是唯一权威清单；[API 参考](api-reference.md)、[AI 工具契约](ai-tools.md)、[通道契约](channel-contract.md) 中出现的错误码必须能在本文查到。

## 1. 约定

### 1.1 命名格式

```
<DOMAIN>_<REASON>
```

- 全大写，下划线分隔，ASCII。
- `DOMAIN` 取固定枚举（表 1），不得随意新增；`REASON` 用英文名词/动词短语，描述“为什么失败”，不描述“怎么修”。
- 不把变量拼进错误码（不出现 `SITE_<ID>_UNREACHABLE` 这类动态码）；动态内容放 `details`。
- 不复用已废弃的错误码。

### 1.2 响应信封

所有服务边界（Relay 对外、插件 REST）返回同构错误对象：

```json
{
  "code": "PERM_WP_CAPABILITY_DENIED",
  "message": "当前 WordPress 用户缺少 edit_post 能力",
  "request_id": "req_0f3a9c1d2e4b678901234567890abcde",
  "retryable": false,
  "details": {
    "site_id": 12,
    "capability": "edit_post"
  }
}
```

| 字段 | 必填 | 说明 |
|---|---|---|
| code | 是 | 本文定义的稳定错误码 |
| message | 是 | 面向开发者的简述，中文，不含凭据与正文 |
| request_id | 是 | 全链路追踪 ID（`req_` + 32 位小写十六进制），日志与审计可检索 |
| retryable | 是 | 是否允许自动重试；客户端不得自行推断 |
| details | 否 | 结构化补充信息，按错误码定义白名单字段 |

微信侧给用户的是一段更友好的中文提示（见 1.3），不直接透出内部 `code`；排查时以 `request_id` 关联日志。

### 1.3 用户可见文案原则

- 说明“发生了什么”和“下一步做什么”，不解释内部实现。
- 不包含站点凭据、完整 URL、堆栈、模型提示词。
- 可自动重试的失败不要求用户操作；不可重试的失败给出明确动作（重新授权、换站点、检查权限、联系管理员）。
- 同一错误连续出现 3 次时，提示升级为“请检查配置或联系管理员”，避免用户重复尝试。

### 1.4 分层与透传

| 层 | 产出 | 是否透传给用户 |
|---|---|---|
| Channel Adapter | `CHANNEL_*` | 否，转成中文状态提示 |
| Relay 业务/权限 | `AUTH_*`、`PERM_*`、`CONFIRM_*`、`TASK_*`、`INPUT_*`、`RATE_*` | 部分，转成提示 |
| Relay → 插件 | `SITE_*`（连接层）、插件返回的 `WP_*`（业务层） | 否，转成提示 |
| AI 编排 | `AI_*` | 否 |

Relay 对上层只暴露一个主错误码；底层原因放在 `details.cause`：

```json
{
  "code": "SITE_CREDENTIALS_INVALID",
  "message": "站点认证失败，Application Password 可能已失效",
  "request_id": "req_...",
  "retryable": false,
  "details": { "site_id": 12, "cause": "WP_AUTH_FAILED" }
}
```

## 2. 域与 HTTP 状态映射

| 域 | 含义 | 典型 HTTP | 是否可重试默认值 |
|---|---|---|---|
| `CHANNEL_` | 微信通道连接与收发 | 502/503/429 | 视错误而定 |
| `AUTH_` | 身份、绑定、会话 | 401/403/410 | 否 |
| `PERM_` | 授权与站点作用域 | 403/409 | 否 |
| `CONFIRM_` | 确认状态机 | 404/409/410 | 否 |
| `TASK_` | 任务生命周期 | 404/409/500/504 | 部分 |
| `DEDUP_` | 去重与重放 | 200/409 | 否 |
| `SITE_` | 站点连接层 | 404/403/429/502/426 | 部分 |
| `WP_` | 插件业务层 | 400/401/403/404/409/413/429/501/502 | 部分 |
| `AI_` | 模型编排 | 429/502/503/504/413 | 部分 |
| `INPUT_` | 入口校验 | 400/413 | 否 |
| `RATE_` | 全局限流 | 429 | 是 |
| `INTERNAL_` | 内部故障 | 500/503 | 部分 |
| `CFG_` | 启动期配置校验（仅日志与退出） | 不返回 | 否 |

## 3. 通道域 `CHANNEL_`

| 错误码 | HTTP | 可重试 | 含义 | 用户提示示例 | 处置 |
|---|---|---|---|---|---|
| `CHANNEL_NOT_CONNECTED` | 503 | 是 | 通道当前未建立连接 | 微信通道暂时不可用，正在重连 | 退避重试；连续失败告警 |
| `CHANNEL_CREDENTIAL_EXPIRED` | 503 | 否 | 登录凭据失效，需要重新授权 | 微信登录已失效，请重新扫码授权 | 通知管理员；暂停任务消费 |
| `CHANNEL_RATE_LIMITED` | 429 | 是 | 通道侧限流 | 操作过于频繁，请稍后再试 | 遵守 Retry-After；记录窗口 |
| `CHANNEL_SEND_FAILED` | 502 | 是 | 出站消息发送失败 | 消息发送失败，稍后重试 | 指数退避；最终失败通知管理员 |
| `CHANNEL_UNSUPPORTED_MESSAGE` | 415 | 否 | 消息类型未经 IL 验证 | 暂不支持该消息类型 | 记录样本；能力矩阵仍标待验证 |
| `CHANNEL_MESSAGE_INVALID` | 400 | 否 | 事件缺必填字段或字段非法 | 无法处理该消息 | 记 `message.rejected`；不猜测补全 |
| `CHANNEL_QUOTA_EXHAUSTED` | 429 | 否 | 会话窗口出站配额耗尽（ret=-2 prepare failed） | 发送配额用尽，请再发一条消息后重试 | 立即弃投，不重试；等待下一条入站消息重置窗口 |
| `CHANNEL_NOT_DELIVERED` | 502 | 否 | 上游 ack（ret=0）但无 message_id | 消息未被送达，请重新扫码或换账号 | 不重试；记录 ret/errmsg |
| `CHANNEL_INVALID_ARGUMENTS` | 400 | 否 | 请求参数非法（ret=-2 invalid arguments） | 发送参数异常 | 不重试；核对协议字段 |

## 4. 身份域 `AUTH_`

| 错误码 | HTTP | 可重试 | 含义 | 用户提示示例 |
|---|---|---|---|---|
| `AUTH_PRINCIPAL_UNBOUND` | 403 | 否 | 该微信身份未绑定 | 你的微信尚未绑定站点管理员账号 |
| `AUTH_PRINCIPAL_REVOKED` | 403 | 否 | 绑定已撤销 | 你的访问权限已被撤销 |
| `AUTH_SESSION_NOT_FOUND` | 404 | 否 | 会话不存在或已关闭 | 会话已失效，请重新发起 |
| `AUTH_BINDING_CODE_INVALID` | 400 | 否 | 一次性绑定码无效 | 绑定码不正确 |
| `AUTH_BINDING_CODE_EXPIRED` | 410 | 否 | 绑定码过期 | 绑定码已过期，请重新生成 |
| `AUTH_BINDING_CODE_CONSUMED` | 409 | 否 | 绑定码已被使用 | 绑定码已被使用，请重新生成 |
| `AUTH_CHANNEL_ACCOUNT_INVALID` | 401 | 否 | 通道账号不存在或状态异常 | 通道账号异常，请联系管理员 |

## 5. 权限域 `PERM_`

| 错误码 | HTTP | 可重试 | 含义 | 用户提示示例 |
|---|---|---|---|---|
| `PERM_ROLE_DENIED` | 403 | 否 | Relay 角色不允许该工具 | 你的角色没有该操作权限 |
| `PERM_SITE_SCOPE_DENIED` | 403 | 否 | 用户不属于目标站点 | 你没有该站点的访问权限 |
| `PERM_WP_CAPABILITY_DENIED` | 403 | 否 | WordPress 用户 capability 不足 | 站点账号缺少执行该操作的权限 |
| `PERM_OBJECT_SCOPE_DENIED` | 403 | 否 | 目标对象不属于该站点 | 目标内容不属于当前站点 |
| `PERM_TOOL_NOT_ALLOWED` | 403 | 否 | 工具不在白名单或模型越权提议 | 不支持该操作 |
| `PERM_CONFIRMATION_REQUIRED` | 409 | 否 | 高风险动作缺少有效确认 | 该操作需要你先确认 |

## 6. 确认域 `CONFIRM_`

| 错误码 | HTTP | 可重试 | 含义 | 用户提示示例 |
|---|---|---|---|---|
| `CONFIRM_NOT_FOUND` | 404 | 否 | 确认记录不存在 | 未找到待确认的操作 |
| `CONFIRM_EXPIRED` | 410 | 否 | 确认已过期 | 确认已过期，请重新发起 |
| `CONFIRM_ALREADY_CONSUMED` | 409 | 否 | 确认已消费 | 该操作已执行过 |
| `CONFIRM_PAYLOAD_MISMATCH` | 409 | 否 | 参数与原确认不一致 | 操作内容已变化，请重新确认 |
| `CONFIRM_INVALIDATED` | 409 | 否 | 因解绑、凭据失效或对象变化失效 | 该确认已失效，请重新发起 |
| `CONFIRM_CODE_INVALID` | 400 | 否 | 确认码错误 | 确认码不正确 |
| `CONFIRM_AMBIGUOUS_REPLY` | 409 | 否 | 会话中存在多个待确认事项 | 当前有多个待确认操作，请指明是哪一个 |

## 7. 任务域 `TASK_` 与去重域 `DEDUP_`

| 错误码 | HTTP | 可重试 | 含义 | 用户提示示例 |
|---|---|---|---|---|
| `TASK_NOT_FOUND` | 404 | 否 | 任务不存在 | 未找到该任务 |
| `SITE_IN_USE` | 409 | 否 | 站点仍有任务或确认记录（仅管理台删除） | 站点仍有任务或确认记录，请使用「强制删除并清理」 |
| `TASK_CONFLICT` | 409 | 否 | 幂等键相同但参数不同 | 检测到冲突的重复请求 |
| `TASK_TIMEOUT` | 504 | 是 | 执行超时，远端结果未知 | 操作超时，正在核对结果 |
| `TASK_RETRY_EXHAUSTED` | 502 | 否 | 达到最大重试次数 | 多次尝试失败，请稍后人工核查 |
| `TASK_NEEDS_RECONCILIATION` | 409 | 否 | 远端结果不确定，需人工核对 | 操作结果待核对，请勿重复执行 |
| `TASK_CANCELLED` | 409 | 否 | 任务被取消 | 任务已取消 |
| `TASK_FAILED` | 500 | 否 | 永久失败 | 操作失败，请稍后重试或联系管理员 |
| `DEDUP_MESSAGE_REPLAYED` | 200 | 否 | 重复消息，返回原结果（非错误） | 不重复提示 |

`DEDUP_MESSAGE_REPLAYED` 与 `WP_IDEMPOTENCY_REPLAYED` 属于“成功但重放”的语义：Relay 的内部结果信封带 `replayed: true` 与原结果；插件对外只增加响应头 `Idempotent-Replayed: true`，资源对象本身不新增字段（避免破坏 schema）。调用方不得把重放当失败处理，也不得据此重复执行写操作。

## 8. 站点域 `SITE_` 与插件域 `WP_`

### 8.1 站点连接层

| 错误码 | HTTP | 可重试 | 含义 | 用户提示示例 |
|---|---|---|---|---|
| `SITE_NOT_FOUND` | 404 | 否 | 站点未注册 | 未找到站点 |
| `SITE_DISABLED` | 403 | 否 | 站点已停用 | 该站点已停用 |
| `SITE_UNREACHABLE` | 502 | 是 | DNS/连接失败或超时 | 站点暂时无法连接 |
| `SITE_TLS_INVALID` | 502 | 否 | 证书校验失败 | 站点 HTTPS 证书无效 |
| `SITE_SSRF_BLOCKED` | 403 | 否 | 目标地址命中 SSRF 黑名单 | 该地址不允许访问 |
| `SITE_CREDENTIALS_INVALID` | 401 | 否 | Application Password 失效 | 站点认证失败，请重新授权 |
| `SITE_API_VERSION_UNSUPPORTED` | 426 | 否 | 插件 API 版本不兼容 | 插件版本过旧，请升级 |
| `SITE_RESPONSE_INVALID` | 502 | 否 | 响应不符合契约 | 站点返回异常数据 |
| `SITE_RATE_LIMITED` | 429 | 是 | 插件侧限流 | 操作过于频繁，请稍后再试 |

### 8.2 插件业务层

| 错误码 | HTTP | 可重试 | 含义 |
|---|---|---|---|
| `WP_AUTH_FAILED` | 401 | 否 | 未认证或 Application Password 无效 |
| `WP_CAPABILITY_DENIED` | 403 | 否 | 当前 WP 用户缺少 capability |
| `WP_INVALID_PARAM` | 400 | 否 | 参数缺失、类型错误或超范围 |
| `WP_UNKNOWN_FIELD` | 400 | 否 | 请求体包含未知字段（严格拒绝） |
| `WP_OBJECT_NOT_FOUND` | 404 | 否 | 文章/评论不存在或不可见 |
| `WP_POST_LOCKED` | 409 | 是 | 文章被其他编辑锁定 |
| `WP_VERSION_CONFLICT` | 409 | 否 | 乐观并发校验失败，文章在读取后被他人修改 |
| `WP_INVALID_STATUS_TRANSITION` | 409 | 否 | 状态流转不允许（如已发布再改草稿） |
| `WP_IDEMPOTENCY_CONFLICT` | 409 | 否 | 同幂等键不同请求体 |
| `WP_IDEMPOTENCY_REPLAYED` | 200 | 否 | 同幂等键同请求体（仅日志/审计使用；对客户端通过响应头 `Idempotent-Replayed: true` 标识，body 与首次相同） |
| `WP_BODY_TOO_LARGE` | 413 | 否 | 请求体超过站点限制 |
| `WP_RATE_LIMITED` | 429 | 是 | 插件侧限流 |
| `WP_NOT_SUPPORTED` | 501 | 否 | post type 未启用 REST 或能力未开放 |
| `WP_UPSTREAM_ERROR` | 502 | 是 | WordPress 内部错误或数据库故障 |

## 9. 编排与入口域

| 错误码 | HTTP | 可重试 | 含义 |
|---|---|---|---|
| `AI_PROVIDER_ERROR` | 502 | 是 | 模型服务返回错误 |
| `AI_TIMEOUT` | 504 | 是 | 模型调用超时 |
| `AI_RATE_LIMITED` | 429 | 是 | 模型服务限流 |
| `AI_INVALID_OUTPUT` | 502 | 否 | 模型输出不符合结构化契约 |
| `AI_TOOL_CALL_INVALID` | 400 | 否 | 工具名或参数不合法 |
| `AI_CONTEXT_TOO_LARGE` | 413 | 否 | 上下文超出预算 |
| `AI_DISABLED` | 503 | 否 | AI 编排未启用（降级为固定命令） |
| `INPUT_MISSING_FIELD` | 400 | 否 | 必填字段缺失 |
| `INPUT_INVALID_TYPE` | 400 | 否 | 字段类型错误 |
| `INPUT_OUT_OF_RANGE` | 400 | 否 | 数值/长度超出白名单范围 |
| `INPUT_UNSAFE_CONTENT` | 400 | 否 | 命中注入或危险内容规则 |
| `INPUT_TOO_LONG` | 413 | 否 | 输入超过长度上限 |
| `RATE_LIMITED` | 429 | 是 | 全局速率限制 |
| `INTERNAL_ERROR` | 500 | 否 | 未分类内部错误，必须带 request_id |
| `INTERNAL_DB_BUSY` | 503 | 是 | SQLite 忙，未获取写锁 |
| `INTERNAL_DB_MIGRATION_PENDING` | 503 | 否 | 迁移未完成，服务未就绪 |
| `INTERNAL_AUDIT_WRITE_FAILED` | 500 | 否 | 审计写入失败，写操作被阻断 |
| `CFG_INVALID` | 启动退出 | 否 | 配置缺失或非法，服务拒绝启动 |

## 10. 与用户提示的映射

| 主错误码 | 微信提示（模板） | 是否要求用户动作 |
|---|---|---|
| `AUTH_PRINCIPAL_UNBOUND` | 你的微信尚未绑定。回复“绑定”获取一次性绑定码。 | 是 |
| `PERM_ROLE_DENIED` / `PERM_WP_CAPABILITY_DENIED` | 你的账号没有该操作权限。如有疑问请联系站点管理员。 | 是 |
| `PERM_CONFIRMATION_REQUIRED` | 该操作需要确认。将展示摘要与确认码。 | 是 |
| `CONFIRM_EXPIRED` / `CONFIRM_INVALIDATED` | 确认已失效，请重新发起。 | 是 |
| `SITE_UNREACHABLE` / `SITE_RATE_LIMITED` | 站点连接异常，正在重试（第 N 次）。 | 否 |
| `SITE_CREDENTIALS_INVALID` | 站点认证失败，请联系管理员重新授权 Application Password。 | 是 |
| `TASK_NEEDS_RECONCILIATION` | 操作结果不确定，已标记人工核对，请勿重复执行。 | 是 |
| `AI_TIMEOUT` / `AI_RATE_LIMITED` | 智能处理超时，请稍后重试。 | 否 |
| `CHANNEL_CREDENTIAL_EXPIRED` | 微信登录已失效，请联系管理员重新授权。 | 是 |
| `INTERNAL_ERROR` | 系统异常（request_id：{{id}}），请稍后重试。 | 否 |

## 11. 新增、废弃与测试要求

1. **新增**：先在本文登记（含 HTTP、retryable、用户文案），再在 [API 参考](api-reference.md) 或 [工具契约](ai-tools.md) 使用；PR 必须包含对应 T-xxx 用例或说明为何不需要。
2. **废弃**：标记 `deprecated`、给出替代码与最早移除版本，保留至少一个版本周期；不删除行。
3. **测试**：每个域的边界错误至少一个自动化用例；插件返回的错误必须能被 Relay 正确映射且不丢失 `request_id`。
4. **禁止**：在代码里拼装未登记的错误码；把上游原始错误字符串直接当 `code` 返回。

## 相关文档

- [API 参考](api-reference.md)：每个端点的错误码清单
- [AI 工具契约](ai-tools.md)：工具失败与错误码映射
- [通道契约](channel-contract.md)：通道事件与发送失败分类
- [安全设计](security.md)：失败时的默认拒绝原则
- [测试与验收](testing.md)：错误路径测试要求
