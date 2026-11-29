# 部署指南

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线（目标部署方案）**

## 拓扑

Docker Compose 单机运行 Go Relay，SQLite 使用持久化卷。WordPress 可部署在外部主机或独立容器。Relay 默认不开放公网管理端口。

## 配置项建议

- APP_ENV：环境标识
- DATABASE_PATH：SQLite 文件路径
- ENCRYPTION_KEY：敏感配置加密密钥
- ILINK_CREDENTIAL_REF：通道凭据引用
- AI_PROVIDER：模型服务商
- AI_API_KEY：模型 API Key
- AI_MODEL：经验证的模型 ID
- LOG_LEVEL：日志等级

以上只是最常用的一小组。完整清单（含默认值、敏感标记、取值范围与误配后果）、分环境建议与密钥轮换步骤见 [配置参考](config-reference.md)；实际变量名以代码为准，示例配置不得包含真实密钥。

## 部署流程

1. 准备 Docker 与 Docker Compose。
2. 创建专用数据目录并限制权限。
3. 注入环境变量和密钥。
4. 启动 Relay 并执行健康检查、数据库迁移。
5. 完成 iLink 身份授权。
6. 添加 WordPress 站点并测试 API。
7. 建立管理员绑定并完成只读验收。
8. 验证草稿创建与高风险确认。

## 备份

使用 SQLite Online Backup API 或一致性快照。加密备份并保存到独立位置。定期执行恢复演练；仅有备份文件不代表可恢复。

## 升级与回滚

升级前备份数据库和配置，使用固定镜像版本，不依赖 latest。回滚代码前评估 schema 兼容性，不假定旧代码兼容新数据库。

## 发布门槛

通道重连、WordPress 鉴权、权限拒绝、确认重放、任务恢复和备份恢复均通过后，才进入生产试运行。
