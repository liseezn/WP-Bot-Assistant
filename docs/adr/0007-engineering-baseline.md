# ADR-0007 工程基线与工具链

**状态：已接受｜日期：2026-11-29｜决策者：项目 Owner**

## 状态

已接受（2026-11-29）。本条决策用于冻结「开始写代码」所需的最小工程选择，避免在实现过程中反复更换底座。

实现状态：Go Relay 骨架与 WordPress 插件骨架已落地，并通过 Go 单元测试、`php -l` 与插件契约测试；真实 WordPress 站点集成验收尚未进行，功能完整性仍为计划中，见 [开发路线图](../roadmap.md)。

## 背景

- [API 参考](../api-reference.md)、[AI 工具契约](../ai-tools.md)、[通道合约](../channel-contract.md)、[错误码目录](../error-codes.md) 与 [初始 DDL](../sql/0001_init.sql) 已冻结契约，但实现前仍有若干工程选择未定：模块路径、SQLite 驱动、迁移方式、日志与 CLI、插件目录与测试方式、CI 平台。
- 这些选择互相耦合：例如是否使用 cgo 会影响静态镜像与交叉编译；迁移工具会影响离线可用性与启动流程；插件是否依赖 composer 会影响共享主机上的安装。
- 项目约束是单实例、低并发、1 至 2 名维护者、不引入 Redis/Kafka，且仓库为私有仓库，首版以「可复现、可审计、能落地」优先于「抽象完备」。

## 决策

1. **仓库布局**：`relay/`（Go 模块）、`wp-plugin/wpbot-assistant/`（WordPress 插件）、`docs/`（文档与契约）、`scripts/`（文档检查）、`.github/workflows/`（CI）。Go 模块路径 `github.com/liseezn/wp-bot-assistant/relay`，单一 module，不使用 `go.work`（只在未来拆分多模块时才引入）。
2. **SQLite 驱动**：`modernc.org/sqlite`（纯 Go，不启用 cgo）。选择原因：可构建静态镜像、无需交叉编译工具链、CI 简单；代价是性能低于 cgo 驱动、依赖树较大，需在 Phase 2 后用基准测试确认可接受；若确认不可接受，替换驱动时只允许改 `internal/store` 一处。
3. **迁移**：自研极简迁移器，`embed.FS` + `schema_migrations` 表，只向前执行，记录版本、名称、checksum 与耗时；已应用版本的 checksum 不一致时拒绝启动，不做自动修复。不引入 goose/atlas/golang-migrate：首版只需要「启动前跑完、失败即停」这一种语义。
4. **DDL 单一来源**：`relay/migrations/NNNN_name.sql` 是权威版本；`docs/sql/0001_init.sql` 是文档镜像，由 `scripts/check-docs.py` 比对标准化后的 SQL 语句，出现漂移即使 CI 失败（见 [文档索引](../README.md) 第 5 节）。
5. **日志**：标准库 `log/slog`，JSON handler（`LOG_FORMAT=json`）；字段命名与 [可观测性设计](../observability.md) 一致（`ts`、`level`、`service`、`env`、`event`、`request_id`、`error_code` 等）。不引入第三方日志库。
6. **HTTP 与 CLI**：标准库 `net/http` + `ServeMux`；标准库 `flag` 实现 `serve`、`migrate status`、`migrate up`、`version` 子命令。首版不引入 web 框架、配置库或 ORM。
7. **配置**：只从环境变量读取，启动即校验，非法或缺失即退出（fail closed），不静默降级；变量名与默认值以 [配置参考](../config-reference.md) 为准。
8. **插件形态**：命名空间 `WPBot\Assistant`，目录 `wp-plugin/wpbot-assistant/`，slug 与 text domain 均为 `wpbot-assistant`；Requires PHP 8.1、Requires at least WordPress 6.5；**不依赖 composer 运行时依赖**，使用自有 autoloader，保证共享主机可直接上传安装。
9. **测试策略**：Go 用标准 `testing`；PHP 用自写契约测试 `tests/run-tests.php`（不依赖 PHPUnit），覆盖错误信封、未知字段、长度边界、幂等重放与冲突、请求 ID、鉴权与能力拒绝。真实 WordPress 集成测试属于 Phase 1 退出条件，在测试站点人工执行，不放进 CI。
10. **CI**：GitHub Actions 三个工作流——`docs-check.yml`（文档一致性，已有）、`go.yml`（gofmt、vet、build、test）、`php.yml`（`php -l` + 契约测试，PHP 8.1 与 8.3 矩阵）。CI 不连接真实 WordPress 或微信，也不持有任何真实凭据。
11. **版本基线**：Go 以 `relay/go.mod` 的 `go` 指令为准（当前 `1.26.0`，由 `modernc.org/sqlite v1.63.0` 的最低要求决定；如需降低 Go 下限，必须固定更旧版本的驱动并重跑迁移与集成测试）；PHP 以插件 header 的 `Requires PHP`（8.1）为准；WordPress 最低 6.5。CI 覆盖 PHP 8.1 与 8.3，用于发现低版本语法与行为差异。
12. **依赖门槛**：新增 Go 依赖必须在 PR 说明理由、许可证与维护状态；不得引入 cgo 依赖；PHP 不引入运行时 composer 依赖，开发期工具（如 PHPCS）单独评估并只进 CI。

## 后果

**正面**

- 运行时依赖少：Go 侧只有 SQLite 驱动，PHP 侧零 composer 依赖，部署与排障面小，符合单机自托管场景。
- 可离线构建：纯 Go 驱动与标准库为主，静态镜像与交叉编译不需要 cgo 工具链。
- 契约有防线：DDL 双份文件由脚本比对，避免「文档改了、迁移没改」这类静默漂移。
- 低版本可发现：PHP 8.1/8.3 矩阵能在 CI 早期暴露只在旧版本出现的语法或行为问题。

**负面**

- SQLite 纯 Go 驱动在写密集场景可能比 cgo 慢，需在 Phase 2 用基准测试验证；如果差距明显，替换驱动虽被限制在一处，但仍要重跑集成测试。
- 自研迁移器功能有限：不支持回滚、不支持多数据库方言，未来若换 PostgreSQL 需重写（与 [ADR-0001](0001-sqlite-single-worker-queue.md) 的单实例约束一致）。
- PHP 测试无 PHPUnit/PHPCS：风格与覆盖率约束较弱，只能靠契约测试与人工评审兜底。
- CI 不跑真实 WordPress：插件在真实站点上的认证、时区、权限细节仍可能出错，必须靠 Phase 1 退出条件的人工验收补齐。

## 替代方案与取舍

| 方案 | 优点 | 代价 | 结论 |
|---|---|---|---|
| `mattn/go-sqlite3`（cgo） | 成熟、性能好 | 需要 C 工具链，交叉编译与静态镜像复杂，CI 需 gcc | 拒绝，但保留「用基准测试再评估」的出口 |
| goose / golang-migrate / atlas | 成熟、支持回滚与多方言 | 额外 CLI 与依赖；回滚语义在本项目并不需要 | 拒绝，自研只向前迁移 |
| cobra / urfave/cli | 子命令与帮助体验好 | 增加依赖与生成代码；本项目只有 4 个子命令 | 拒绝，标准库 `flag` 足够 |
| zap / zerolog / logrus | 性能或生态成熟 | 与 `log/slog` 能力重叠 | 拒绝，标准库够用 |
| composer + PHPUnit + PHPCS | 生态标准、工具链完整 | 引入 composer 与 dev 依赖；共享主机安装需额外说明；离线环境不可用 | 暂缓，CI 只做 `php -l` 与自写契约测试 |
| Gin / Echo / chi | 路由与中间件方便 | 首版端点少，标准库 mux 足够；框架会扩大升级面 | 拒绝 |

## 后续动作

- [x] Go Relay 骨架：config、store、迁移、healthz/readyz/metrics、CLI。
- [x] WordPress 插件骨架：health、site、capabilities、posts 查询与草稿创建，含幂等与错误信封。
- [x] CI：`go.yml`、`php.yml` 加入仓库。
- [ ] Phase 2 起补 SQLite 写入基准测试与 WAL 兼容性验证。
- [ ] Phase 1 结束前在真实测试站点完成集成验收（认证、权限、时区、`wp_kses_post` 行为）。
- [ ] 评估 PHPCS（WordPress-Extra）与 Go 静态检查（如 staticcheck）是否纳入 CI。
- [ ] 许可证决策见 [ADR-0008](0008-license-proposal.md)（提议中，尚未生效）。

## 相关文档

- [开发者指南](../development.md)：目录结构、命令与排障
- [配置参考](../config-reference.md)：变量名、默认值与校验规则
- [可观测性设计](../observability.md)：日志字段与健康检查契约
- [初始 DDL](../sql/0001_init.sql)：文档镜像与迁移的关系
- [任务与恢复](../queue-and-recovery.md)：SQLite 与单进程 Worker 的约束
- [ADR-0001](0001-sqlite-single-worker-queue.md)：SQLite 与单实例部署
