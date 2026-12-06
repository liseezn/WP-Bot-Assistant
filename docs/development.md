# 开发者入门与本地开发指南

**版本：1.0.0｜文档修订：2026-11-29｜状态：与代码同步维护**

## 1. 文档目的与当前状态

### 1.1 读者与范围

本文面向准备参与 WP Bot Assistant 开发的工程师，说明仓库当前状态、规划中的目录结构、工具链要求、本地开发流程、排障入口和开发期安全约束。

产品定义、架构论证和安全原则不在本文重复，遇到判断依据时请回到 [项目定义](project.md)、[系统架构](architecture.md) 和 [安全设计](security.md)。前后端接口细节见 [API 参考](api-reference.md) 与 [WordPress 插件 API 约定](wordpress-api.md)，错误分类见 [错误码](error-codes.md)。

### 1.2 当前仓库状态

仓库已有可运行的骨架代码（Go Relay 与 WordPress 插件），但**业务功能尚未验收**；文档工具脚本 `scripts/check-docs.py` 也在运行。下表是规划产物与真实状态的对照，不要把骨架当成功能完成：

| 工程产物 | 当前状态 |
|---|---|
| Go Relay 源码与 `go.mod` | 已创建（config、store 仓储、迁移、wpclient、relay 业务层、AI 编排、工具注册表、Channel Adapter 接口与 Bridge、确认状态机、任务队列与 Worker、评论审核、站点事件轮询、审计、CLI；403 个 Go 顶层测试） |
| WordPress 插件源码与插件 header | 已创建（19 个端点 + 按用户限流，70 个契约测试；已在真实站点日常使用） |
| `deploy/` 下 Dockerfile 与 Docker Compose | 已创建（单机 Compose + 健康检查；未在生产环境验收） |
| `.env.example` | 已创建（纯占位符，未含真实值） |
| `.gitignore`、`.gitattributes` | 已创建 |
| 文档检查脚本与 CI | `scripts/check-docs.py` 与 `.github/workflows/{docs-check,go,php,docker}.yml` 已创建 |
| 数据库迁移脚本 | `relay/migrations/0001_init.sql`、`0002_confirmation_payload.sql`、`0003_site_events.sql`（权威版本），`docs/sql/` 为文档镜像，由检查脚本强制同步 |

本文命令均可在本地运行；**真实通道、真实 WordPress 站点与真实模型尚未验收**，任何“可用”判断以验证证据为准。

### 1.3 代码落地顺序

按 [路线图](roadmap.md) 的依赖顺序推进，不要跳过阶段自行并行开工：

| 阶段 | 产物 | 前置条件 | 退出条件 |
|---|---|---|---|
| Phase 0 通道验证 | iLink 独立 Demo，不并入业务代码 | 选定并审查 SDK/协议实现 | IL-01 至 IL-07 通过，见 [iLink 验证计划](ilink-validation.md) |
| Phase 1 WordPress 插件 | 健康检查、站点信息、文章查询、草稿创建 | Phase 0 门槛通过 | 真实测试站点集成测试通过，越权被拒绝 |
| Phase 2 Go Relay 基础 | 身份绑定、站点注册、迁移、去重、会话、审计、WP 客户端 | Phase 1 契约可用 | 微信消息可触发只读查询，重启后状态一致 |
| Phase 3 AI 工具与确认 | 工具注册表、JSON Schema、权限、确认状态机、任务恢复 | Phase 2 可用 | 草稿、发布确认、权限拒绝、过期确认通过 |
| Phase 4 试运行与发布 | Docker Compose、健康检查、日志、备份恢复 | Phase 3 可用 | P0 验收全部通过 |

两个必须遵守的顺序约束：

1. WordPress 插件先于 Relay 落地。Relay 的 WordPress 客户端必须对着插件的真实行为写，而不是对着文档想象写；插件未定稿时，Relay 侧只允许写可丢弃的探针代码。
2. Phase 0 未通过时不得宣称产品通道可用。业务代码可以先用 Fake 与 stdio 适配器开发（通道契约已固定），但真实通道联调必须等验证报告 PASS；未通过的能力不得写进发布说明。

## 2. 规划中的仓库结构

### 2.1 目录树（已创建项标注为「已创建」，其余为计划中）

```text
wp-bot-assistant/
├── README.md
├── CONTRIBUTING.md
├── CHANGELOG.md
├── .env.example                  # 已创建：纯占位符模板
├── .gitignore                    # 已创建：忽略本地数据与凭据
├── .gitattributes                # 已创建：统一行尾
├── .github/workflows/            # 已创建：docs-check、go、php、docker
├── go.work                       # 计划中：仅多模块时使用，见 2.3
├── relay/                        # 已创建（业务层、AI 编排、通道接口、任务队列）
│   ├── go.mod                    # module github.com/liseezn/wp-bot-assistant/relay
│   ├── cmd/
│   │   └── wpbot-relay/          # 已创建：serve / migrate / channel stdio / backup / healthcheck / version
│   ├── internal/
│   │   ├── config/               # 已创建：环境变量加载与 fail closed 校验
│   │   ├── store/                # 已创建：SQLite 打开、PRAGMA、只向前迁移器
│   │   ├── httpapi/              # 已创建：/healthz、/readyz、/metrics、request id、dev 联调端点
│   │   ├── relay/                # 已创建：消息去重、身份/站点解析、只读命令、确认提案、审计
│   │   ├── confirm/              # 已创建：确认码、参数摘要、一次性消费
│   │   ├── task/                 # 已创建：任务 Worker、重试退避、崩溃恢复与人工核对
│   │   ├── secret/               # 已创建：AES-256-GCM 凭据封装
│   │   ├── wpclient/             # 已创建：wpbot/v1 客户端、错误映射、SSRF 校验与安全拨号
│   │   ├── channel/              # 已创建：事件契约、Sender、Fake 与 stdio 适配器（真实 iLink 待 Phase 0）
│   │   ├── ai/                   # 已创建：OpenAI 兼容 Provider 与可编程 Fake
│   │   ├── tool/                 # 已创建：21 工具注册表与 JSON Schema 子集校验
│   │   ├── audit/                # 计划中：审计事件（当前由 store + relay 写入）
│   │   └── auth/                 # 计划中：身份绑定、站点作用域、角色
│   ├── migrations/               # 已创建：权威 DDL（0001–0003）+ embed.go
│   └── testdata/                 # 计划中：合成测试数据
├── wp-plugin/
│   └── wpbot-assistant/          # 已创建（19 个端点 + 按用户限流）
│       ├── includes/             # 已创建：控制器、错误信封、幂等、请求上下文
│       ├── tests/                # 已创建：WP 函数桩 + 自写契约测试
│       ├── readme.txt            # 已创建
│       └── admin/、languages/   # 计划中
├── docs/                         # 已建立：产品、契约与开发文档
│   ├── adr/                      # 已建立（ADR-0001…0008）
│   ├── openapi/                  # 已建立：wpbot/v1 机器可读契约
│   └── sql/                      # 已建立：DDL 文档镜像
├── deploy/                       # 已创建：Dockerfile 与单机 docker-compose.yml
└── scripts/                      # 已建立：check-docs.py
```

标注「计划中」的目录与文件尚未创建；已创建项的验收状态见第 1.2 节，不要把「能编译、测试通过」当成「功能已验收」。

### 2.2 目录用途

| 路径 | 用途 | 状态 |
|---|---|---|
| `relay/cmd/wpbot-relay` | Relay 进程入口，只做装配与启动，不写业务规则 | 已创建 |
| `relay/internal/*` | 按职责划分的内部包；`internal` 保证不被外部模块引用 | config/store/httpapi/relay/confirm/task/secret/wpclient/ai/tool/channel 已创建；audit/auth 计划中 |
| `relay/migrations` | 只向前的版本化迁移；启动时检查并执行 | 已创建（权威 DDL） |
| `relay/testdata` | 合成夹具，禁止真实数据 | 计划中 |
| `wp-plugin/wpbot-assistant` | 受控 REST API、WordPress 原生权限检查、安装与升级 | 已创建（Phase 1 骨架） |
| `docs` | 产品、契约与运维文档；新文档必须登记到 [文档索引](README.md) | 已建立 |
| `docs/adr` | 影响面大的技术决策留档，一决策一文件，见 [ADR 索引](adr/README.md) | 已建立（ADR-0001 至 0008） |
| `docs/openapi` | `wpbot/v1` 的机器可读契约，与 [API 参考](api-reference.md) 对应 | 已建立（设计稿） |
| `docs/sql` | DDL 文档镜像，权威版本在 `relay/migrations`，二者由检查脚本比对 | 已建立 |
| `deploy` | Dockerfile、单机 docker-compose、卷与健康检查布局 | 已创建（未生产验收） |
| `scripts` | 文档检查、契约校验等本地与 CI 脚本 | `check-docs.py` 已存在，其余计划中 |
| `.env.example` | 只含占位符的配置样板；真实 `.env` 永不入库 | 已创建 |

### 2.3 尚未确定的工程决策

- Go 模块路径已定：`github.com/liseezn/wp-bot-assistant/relay`（[ADR-0007](adr/0007-engineering-baseline.md)）；`go` 指令为 `1.26.0`，由 `modernc.org/sqlite v1.63.0` 的最低要求决定，降级需固定旧版驱动。
- 根目录 `go.work` 只在 Relay 需要拆成多个模块时才需要；单一模块阶段不引入工作区，避免版本漂移。
- 插件 slug 与 text domain 已定为 `wpbot-assistant`，Requires PHP 8.1、Requires at least WordPress 6.5；真实站点版本上限仍需在 Phase 1 验收时确认。
- 迁移工具已定为自研内嵌迁移器（[ADR-0007](adr/0007-engineering-baseline.md)）；镜像仓库与镜像命名待定，未定前不在文档中固定任何地址。CI 已有 `docs-check.yml`、`go.yml`、`php.yml`、`docker.yml` 四个工作流；镜像发布（推送仓库、签名）待发布流程定稿。

## 3. 工具链要求

### 3.1 版本要求

版本号以文件为准，不以本文为准；本文给出保守下限。

| 工具或组件 | 最低版本 | 适用侧 | 说明 | 状态 |
|---|---|---|---|---|
| Go | 1.26+ | Relay | 以 `relay/go.mod` 的 `go 1.26.0` 为准；低于该版本构建失败 | 已定 |
| PHP | 8.1+ | 插件 | 以插件 header 的 `Requires PHP: 8.1` 为准；CI 覆盖 8.1 与 8.3 | 已定 |
| WordPress | 6.5+ | 插件 | 需要稳定 REST API 与 Application Password 支持；真实站点验收待 Phase 1 | 已定 |
| MySQL 或 MariaDB | 5.7+ / 10.4+ | 仅 WordPress 侧 | Relay 不直连数据库，只经插件 REST API | 计划中 |
| SQLite | 3.35+ | Relay 持久化 | 需要外键、WAL 模式与备份能力；驱动为纯 Go 的 `modernc.org/sqlite` | 已定 |
| Docker | 24+ | 本地与部署 | 镜像固定 tag，不使用 latest | 计划中（Phase 4） |
| Docker Compose | v2 | 本地与部署 | 命令为 `docker compose`，不是 `docker-compose` | 计划中（Phase 4） |
| Node.js | 20+ | 文档与工具链 | 仅用于文档与前端工具，不是运行时依赖 | 计划中 |
| Python | 3.x | 文档检查 | 版本以脚本 shebang 与 CI 配置为准；CI 使用 Python 3.12 | 已定 |

另需 `git`、`curl` 与 `sqlite3` 命令行；它们只用于本地操作，不进入运行时依赖。

### 3.2 跨平台差异

| 差异点 | 注意事项 |
|---|---|
| 路径分隔 | Windows 用 `\`，macOS/Linux 用 `/`。配置项一律用正斜杠或容器内绝对路径（如 `/data/wpbot.db`）；避免盘符空格与中文路径，否则迁移与备份脚本可能解析失败 |
| 行尾 | Windows 默认 CRLF 会破坏 shell 脚本与部分 SQL。仓库已用 `.gitattributes` 统一为 `* text=auto eol=lf`，仅 `.bat`、`.cmd`、`.ps1` 保留 CRLF；提交前仍建议跑一次 `git diff --check` |
| 文件权限 | Windows 没有 POSIX 权限位。SQLite 文件与密钥文件在 Linux 上必须 `0600`、所在目录 `0700`；Windows 本地开发不代表满足生产权限要求，生产只按 Linux 验证 |
| 端口占用 | 8080 常被其他服务占用。用 `HTTP_LISTEN_ADDR` 改到 `127.0.0.1:18080` 等空闲端口；默认只监听环回，不要直接监听 `0.0.0.0` |
| 时区 | 开发机时区不影响内部逻辑。Relay 内部统一 UTC，数据库存 UTC；展示 WordPress 业务时间时用站点时区；测试断言固定按 UTC 写 |
| 大小写敏感 | macOS 文件系统默认不区分大小写，Linux 区分。包名、文件名、import 路径必须严格一致，避免只在 CI 暴露的构建失败 |

## 4. 本地开发流程

以下步骤全部是设计基线，命令为占位示例，代码落地后生效。

### 4.1 准备仓库与分支

```bash
git clone <repository-url> wp-bot-assistant
cd wp-bot-assistant
git switch -c docs/development-guide
```

- 本仓库为私有仓库，克隆 URL 由仓库 Owner 提供，不写入文档。
- 分支前缀使用 `feat/`、`fix/`、`docs/`、`chore/`、`test/`；完整规则见 [贡献指南](../CONTRIBUTING.md)。
- 仓库早期允许文档改动直接提交 `main`；代码落地后一律走 Pull Request，不再直接推送。

### 4.2 配置与数据目录

```bash
cp .env.example .env          # 模板已存在，仅含占位符
umask 077
mkdir -p .local/data .local/secrets
chmod 700 .local .local/data .local/secrets
```

- `.env`、SQLite 数据库文件、通道会话与凭据目录、备份文件必须被 `.gitignore` 忽略；`.env.example` 只放占位符并提交入库。
- 仓库现有的 `.gitignore` 已覆盖这些路径，节选如下：

```gitignore
.env
.env.local
.local/
data/
backups/
*.db
*.db-wal
*.db-shm
*.sqlite
secrets/
*.secret
```

- 新增本地产物（例如新通道的会话目录、调试转储）时，必须在同一次提交里补充忽略规则。

- 密钥只放在本地 `.env` 或受限的 Secret 文件中（`ENCRYPTION_KEY_FILE`）；不写进代码、compose 文件、镜像或文档。文件注入时权限 `0600`，见 [配置与密钥参考](config-reference.md)。

### 4.3 数据库迁移与启动

```bash
cd relay
go run ./cmd/wpbot-relay migrate status   # 查看已应用与待应用版本
go run ./cmd/wpbot-relay migrate up       # 在空库或待升级库上执行

# 启动服务：ENCRYPTION_KEY 与 DATABASE_PATH 都是启动期必填项
APP_ENV=dev DATABASE_PATH=../.local/data/wpbot.db \
  ENCRYPTION_KEY='<base64 的 32 字节密钥>' \
  go run ./cmd/wpbot-relay serve
```

首次跑通只读闭环还需要三步初始化（都是 CLI，可在同一份环境下执行）：

```bash
# 1) 建 Relay 用户
go run ./cmd/wpbot-relay user add --name 站长

# 2) 注册站点：Application Password 从文件或标准输入读取，禁止写成命令行参数
printf '%s\n' "$WP_APP_PASSWORD" | \
  go run ./cmd/wpbot-relay site add --url https://example.com --name 示例站 \
    --username wpbot --password-file - --user-id 1

# 3) 绑定通道身份（Phase 2 用固定占位通道账号，真实 iLink 适配器落地后由适配器提供）
go run ./cmd/wpbot-relay bind --external-user-id wx_dev_1 --user-id 1
```

注意：`bind` 不会把已绑定的身份转给另一个用户（避免账号接管）；要改绑需先撤销旧绑定。

迁移文件 `relay/migrations/0001_init.sql` 是权威版本，`docs/sql/0001_init.sql` 是文档镜像，两者由 `scripts/check-docs.py` 比对；改表结构时必须同时改两处。

约束（来自 [数据库设计](database-schema.md) 与 [任务、幂等与故障恢复](queue-and-recovery.md)）：

- 只执行向前迁移；迁移失败立即停止服务并保留原库，不允许自动清库重来。
- 迁移前备份；空库安装与上一版本升级必须分别验证。
- 配置非法时进程直接退出，不进入半可用状态，见 [配置与密钥参考](config-reference.md) 第 7 节。

### 4.4 健康检查与 WordPress 连通性

```bash
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
```

- `/healthz`：只判断进程存活与 HTTP 可响应，不查数据库、不访问 WordPress、不调用模型。
- `/readyz`：检查 `database`、`migrations`、`config` 三项（`channel` 在 Phase 2 接入后加入）；未就绪返回 503，JSON 中给出布尔明细与 `error_code`，字段与扩展规则见 [可观测性](observability.md) 第 7.2 节。

连接测试站点时，凭据从受限权限的配置文件读取，不要写在命令行里（会进入 shell 历史）：

```bash
# .local/curl-wp.conf 内容形如：user = "<wp-user>:<application-password>"
# 文件权限 0600，且被 .gitignore 忽略
curl -fsS --config .local/curl-wp.conf \
  https://<your-site>.example.com/wp-json/wpbot/v1/health
```

没有真实通道时，可以用 dev 联调端点验证「消息 → 去重 → 身份/站点 → WordPress 查询 → 回复」整条链路。它**只在 `APP_ENV=dev` 且监听地址为环回**时注册，生产不会开放：

```bash
curl -sS -X POST http://127.0.0.1:8080/dev/message \
  -H 'Content-Type: application/json' \
  -d '{"external_user_id":"wx_dev_1","external_message_id":"m-001","text":"草稿"}'
```

响应包含 `request_id`、`segments`（按通道限制切段）与 `error_code`；同一条 `external_message_id` 重投会返回 `replayed=true` 且不重复访问 WordPress。命令表见第 6 节：`帮助`、`站点`、`草稿`、`文章 <ID>`、`能力`。

微信身份可以通过一次性绑定码自助绑定（管理员先生成）：

```bash
cd relay && go run ./cmd/wpbot-relay bind code --user-id 1 --ttl 600
# 输出：binding_code=ABCD-EFGH user_id=1 name=站长 expires_at=...

curl -sS -X POST http://127.0.0.1:8080/dev/message -H 'Content-Type: application/json' \
  -d '{"external_user_id":"wx_dev_1","external_message_id":"m-bind","text":"绑定 ABCD-EFGH"}'

# 解绑会立即撤销该身份的访问权限
curl -sS -X POST http://127.0.0.1:8080/dev/message -H 'Content-Type: application/json' \
  -d '{"external_user_id":"wx_dev_1","external_message_id":"m-unbind","text":"解绑"}'
```

绑定码一次性有效：同一用户重新生成后旧码立即失效；已解绑身份需要新的绑定码才能恢复访问。

写路径（发布/删除/评论审核）是异步的，必须走「提案 → 确认 → 任务 → Worker 执行」：

```bash
# 1) 发起发布确认：Relay 先读取文章当前状态，生成一次性确认码
curl -sS -X POST http://127.0.0.1:8080/dev/message -H 'Content-Type: application/json' \
  -d '{"external_user_id":"wx_dev_1","external_message_id":"m-101","text":"发布 11"}'
# 回复示例：将要发布 / 站点 / 文章 / 确认码：482913（5 分钟内有效）

# 2) 确认：同一事务内消费确认并创建任务，立刻返回「已受理」
curl -sS -X POST http://127.0.0.1:8080/dev/message -H 'Content-Type: application/json' \
  -d '{"external_user_id":"wx_dev_1","external_message_id":"m-102","text":"确认 482913"}'

# 3) 查看任务结果（Worker 在 serve 进程内执行）
cd relay && go run ./cmd/wpbot-relay task list --limit 5
cd relay && go run ./cmd/wpbot-relay task show --id 1
```

评论相关命令：`待审评论`、`评论 <ID>`（只读），`批准 <ID>`、`垃圾 <ID>`、`删除评论 <ID>`（写，需确认）。例如：

```bash
curl -sS -X POST http://127.0.0.1:8080/dev/message -H 'Content-Type: application/json' \
  -d '{"external_user_id":"wx_dev_1","external_message_id":"m-201","text":"待审评论"}'
curl -sS -X POST http://127.0.0.1:8080/dev/message -H 'Content-Type: application/json' \
  -d '{"external_user_id":"wx_dev_1","external_message_id":"m-202","text":"批准 456"}'
```

站点事件由 Relay 主动轮询（默认 60 秒一次）：拉取后按 `event_id` 去重落库，成功后推进该站点游标；失败时游标保持原值。可查看已拉取事件：

```bash
cd relay && go run ./cmd/wpbot-relay events list --limit 20
```

约束：写操作只允许通过确认创建任务；`确认`/`取消` 不访问 WordPress；任务执行超时且无法判断远端结果时进入 `needs_reconciliation`，不会被自动重发。

上述端点由 Phase 1 插件实现（[API 参考](api-reference.md)），但**尚未在真实站点验收**。本地调试注意两点：Application Password 默认要求 HTTPS，`localhost` 或显式过滤 `wp_is_application_passwords_available` 才可用；插件激活后才会创建幂等表。

#### 本地联调通道（stdio）

没有真实 iLink 时，除了 `/dev/message`，还可以用 `channel stdio` 走完整的通道契约链路（事件校验 → Bridge → Processor → 发送重试 → 审计）。每行输入一个 JSON 事件，stdout 每行输出一条结果（`type=reply` 或 `type=error`），日志固定写 stderr：

```bash
cd relay
printf '%s\n' '{"event_id":"evt_1","schema_version":"1.0","event_type":"message.text","channel_account_id":"default","external_user_id":"wx_dev_1","external_message_id":"m-001","received_at":"2026-11-29T09:00:00.000Z","payload":{"text":"帮助"},"source":"stdio@dev","dedup_key":"default:m-001"}' \
  | go run ./cmd/wpbot-relay channel stdio
```

- 前置条件与 `serve` 相同：迁移已最新、`ENCRYPTION_KEY` 可用、身份已用 `bind --external-user-id wx_dev_1` 绑定、站点已注册；任务 Worker 与事件轮询会随命令启动。
- 它是**本地联调适配器，不是产品通道**；真实 iLink 适配器已按 [ADR-0009](adr/0009-ilink-sdk-selection.md) 接入 `lib-x/ilink v0.2.0`（`ILINK_SDK` 启用、`channel login` 生成凭据），但尚未用真实微信账号验收。
- V1.0 只支持单个通道账号：`channel_account_id` 必须为 `default`，其他账号的事件按 `CHANNEL_MESSAGE_INVALID` 拒收并审计。
- 事件格式见 [通道契约](channel-contract.md) 第 3 节；非法事件返回 `CHANNEL_MESSAGE_INVALID` 并记 `message.rejected`。

### 4.5 iLink 独立 Demo

- Demo 放在独立目录或独立临时仓库，不接 AI、不接 WordPress、不写业务库。
- 凭据只经环境变量或 `0600` 文件注入，测试完立即撤销。
- 每项测试记录 SDK 仓库、版本、许可证、commit SHA、运行环境与脱敏证据，格式见 [iLink 验证计划](ilink-validation.md)。
- Demo 代码与凭据不并入业务仓库；结论以验证报告的 PASS/FAIL 为准，不以“能跑起来”为准。

## 5. 本地 WordPress 测试环境

### 5.1 环境选型

二选一，不要在同一端口并行两套环境：

| 方案 | 适合场景 | 优点 | 限制 |
|---|---|---|---|
| docker compose 自建 WordPress + 数据库 | 需要固定版本、干净环境和可重建数据 | 与 [部署指南](deployment.md) 的单机拓扑一致；可固定镜像 tag | 需要本地 Docker 与磁盘；端口冲突需改映射 |
| wp-env | 只想快速起一个 WordPress | 官方工具链，启动快，配置少 | 具体版本映射与插件挂载行为待验证；不能替代真实 MySQL 版本验证 |

两套方案都不代表生产环境，不能作为发布验收证据。

### 5.2 测试站点要求

- 固定 WordPress 版本，写进 compose 文件或 wp-env 配置，禁止使用 latest。
- 创建低权限测试用户，不要用 administrator 账号。按用例给最小 capabilities：只读用例给只读角色，草稿用例才给 `edit_posts`。
- 为该测试用户生成 Application Password。
- 只读站点可以复用；写操作用一次性的、可随时重建的测试站点。
- 禁止对生产站点做任何写测试，包括“只试一次”。
- 禁用自动更新与来源不明的插件，保持环境可复现。
- 记录 WordPress 版本、PHP 版本、数据库版本与镜像 tag，作为测试证据的一部分。

### 5.3 生成 Application Password

由站点管理员在 WordPress 后台手动生成，全程不经过聊天、issue 或日志：

1. 用专用的低权限测试用户登录测试站点后台，不要用管理员账号生成后共享。
2. 进入“用户 → 个人资料 → 应用程序密码”。
3. 输入用途名称，例如 `wpbot-local-dev`，然后生成。
4. 口令只显示一次，立即保存到本地受限文件（`0600`）或密码管理器。
5. 不通过聊天发送，不贴进 issue/PR，不写入 `.env.example`，不截图，不打印到日志。
6. 泄露或不再需要时，回到同一页面撤销该密码，并检查审计记录里有无异常请求。
7. 非 HTTPS 的本地环境能否生成应用程序密码取决于 WordPress 版本与站点配置，该行为待验证；以官方文档为准，不为了本地调试关闭站点安全配置。

注意：Application Password 不是细粒度 OAuth scope，实际权限等于该 WordPress 用户的角色与 capabilities，见 [权限模型](permissions.md)。

## 6. 常用命令

除标注「计划中」的项外均可直接运行。Go 命令在 `relay/` 下执行，PHP 命令在仓库根目录执行。

| 目标 | 命令 | 状态 |
|---|---|---|
| 构建 Relay | `cd relay && go build -o bin/wpbot-relay ./cmd/wpbot-relay` | 可运行 |
| Go 单元测试 | `cd relay && go test ./...` | 可运行（403 个顶层测试） |
| Go 格式检查 | `cd relay && test -z "$(gofmt -l .)"` | 可运行（CI 同款） |
| Go 静态检查 | `cd relay && go vet ./...` | 可运行 |
| 集成测试 | `cd relay && go test -tags=integration ./...` | 计划中 |
| PHP 语法检查 | `find wp-plugin -name '*.php' -print0 \| xargs -0 -n1 php -l` | 可运行 |
| PHP 契约测试 | `php wp-plugin/wpbot-assistant/tests/run-tests.php` | 可运行 |
| 数据库迁移（up） | `cd relay && go run ./cmd/wpbot-relay migrate up` | 可运行 |
| 迁移状态 | `cd relay && go run ./cmd/wpbot-relay migrate status` | 可运行 |
| 构建插件 zip | `bash scripts/build-plugin-zip.sh` | 可运行（输出 `dist/wpbot-assistant-<version>.zip`） |
| 启动服务（容器入口） | `cd relay && go run ./cmd/wpbot-relay up` | 可运行（首次生成密钥文件 + 迁移 + 启动） |
| 启动服务（手动） | `cd relay && go run ./cmd/wpbot-relay serve` | 可运行（需先迁移 + 密钥；同时启动任务 Worker） |
| 首次安装向导 | 浏览器打开 `http://127.0.0.1:8080/setup` | 可运行（无用户时自动启用；本地无 `/data` 时设 `SETUP_TOKEN_FILE=/tmp/wpbot-setup-token`） |
| 数据库备份 | `cd relay && go run ./cmd/wpbot-relay backup --to /abs/path/backup.db` | 可运行（目标必须不存在） |
| 健康检查 | `cd relay && go run ./cmd/wpbot-relay healthcheck` | 可运行（容器 HEALTHCHECK 同一命令） |
| 任务列表 | `cd relay && go run ./cmd/wpbot-relay task list --limit 20` | 可运行 |
| 任务详情 | `cd relay && go run ./cmd/wpbot-relay task show --id 1` | 可运行 |
| 站点事件列表 | `cd relay && go run ./cmd/wpbot-relay events list --limit 20` | 可运行 |
| 创建 Relay 用户 | `cd relay && go run ./cmd/wpbot-relay user add --name 站长` | 可运行 |
| 注册站点 | `cd relay && go run ./cmd/wpbot-relay site add ...` | 可运行 |
| 列出站点 | `cd relay && go run ./cmd/wpbot-relay site list --user-id 1` | 可运行 |
| 绑定通道身份（管理员代绑） | `cd relay && go run ./cmd/wpbot-relay bind --external-user-id wx_dev_1 --user-id 1` | 可运行 |
| 生成一次性绑定码 | `cd relay && go run ./cmd/wpbot-relay bind code --user-id 1 --ttl 600` | 可运行（明文码只输出一次） |
| iLink 扫码登录 | `cd relay && go run ./cmd/wpbot-relay channel login --credential-ref /data/ilink/token.json` | 可运行（需真实微信账号；产出 0600 凭据文件） |
| 解绑并撤销访问 | `cd relay && go run ./cmd/wpbot-relay unbind --external-user-id wx_dev_1` | 可运行 |
| 本地消息联调 | `curl -sS -X POST .../dev/message -d '{...}'` | 可运行（仅 dev + 环回） |
| 本地通道联调 | `printf '%s\n' '{"event_type":"message.text",...}' \| go run ./cmd/wpbot-relay channel stdio` | 可运行（stdio 适配器，非产品通道） |
| 容器启动 | `docker compose -f deploy/docker-compose.yml up -d` | 可运行（需 `deploy/.env`；未生产验收） |
| 查看日志 | `docker compose -f deploy/docker-compose.yml logs -f relay` | 可运行 |
| 文档检查 | `python3 scripts/check-docs.py` | 可运行 |

## 7. 调试与排障

### 7.1 日志与 request_id

- 等级取 `debug`、`info`、`warn`、`error`，默认 `info`；本地排障可临时开 `debug`，提交前恢复。
- 默认 `LOG_FORMAT=json`，便于检索；人读模式只用于本地。
- 每个入站事件生成一个 `request_id`，在日志、任务记录、审计事件和发往插件的 `X-WPBot-Request-Id` 请求头中透传。排障时先拿 `request_id` 反查整条链路，不要凭时间戳猜。
- 微信侧只回用户可理解的提示；内部错误码与 `request_id` 用于排障，映射关系见 [错误码](error-codes.md)。
- 日志默认不记录完整消息正文、`Authorization` 头、Application Password、`AI_API_KEY`。调试日志必须脱敏，见 [安全设计](security.md) 与 [隐私与数据保留](privacy-and-retention.md)。

字段与采集要求的详细约定见 [可观测性](observability.md)。

### 7.2 SQLite 检查

```bash
sqlite3 .local/data/wpbot.db 'PRAGMA foreign_key_check;'   # 期望无输出
sqlite3 .local/data/wpbot.db 'PRAGMA integrity_check;'     # 期望 ok
sqlite3 .local/data/wpbot.db 'PRAGMA journal_mode;'        # DB_WAL_ENABLED=true 时期望 wal
```

- `foreign_keys` 与 `busy_timeout` 是连接级设置，命令行默认未开启；判断实际生效值以应用启动日志为准。
- 备份使用 SQLite Online Backup API 或一致性快照，不能只复制单一数据库文件而忽略 WAL。
- 服务运行时不要用命令行直接改业务数据，排障优先读审计与任务表。

### 7.3 常见失败对照

| 现象 | 常见原因 | 先查哪里 | 不要做 |
|---|---|---|---|
| 401 认证失败 | Application Password 失效、WordPress 用户被删或改密 | 插件健康检查端点；Relay 侧站点凭据引用；错误码 `WP_AUTH_FAILED`、`SITE_CREDENTIALS_INVALID` | 不要自动重试，不要临时放宽认证 |
| 403 能力不足 | WordPress 用户缺 capability，或 Relay 角色不允许该工具 | [权限模型](permissions.md) 的逐次校验清单；测试用户角色；审计记录 | 不要用管理员账号“先跑通” |
| 409 幂等冲突 | 同一幂等键提交了不同参数 | `tasks` 表的幂等键与参数摘要；`TASK_CONFLICT`、`WP_IDEMPOTENCY_CONFLICT` | 不要换新幂等键重发以绕过冲突 |
| 429 限流 | 模型服务或插件侧限流 | `Retry-After`；退避配置 `TASK_BACKOFF_BASE_MS`；对应日志 | 不要压测式重试或降低限流阈值 |
| SSRF 被拒 | 站点地址指向环回、私网、链路本地、云元数据或非 HTTPS | `SSRF_ALLOW_PRIVATE_NETWORKS` 当前值；站点登记地址；`SITE_SSRF_BLOCKED` | 不要为本地联调长期打开私网开关 |
| 确认过期 | 超过 `CONFIRMATION_TTL_SECONDS` 未确认 | 确认记录的 `expires_at` 与状态；`CONFIRM_EXPIRED` | 不要复用旧确认码或重放请求 |
| 任务 NEEDS_RECONCILIATION | 执行中断或超时，远端结果不确定 | `tasks`（status=needs_reconciliation、reconcile_required=1）；目标站点真实状态 | 不要盲目重发写请求，先人工核对远端 |
| 写操作没有执行 | 确认已过期/已消费，或任务仍在排队 | `task list` 的 status；确认记录状态；`CONFIRM_EXPIRED`、`CONFIRM_ALREADY_CONSUMED` | 不要绕过确认直接改库或重放旧确认码 |
| 任务停在 queued | Worker 未运行（serve 未启动）或时间未到 | 进程日志是否有 `task.started`；`next_run_at` | 不要手工改库为 succeeded |
| 没有站点事件 | 轮询失败、站点无新事件，或游标已推进 | `site.events_poll_failed` 日志；`site_event_cursors`；`events list` | 不要手改游标跳过事件 |
| 评论操作 403 | WordPress 用户缺 `moderate_comments`，或评论不可见（404） | 站点账号角色；`WP_CAPABILITY_DENIED`、`WP_OBJECT_NOT_FOUND` | 不要用管理员账号“先跑通” |
| 启动即退出 | 配置缺失或非法（含 `ENCRYPTION_KEY` 缺失或非 32 字节） | 启动日志中的校验失败项；`CFG_INVALID` | 不要注释掉校验或写死默认密钥 |
| `/dev/message` 返回 404 | 不是 `APP_ENV=dev`，或监听地址不是环回 | 启动日志是否有 `server.dev_endpoint_enabled`；`HTTP_LISTEN_ADDR` | 不要为了联调把服务监听改到 `0.0.0.0` |
| 站点注册被拒 | URL 指向私网/环回/元数据地址，或未用 HTTPS | `SITE_SSRF_BLOCKED`；`SSRF_ALLOW_PRIVATE_NETWORKS` | 不要长期打开私网开关来“绕过”校验 |
| 收到“站点认证失败” | Application Password 失效或凭据解密失败 | `site.credential_unavailable`、`WP_AUTH_FAILED`；重新执行 `site add` | 不要把密码贴在聊天或 issue 里 |

## 8. 测试数据与环境隔离

- 夹具只用合成数据：虚构站点、虚构文章、虚构用户。禁止把真实用户数据、真实文章正文、生产凭据写进夹具、快照或日志。
- 测试站点与生产站点物理分离；集成测试在 `APP_ENV=prod` 下默认拒绝执行。
- 用例编号沿用 [测试与验收计划](testing.md) 的 T-001 至 T-015；新增用例先登记再写代码。
- 需要真实 WordPress 或真实通道的测试必须显式开关（环境变量或构建标签），默认跳过，避免 CI 误连外部站点。
- 测试结束后清理 SQLite、上传目录与临时凭据文件，避免残留正文和密钥。
- 测试证据只记录脱敏后的结论与请求标识，不粘贴原始响应正文。

## 9. 开发安全红线

以下八条是硬约束，任何“先这样、以后修”的例外都不接受：

1. 凭据不入库、不入日志、不进模型上下文。iLink 凭据、Application Password、`AI_API_KEY` 只经环境变量或 Secret 文件注入。
2. 不绕过服务端授权。不为了让流程跑通而临时放宽 capability、站点作用域或角色检查。
3. 不在客户端或模型侧伪造 `confirmed`。确认只能由 Relay 服务端状态机签发与消费。
4. 不给模型新增未登记工具。工具必须先进入白名单与 [AI 工具契约](ai-tools.md) 的 JSON Schema，再写实现。
5. 不使用 latest 镜像或浮动版本。本地与部署都固定 tag，升级走显式变更。
6. 不执行模型生成的 SQL、Shell、PHP 或任意 URL。
7. 不把 `SSRF_ALLOW_PRIVATE_NETWORKS` 当成本地联调的默认开关。
8. 不提交含真实站点 URL、微信号、密钥或完整日志的截图与测试报告。

## 10. 提交前自检

提交与开 PR 的完整要求见 [贡献指南](../CONTRIBUTING.md)。合并前至少自查：

- [ ] 改动范围与提交信息一致，一个提交一个主题
- [ ] 未提交 `.env`、SQLite 文件、通道会话文件或任何真实凭据
- [ ] 新增或调整的文档已登记到 [文档索引](README.md) 与根 [README](../README.md)
- [ ] 状态标签没有夸大：未验证的能力仍标「计划中」或「待验证」
- [ ] 涉及契约（API、工具 schema、错误码）的改动已同步对应文档
- [ ] 行为改动补了 T-xxx 用例，或说明了为何不需要
- [ ] `cd relay && go vet ./... && go test ./...` 通过
- [ ] `php wp-plugin/wpbot-assistant/tests/run-tests.php` 与 `php -l` 通过
- [ ] `python3 scripts/check-docs.py` 通过
- [ ] 通读一遍 `git diff`：行尾无多余空格、文件以单个换行结尾、代码块标注语言
