# WordPress 插件 API 约定

**版本：1.0.0｜设计建议，尚未代表实际实现**

## 插件职责

插件提供受控 REST API，并使用 WordPress 原生 API 与权限系统。插件不处理微信协议、不运行 AI、不保存 iLink 凭据。

## 建议命名空间

wpbot/v1

| 方法 | 路径 | 用途 |
|---|---|---|
| GET | /wp-json/wpbot/v1/health | 连接与版本检查 |
| GET | /wp-json/wpbot/v1/site | 站点信息、时区和能力 |
| GET | /wp-json/wpbot/v1/posts | 文章列表 |
| GET | /wp-json/wpbot/v1/posts/{id} | 文章详情 |
| POST | /wp-json/wpbot/v1/posts | 创建草稿 |
| PATCH | /wp-json/wpbot/v1/posts/{id} | 更新文章 |
| POST | /wp-json/wpbot/v1/posts/{id}/publish | 发布文章 |
| GET | /wp-json/wpbot/v1/comments | 评论列表 |
| POST | /wp-json/wpbot/v1/comments/{id}/approve | 审核评论 |
| POST | /wp-json/wpbot/v1/comments/{id}/spam | 标记垃圾评论 |

以上是拟定接口，不代表端点已经存在。

## 认证与授权

- 使用 HTTPS。
- 使用专用 WordPress 用户的 Application Password。
- 每个端点执行 WordPress capability 检查。
- Application Password 不是细粒度 OAuth scope。
- 凭据不得出现在 URL、错误信息或日志中。

## 请求约定

JSON 请求体；限制 body size；写操作支持 Idempotency-Key；分页设置最大上限；返回稳定错误 code、简短 message 和 request_id；日期返回 ISO 8601 并提供站点时区。

## CPT 与说说

提供能力发现机制，返回允许访问的 post types、rest_base 和 capabilities。只有已注册且启用 REST 的 CPT 才可用；说说映射由站点管理员配置。

## 媒体上传

不作为首个闭环的必需能力。后续需检查文件大小、MIME、扩展名、文件签名和 WordPress 处理结果。
