# WordPress 插件 API 约定

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计建议，尚未代表实际实现**

本文只保留设计原则与职责边界。端点参数、响应结构、错误码与幂等语义以 [API 参考](api-reference.md) 和 [OpenAPI 规范](openapi/wpbot-v1.yaml) 为准；两者必须与本文同时演进。

## 插件职责

插件提供受控 REST API，并使用 WordPress 原生 API 与权限系统。插件不处理微信协议、不运行 AI、不保存 iLink 凭据。

## 建议命名空间

wpbot/v1/{route_secret}

> 从 0.6.0 起，插件激活时生成 10 位随机路径前缀（`route_secret`），所有端点只注册在
> `/wp-json/wpbot/v1/{route_secret}/...` 下，旧 `/wpbot/v1/` 直接 404。随机码在插件
> 「设置 → WP Bot Assistant」展示，并在配对时自动回传 Relay；手工注册站点时需一并填写。

| 方法 | 路径 | 用途 | 是否有详细契约 |
|---|---|---|---|
| GET | /wp-json/wpbot/v1/health | 连接与版本检查 | 是 |
| GET | /wp-json/wpbot/v1/site | 站点信息、时区和版本 | 是 |
| GET | /wp-json/wpbot/v1/capabilities | 当前用户能力、post type、真实上限 | 是 |
| GET | /wp-json/wpbot/v1/posts | 文章列表 | 是 |
| POST | /wp-json/wpbot/v1/posts | 创建草稿 | 是 |
| GET | /wp-json/wpbot/v1/posts/{id} | 文章详情 | 是 |
| PATCH | /wp-json/wpbot/v1/posts/{id} | 更新文章（不含发布） | 是 |
| POST | /wp-json/wpbot/v1/posts/{id}/publish | 发布或定时发布 | 是 |
| POST | /wp-json/wpbot/v1/posts/{id}/trash | 移入回收站 | 是 |
| GET | /wp-json/wpbot/v1/comments | 评论列表 | 是 |
| GET | /wp-json/wpbot/v1/comments/{id} | 评论详情 | 是 |
| POST | /wp-json/wpbot/v1/comments/{id}/approve | 批准评论 | 是 |
| POST | /wp-json/wpbot/v1/comments/{id}/spam | 标记垃圾评论 | 是 |
| POST | /wp-json/wpbot/v1/comments/{id}/trash | 删除（回收）评论 | 是 |
| GET | /wp-json/wpbot/v1/events | 站点事件轮询（供 Relay 主动拉取） | 是 |

以上是拟定接口，不代表端点已经存在。逐端点的参数、响应、错误码、幂等与上限见 [API 参考](api-reference.md)；稳定错误码见 [错误码目录](error-codes.md)。

## 认证与授权

- 使用 HTTPS。
- 使用专用 WordPress 用户的 Application Password。
- 每个端点执行 WordPress capability 检查。
- Application Password 不是细粒度 OAuth scope。
- 凭据不得出现在 URL、错误信息或日志中。

## 请求约定

JSON 请求体；限制 body size；写操作**必须**携带 `Idempotency-Key`（同键同请求体返回首次结果，不同请求体返回冲突）；分页设置最大上限；错误返回稳定 code、简短 message 和 request_id；日期返回 ISO 8601 并提供站点时区。完整约定见 [API 参考](api-reference.md) 第 1 节。

## CPT 与说说

提供能力发现机制，返回允许访问的 post types、rest_base 和 capabilities。只有已注册且启用 REST 的 CPT 才可用；说说映射由站点管理员配置。

## 媒体上传

不作为首个闭环的必需能力。后续需检查文件大小、MIME、扩展名、文件签名和 WordPress 处理结果。
