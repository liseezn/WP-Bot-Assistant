# 权限模型

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线**

## 主体与资源

- Principal：已验证并绑定的微信身份。
- Relay User：Relay 内部用户。
- Site：WordPress 站点。
- Site Membership：用户在某站点的角色和能力。
- Resource：文章、评论、媒体、用户或站点设置。

资源标识必须包含站点作用域，不能只使用裸对象 ID。

## Relay 角色建议

| 角色 | 默认能力 |
|---|---|
| Owner | 绑定管理、站点配置、成员授权和全部业务权限 |
| Admin | 内容与评论管理，不可更改 Owner 所有权 |
| Editor | 查询、创建草稿、编辑获授权内容 |
| Reviewer | 查询与审核评论 |
| ReadOnly | 只读查询 |

Relay 角色只是第一道限制。最终仍须由 WordPress 当前用户的 capabilities 决定具体操作是否允许。

## WordPress 账号

推荐为 Bot 创建专用 WordPress 用户。Application Password 不是细粒度 OAuth scope；实际权限取决于关联用户角色、capabilities 和站点插件。需要更细权限时，应使用专用自定义角色并在插件端检查能力。

V1.0 默认使用 Application Password 认证 WordPress 用户。不要把额外的共享密钥头（如 `X-WPBot-Token`）与 Application Password 混作职责不明的双重认证；插件请求头统一使用 `X-WPBot-*` 前缀。

## 每次操作必须验证

1. 微信身份有效且未解绑。
2. Relay 用户属于目标 site_id。
3. 用户角色允许该工具。
4. WordPress 连接有效。
5. WordPress 用户具备对应 capability。
6. 对象属于指定站点且状态符合业务规则。
7. 高风险操作存在匹配且未过期的确认记录。

任一条件失败，默认拒绝。

## 新身份绑定

首次绑定使用短时一次性代码或二维码。新微信身份绑定已有博客账号时，由现有 Owner/Admin 在已授权会话中确认。不得仅凭昵称、头像、用户名或邮箱接管账号。解绑立即撤销访问权并取消待执行写任务。

## 多站点

数据库从 V1.0 起保留 site_id 作用域。站点切换必须明确解析，禁止让模型猜测目标站点。
