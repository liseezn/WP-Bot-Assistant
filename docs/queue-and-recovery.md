# 任务、幂等与故障恢复

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线**

## 删除已失效站点（强制清理）

站点（WordPress）不可用时，历史任务/确认记录会阻止删除（`SITE_IN_USE`）。管理台「站点 → 删除」会提示「强制删除并清理」，对应 `DELETE /admin/api/sites/{id}?force=1`：在同一事务里删除该站点的 tasks、confirmations，站点本身删除后成员与事件由外键 CASCADE 清理。已完成（`succeeded`）的任务同样会被清理。

## V1.0 方案

初期使用 SQLite 任务表和单进程 Worker，不引入 Redis 或 Kafka。该方案适合低并发单机部署，不代表支持多实例并发扩展。

## 动作词表

`tasks.action` 使用固定词表，新增动作必须先登记到本表与 [AI 工具契约](ai-tools.md)：

| 动作 | 含义 | 对应插件端点 | 需要确认 |
|---|---|---|---|
| `post.publish` | 发布或定时发布文章 | `POST /posts/{id}/publish` | 是 |
| `post.trash` | 把文章移入回收站 | `POST /posts/{id}/trash` | 是 |
| `post.update` | 更新已发布文章的内容 | `PATCH /posts/{id}` | 是（草稿态就地更新，不入队） |
| `comment.approve` | 批准评论 | `POST /comments/{id}/approve` | 是 |
| `comment.spam` | 标记垃圾评论 | `POST /comments/{id}/spam` | 是 |
| `comment.trash` | 删除（回收）评论 | `POST /comments/{id}/trash` | 是 |

任务的 `payload_json` 只保存执行所需最小参数（如 `post_id`、`status`、`date_gmt`），不含凭据与正文。

## 任务状态

QUEUED → RUNNING → SUCCEEDED；可恢复错误进入 RETRY_WAIT 后重新排队；永久错误进入 FAILED。执行中断但无法判断远端结果时进入 NEEDS_RECONCILIATION。

## 消息去重

- 使用通道提供的稳定消息 ID。
- 唯一约束至少包含 channel_account_id 与 external_message_id。
- 重复投递时返回已处理结果，不重新执行写操作。
- 去重保留时间必须覆盖通道最大重试/补投周期；该周期未验证前不得随意缩短。

## 幂等边界

数据库幂等不能自动保证远端 WordPress 操作恰好执行一次。Relay 为写操作生成稳定幂等键；插件 API 尽可能记录幂等结果。远端超时且无法判断是否成功时，先查询目标状态或幂等记录，不盲目重发。不支持幂等的操作应标记结果不确定并提示人工核查。

## 重试

只重试网络超时、限流和临时 5xx。认证失败、权限拒绝和参数错误不自动重试。采用指数退避与随机抖动，设置最大次数并遵守 Retry-After。

## 崩溃恢复

启动时扫描超时 RUNNING 任务。可安全恢复的任务重新排队；结果不确定的远端写操作进入 NEEDS_RECONCILIATION；记录恢复事件并通知管理员。

## SQLite 要求

启用外键；设置 busy_timeout；可在确认文件系统兼容后启用 WAL。备份使用 SQLite Online Backup API 或一致性快照，不能忽略 WAL 直接复制单一数据库文件。
