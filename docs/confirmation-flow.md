# 高风险操作确认流程

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线**

## 原则

AI 可以提出操作意图，但不能通过输出 confirmed=true、自然语言声称用户同意或伪造参数完成确认。确认必须由 Relay 服务端持久化并校验。

## 默认需要确认

- 发布文章或将文章改为公开状态。
- 删除文章、评论、媒体或其他资源。
- 批准/拒绝评论（可按站点策略调整）。
- 修改站点设置、用户角色或集成配置。
- 批量操作、定时任务创建或取消。
- 其他不可轻易撤销或对外可见的动作。

只读查询和创建未发布草稿通常无需二次确认，但仍需权限校验。

## 状态机

PROPOSED → PENDING_CONFIRMATION → CONFIRMED → EXECUTING → SUCCEEDED

PENDING_CONFIRMATION 也可转为 CANCELLED、EXPIRED 或 INVALIDATED。执行阶段可转为 SUCCEEDED 或 FAILED。执行失败后的重试由任务层承担（tasks.status 进入 RETRY_WAIT），确认记录本身不再回到待确认状态，避免同一确认被重复消费。

## 确认记录

至少包含 confirmation_id、principal_id、relay_user_id、site_id、action_type、target_type、target_id、canonical_payload_hash、payload_json（执行所需的最小参数体，不含凭据与正文）、摘要、created_at、expires_at、status、consumed_at 和 idempotency_key。

确认必须绑定完整参数摘要。任何参数变化都使原确认失效。

## 交互

向用户展示站点、目标对象、动作和影响，并提供短时一次性确认码。确认码绑定发起用户和会话，只能消费一次。不要仅凭“好”“可以”等模糊短回复执行高风险操作，除非服务端能证明当前会话只有一个有效待确认事项。

## 并发与重放

- 确认消费与任务创建必须在数据库事务中完成。
- 同一 confirmation_id 只能消费一次。
- 相同幂等键重复请求返回原任务结果。
- 超时、解绑或站点凭据失效时，待执行确认应失效。
- 执行前再次校验对象状态与权限。

## 语音流程

转写 → 润色 → 预览 → 用户确认 → 保存草稿或发布。语音识别或润色结果不得自动发布。
