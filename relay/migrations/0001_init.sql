-- =============================================================================
-- 文件：relay/migrations/0001_init.sql
-- 项目：WP Bot Assistant
-- 用途：V1.0 初始 SQLite schema（迁移权威版本，由内嵌迁移器按文件名顺序执行）
-- 关系：本文件是迁移的权威版本；文档镜像见 docs/sql/0001_init.sql。
--       表 / 索引 / 约束 / 默认值与文档镜像必须逐字一致，不得单侧增删改；
--       若需变更 schema，先改本文件，再同步回写文档镜像并重新评审。
--       两者一旦漂移，已应用版本的 checksum 校验会失败并拒绝启动（不自动修复）。
-- 版本：1.0.0
-- 日期：2026-11-29
-- 执行方式：只能经 Relay 迁移命令执行（`wpbot-relay migrate up`；`serve` 启动时检查）。
--           迁移器在单个事务内执行本文件，并在同一事务写入 schema_migrations 记录。
-- 相对文档镜像的差异（只有两处，均不涉及 schema 定义）：
--   1. 移除了文件级 `BEGIN IMMEDIATE;` / `COMMIT;` 两行：迁移器自带事务包裹，
--      保留会触发嵌套事务报错（允许依据见本文件通用约定第 10 条）。
--   2. schema_migrations 表由本文件创建，迁移器不重复定义，避免两处 DDL 漂移。
-- =============================================================================

-- 通用约定（全文生效）：
-- 1. 内部主键统一 INTEGER PRIMARY KEY（rowid 别名，插入时自动分配，具备自增语义）。
--    不使用 AUTOINCREMENT：V1.0 为单写进程，不需要「永不复用」的额外保证，
--    也避免多一张 sqlite_sequence 表的写放大。
-- 2. 外部标识与内部主键分离：external_* 列保存通道侧或 WordPress 侧标识，
--    不参与内部关联；内部引用一律用 <表名单数>_id。
-- 3. 内部引用显式声明 ON DELETE / ON UPDATE：
--    - 用户与站点（users、sites）：RESTRICT，防止身份、站点被删除后绑定关系、
--      任务链与审计引用断裂，必须先在业务层显式解绑、归档或清理；
--      仅审计类表用 SET NULL（保留事件本体、清除可识别引用）。
--    - 从属明细（site_memberships、conversations）：CASCADE，随主体删除而删除。
--    - 历史/凭据类（confirmations、inbound_messages）：RESTRICT 或 SET NULL，
--      保留一次性确认与去重记录，避免删除通道账号或站点时丢失审计。
--    - ON UPDATE 一律 RESTRICT：内部主键不可变，主键被误改时宁可报错，
--      也不静默级联改写引用（迁移需改主键时必须显式处理引用）。
-- 4. 时间统一 TEXT 存 ISO-8601 UTC（毫秒精度、Z 后缀），
--    默认值 (strftime('%Y-%m-%dT%H:%M:%fZ','now'))；站点业务时间由应用层按
--    sites.timezone 转换后展示，数据库内不保存本地时间。
-- 5. 所有表带 created_at；可变表另带 updated_at。updated_at 由应用层在写入事务中
--    维护（推荐），本文件不创建触发器：单写进程下触发器隐式行为更难测试、更难迁移，
--    「应用层维护 + 代码评审」比「隐式触发器」更符合本项目的可审计要求。
-- 6. 布尔值用 INTEGER NOT NULL DEFAULT 0 CHECK (col IN (0,1))。
-- 7. JSON 列命名为 *_json，仅当文本保存；内容结构与校验由应用层 JSON Schema 负责，
--    数据库不承诺 JSON 合法性（SQLite 的 json_valid 不作硬约束，避免迁移期阻塞）。
-- 8. 不使用 STRICT 表：当前类型（TEXT/INTEGER）虽兼容 STRICT，但设计阶段保留类型
--    亲和的调整空间；不使用 AUTOINCREMENT；CHECK 中不使用正则等 SQLite 不支持的语法。
-- 9. 唯一约束与索引显式命名，便于迁移与排障时定位。
-- 10. 本文件在单个事务内建表；若迁移工具自带事务包裹，可去掉本文件的
--     BEGIN IMMEDIATE / COMMIT 两行，避免嵌套事务报错。
-- 11. 本文件是设计基线，不代表数据库或功能已经实现；表名以本文件与
--     docs/database-schema.md 为准（docs/README.md 第 5 节「单一来源」）。代码落地后，
--     权威版本是 relay/migrations/0001_init.sql，本文件为文档镜像，二者由
--     scripts/check-docs.py 的 DDL 漂移检查强制同步。


-- -----------------------------------------------------------------------------
-- schema_migrations：迁移元数据表
-- 记录已应用的迁移版本，供启动时向前迁移与完整性校验使用。
-- 说明：本表是元数据表，applied_at 即创建时间，故不另设 created_at / updated_at。
-- version 与迁移文件名的数字前缀一致（如 '0001'），name 为简短描述（如 'init'）；
-- checksum 保存迁移脚本文本摘要（十六进制 SHA-256），用于发现已应用脚本被修改；
-- 校验不一致时必须停止启动并要求人工处理，不得自动重放迁移。
-- -----------------------------------------------------------------------------
CREATE TABLE schema_migrations (
    id            INTEGER PRIMARY KEY,
    version       TEXT    NOT NULL,
    name          TEXT    NOT NULL,
    checksum      TEXT    NOT NULL,
    applied_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    execution_ms  INTEGER NOT NULL DEFAULT 0 CHECK (execution_ms >= 0),
    UNIQUE (version)
);

-- -----------------------------------------------------------------------------
-- users：Relay 内部用户
-- 与通道身份解耦：一个 Relay 用户可以绑定多个 principal（多通道账号或多外部身份）。
-- 本表不设入向外键：删除用户前必须先撤销并清理 principals 与 tasks，
-- 因此 principals.user_id / tasks.user_id 以 RESTRICT 引用本表。
-- status: active 可用 / disabled 停用（停用只禁止新操作，不删除历史记录）。
-- updated_at 由应用层维护。
-- -----------------------------------------------------------------------------
CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    display_name  TEXT    NOT NULL,
    status        TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

-- -----------------------------------------------------------------------------
-- channel_accounts：通道账号（V1.0 仅 iLink，能力待验证）
-- provider + external_account_id 唯一，是消息去重键的一半（见 inbound_messages）。
-- credential_ref 只是凭据引用（指向 Secret 注入的配置项），不得在此保存凭据本身；
-- 凭据明文不落库、不进事件、不进模型上下文（docs/security.md）。
-- status: active 可用 / expired 登录态过期需重新授权 / revoked 已撤销 / error 异常待处理。
-- last_seen_at 记录最近一次成功收发时间，用于健康检查与连接状态展示。
-- 本表被 principals、inbound_messages 以 RESTRICT 引用：删除通道账号会破坏
-- 绑定关系与去重记录，必须先解绑并等待去重记录过保留期。
-- -----------------------------------------------------------------------------
CREATE TABLE channel_accounts (
    id                   INTEGER PRIMARY KEY,
    provider             TEXT    NOT NULL DEFAULT 'ilink',  -- 通道提供方，V1.0 仅 iLink
    external_account_id  TEXT    NOT NULL,                  -- 通道侧账号标识（外部 ID，非内部主键）
    credential_ref       TEXT    NOT NULL,                  -- 凭据引用，不是凭据本身
    status               TEXT    NOT NULL DEFAULT 'active'
                                 CHECK (status IN ('active', 'expired', 'revoked', 'error')),
    last_seen_at         TEXT,                              -- ISO-8601 UTC，可为空
    created_at           TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at           TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (provider, external_account_id)
);

-- -----------------------------------------------------------------------------
-- principals：已验证并绑定的微信身份（channel_account_id + external_user_id → user）
-- 唯一约束 (channel_account_id, external_user_id)：同一外部身份不得重复绑定，
-- 这是「默认拒绝」的前提——无法解析为唯一 principal 的事件不得进入业务处理。
-- status: pending 待确认（一次性绑定码流程中，尚不可执行写操作）/ active 已绑定 /
--         revoked 已解绑（立即撤销访问权，保留记录供审计）。
-- user_id、channel_account_id 均 RESTRICT：删除用户或通道账号前必须先显式解绑，
-- 避免绑定关系与审计引用被静默级联删除；静默删除会让「谁曾有权访问」不可考证。
-- bound_at / revoked_at 记录绑定与解绑时刻（UTC）；与 status 的一致性由应用层维护。
-- -----------------------------------------------------------------------------
CREATE TABLE principals (
    id                  INTEGER PRIMARY KEY,
    user_id             INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT ON UPDATE RESTRICT,
    channel_account_id  INTEGER NOT NULL REFERENCES channel_accounts(id) ON DELETE RESTRICT ON UPDATE RESTRICT,
    external_user_id    TEXT    NOT NULL,
    status              TEXT    NOT NULL DEFAULT 'pending'
                                CHECK (status IN ('active', 'revoked', 'pending')),
    bound_at            TEXT,
    revoked_at          TEXT,
    created_at          TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at          TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (channel_account_id, external_user_id)
);

-- -----------------------------------------------------------------------------
-- sites：已验证并授权的 WordPress 站点
-- url 保存规范化后的站点根地址；默认仅 HTTPS，内网/自托管模式必须显式开启
-- （SSRF 控制见 docs/security.md）。
-- credential_ref 指向专用 WordPress 用户的 Application Password 引用，不保存明文。
-- status: pending 待验证 / active 已通过健康检查并授权、可用于任务 / disabled 停用。
-- last_checked_at、last_error_code 供健康检查与排障；错误码使用错误码目录的稳定码，
-- 不得拼接凭据、完整 URL 查询串或响应正文。
-- 本表被 tasks、confirmations 等以 RESTRICT 引用：删除站点前必须处理关联任务与
-- 确认记录，否则审计链会断裂。
-- -----------------------------------------------------------------------------
CREATE TABLE sites (
    id               INTEGER PRIMARY KEY,
    url              TEXT    NOT NULL,
    name             TEXT    NOT NULL,
    credential_ref   TEXT    NOT NULL,
    wp_version       TEXT,
    plugin_version   TEXT,
    api_version      TEXT,
    timezone         TEXT    NOT NULL DEFAULT 'UTC',  -- IANA 时区名，如 Asia/Shanghai
    status           TEXT    NOT NULL DEFAULT 'pending'
                             CHECK (status IN ('pending', 'active', 'disabled')),
    last_checked_at  TEXT,
    last_error_code  TEXT,
    created_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

-- -----------------------------------------------------------------------------
-- site_memberships：用户在某站点上的角色与能力
-- role 对应 docs/permissions.md 的 Relay 角色（第一道限制）：
--     owner / admin / editor / reviewer / readonly。
-- capabilities_json 保存插件返回的 WordPress 能力快照，仅作提示与降级依据，
-- 不得当作授权凭证：最终仍以 WordPress 当前用户的 capabilities 为准。
-- (site_id, user_id) 唯一：一个用户在一个站点只有一个成员关系，改角色即更新本行。
-- 站点或用户删除时级联删除成员关系（从属明细，无独立审计价值；授权变更由
-- audit_events 记录）。成员关系可变，故带 updated_at，由应用层维护。
-- -----------------------------------------------------------------------------
CREATE TABLE site_memberships (
    id                 INTEGER PRIMARY KEY,
    site_id            INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    user_id            INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    role               TEXT    NOT NULL
                               CHECK (role IN ('owner', 'admin', 'editor', 'reviewer', 'readonly')),
    capabilities_json  TEXT    NOT NULL DEFAULT '{}',
    created_at         TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at         TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (site_id, user_id)
);

-- -----------------------------------------------------------------------------
-- inbound_messages：入站消息去重与处理状态
-- 唯一约束 (channel_account_id, external_message_id) 是消息去重的最终依据：
-- 重复投递命中该约束时返回已有处理结果，不重新执行写操作
-- （docs/queue-and-recovery.md「消息去重」）。
-- 隐私：不保存完整消息正文，只保存 payload_sha256（十六进制 SHA-256）与必要元数据；
-- 原始报文如需留存，放在受控存储中并由通道事件的 raw_ref 引用，
-- 生产默认不落原文（docs/privacy-and-retention.md）。
-- message_type 与通道事件 message.* 对应：text / image / file / voice / unknown。
-- processing_status: received 已接收 / processing 处理中 / processed 已处理 /
--     failed 处理失败 / ignored 有意忽略（空消息也记 ignored，保证重投时仍能去重）。
-- dedup_expires_at 必须覆盖通道最大重试/补投周期；周期未验证前不得缩短。
-- principal_id 可空：未绑定身份或已解绑的消息仍需保留去重记录；
-- principal 删除时置空以避免级联删除去重历史。
-- -----------------------------------------------------------------------------
CREATE TABLE inbound_messages (
    id                   INTEGER PRIMARY KEY,
    channel_account_id   INTEGER NOT NULL REFERENCES channel_accounts(id) ON DELETE RESTRICT ON UPDATE RESTRICT,
    external_message_id  TEXT    NOT NULL,
    external_user_id     TEXT    NOT NULL,
    principal_id         INTEGER REFERENCES principals(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    message_type         TEXT    NOT NULL
                                 CHECK (message_type IN ('text', 'image', 'file', 'voice', 'unknown')),
    received_at          TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    processing_status    TEXT    NOT NULL DEFAULT 'received'
                                 CHECK (processing_status IN ('received', 'processing', 'processed', 'failed', 'ignored')),
    payload_sha256       TEXT    NOT NULL,  -- 规范化载荷摘要（64 字符十六进制），非正文
    dedup_expires_at     TEXT    NOT NULL,  -- 去重保留截止时间，由应用层按保留策略计算
    error_code           TEXT,
    created_at           TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at           TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (channel_account_id, external_message_id)
);

-- -----------------------------------------------------------------------------
-- conversations：principal 的会话骨架
-- 不保存对话正文（正文由应用层的保留策略管理，默认 30 天，见隐私文档）。
-- site_id 可空：会话可以在未解析出目标站点时存在；站点删除时置空，保留会话骨架，
-- 避免一次站点下线导致用户会话全部不可追溯。
-- principal 删除时级联删除其会话（从属明细；解绑流程会先撤销并清理）。
-- status: open / closed；last_message_at 由应用层在收发成功后更新。
-- -----------------------------------------------------------------------------
CREATE TABLE conversations (
    id               INTEGER PRIMARY KEY,
    principal_id     INTEGER NOT NULL REFERENCES principals(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    site_id          INTEGER REFERENCES sites(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    status           TEXT    NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
    last_message_at  TEXT,
    created_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

-- -----------------------------------------------------------------------------
-- tasks：持久化任务队列（SQLite + 单进程 Worker，不引入 Redis/Kafka）
-- 状态机（docs/queue-and-recovery.md）：queued → running → succeeded；
--     可恢复错误 → retry_wait 后重新排队；永久错误 → failed；
--     执行中断且远端结果无法判断 → needs_reconciliation；取消 → cancelled。
-- idempotency_key 唯一：相同业务动作重复提交返回原任务结果，不重复调用 WordPress。
-- payload_hash 是规范化参数的摘要，需与 confirmations.canonical_payload_hash 使用
--     同一规范化算法，便于确认失效判定（docs/confirmation-flow.md）。
-- site_id / user_id RESTRICT：站点与用户删除前必须处理其任务，防止任务与审计链断裂。
-- confirmation_id 可空且引用 confirmations(id)：高风险任务必须关联一条已消费的确认；
--     与 confirmations.task_id 互为可空引用，写入顺序由应用层保证
--     （先建任务、再建确认、最后回填引用），不可依赖数据库自动串行。
-- reconcile_required 与 status=needs_reconciliation 语义相关：前者是崩溃恢复后
--     需要人工核对的标记，由应用层保持两者一致（V1.0 允许 status 先行、标记后置）。
-- result_json 只保存排障所需的最小结果摘要，不保存完整正文与凭据。
-- action 与 AI 工具动作词表一致（建议 wp_<动词><对象>，见 docs/ai-tools.md），
--     数据库不限制取值，避免新增工具时被迫迁移。
-- updated_at 由应用层维护。
-- -----------------------------------------------------------------------------
CREATE TABLE tasks (
    id                  INTEGER PRIMARY KEY,
    site_id             INTEGER NOT NULL REFERENCES sites(id) ON DELETE RESTRICT ON UPDATE RESTRICT,
    user_id             INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT ON UPDATE RESTRICT,
    action              TEXT    NOT NULL,
    payload_json        TEXT    NOT NULL DEFAULT '{}',
    payload_hash        TEXT    NOT NULL,
    status              TEXT    NOT NULL DEFAULT 'queued'
                                CHECK (status IN ('queued', 'running', 'retry_wait', 'succeeded',
                                                  'failed', 'needs_reconciliation', 'cancelled')),
    idempotency_key     TEXT    NOT NULL,
    attempt_count       INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    max_attempts        INTEGER NOT NULL DEFAULT 3 CHECK (max_attempts >= 1),  -- 占位默认值，以策略配置为准
    next_run_at         TEXT,  -- 下次可执行时间（ISO-8601 UTC），retry_wait / queued 使用
    confirmation_id     INTEGER REFERENCES confirmations(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    last_error_code     TEXT,  -- 错误码目录中的稳定码，不含动态内容
    result_json         TEXT,
    started_at          TEXT,
    finished_at         TEXT,
    reconcile_required  INTEGER NOT NULL DEFAULT 0 CHECK (reconcile_required IN (0, 1)),
    created_at          TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at          TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (idempotency_key)
);

-- -----------------------------------------------------------------------------
-- confirmations：高风险操作的一次性确认记录（服务端状态机）
-- 原则（docs/confirmation-flow.md）：AI 只能提议，不能自证已获确认；确认必须由
--     Relay 持久化、校验参数摘要、并只消费一次。
-- 状态机：proposed → pending_confirmation → confirmed → executing → succeeded；
--     pending_confirmation 也可 → cancelled / expired / invalidated；执行阶段 → failed。
-- confirmation_code 唯一：短时一次性确认码，绑定发起 principal 与会话；
--     消费与任务创建必须在同一事务内完成。
-- canonical_payload_hash 绑定完整参数摘要：任何参数变化都使原确认失效
--     （转为 invalidated），不得复用。
-- target_id 以 TEXT 保存外部对象标识；站点作用域由 site_id 列保证，
--     禁止只使用裸对象 ID（docs/permissions.md「资源标识必须包含站点作用域」）。
-- site_id / principal_id / relay_user_id 均 RESTRICT：确认是授权凭据，
--     必须保留完整引用以便重放审计；超时、解绑或站点凭据失效时应标记为
--     invalidated / expired，而不是删除记录。
-- task_id 可空且 SET NULL：任务清理不删除确认历史（保留期内仍需可追溯）。
-- idempotency_key 由应用层生成并用于查找原确认；本表不设唯一约束，
--     因为同一业务动作在参数变化后允许生成新的确认（旧确认已被 invalidated）。
-- updated_at 由应用层维护（状态迁移时刷新）。
-- -----------------------------------------------------------------------------
CREATE TABLE confirmations (
    id                      INTEGER PRIMARY KEY,
    task_id                 INTEGER REFERENCES tasks(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    principal_id            INTEGER NOT NULL REFERENCES principals(id) ON DELETE RESTRICT ON UPDATE RESTRICT,
    relay_user_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT ON UPDATE RESTRICT,
    site_id                 INTEGER NOT NULL REFERENCES sites(id) ON DELETE RESTRICT ON UPDATE RESTRICT,
    action_type             TEXT    NOT NULL,  -- 与 tasks.action 同一动作词表
    target_type             TEXT    NOT NULL,  -- 如 post / comment / media / setting
    target_id               TEXT    NOT NULL,  -- 外部对象标识，站点作用域由 site_id 保证
    canonical_payload_hash  TEXT    NOT NULL,  -- 规范化参数摘要，参数变化即失效
    summary                 TEXT    NOT NULL,  -- 面向用户的动作与影响摘要，不含凭据
    confirmation_code       TEXT    NOT NULL,
    status                  TEXT    NOT NULL DEFAULT 'proposed'
                                    CHECK (status IN ('proposed', 'pending_confirmation', 'confirmed',
                                                      'executing', 'succeeded', 'cancelled', 'expired',
                                                      'invalidated', 'failed')),
    expires_at              TEXT    NOT NULL,
    consumed_at             TEXT,              -- 一次性消费时刻；非空即不可再次消费
    -- 不设唯一约束：旧确认失效后可对同一意图重新发起（生成新记录）。
    -- 「一次性」由 status/consumed_at 与 tasks 的幂等键共同保证，而不是靠本列唯一。
    idempotency_key         TEXT    NOT NULL,
    created_at              TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at              TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (confirmation_code)
);

-- -----------------------------------------------------------------------------
-- audit_events：安全与操作审计（只追加，不修改）
-- actor_type: system 系统组件 / principal 已绑定身份 / admin 管理员；
--     actor_id 是多态引用（principal → principals.id，admin → users.id，
--     system → 固定值或 NULL），无法表达为单一外键，故不设外键，
--     由应用层结合 actor_type 解释。
-- result: success / denied / failure；denied 必须记录，不得省略，
--     「默认拒绝」只有留下记录才可验证。
-- metadata_json 只保存排障与安全分析所需最小字段；禁止写入凭据、
--     Authorization 头、完整消息正文和完整原始报文。
-- 引用列一律 ON DELETE SET NULL：审计行必须在被引用对象删除后继续存在
--     （保留期内可追溯），同时清除可识别引用，符合 docs/privacy-and-retention.md
--     对解绑与删除的分开说明。
-- 不可篡改边界：V1.0 由应用层只 INSERT + 数据库文件权限约束，不建阻止
--     UPDATE/DELETE 的触发器（保留期清理需要删除权限）；触发器与哈希链列为
--     计划中增强，见 docs/observability.md 第 5.3 节。
-- 本表不设 updated_at：审计事件不可变。保留期清理按 occurred_at / created_at
--     批量删除，并由删除动作自身产生新的审计记录（如需要）。
-- occurred_at 为业务发生时间，created_at 为落库时间；二者通常相同，
--     补记离线事件时可能不同。
-- -----------------------------------------------------------------------------
CREATE TABLE audit_events (
    id               INTEGER PRIMARY KEY,
    actor_type       TEXT    NOT NULL CHECK (actor_type IN ('system', 'principal', 'admin')),
    actor_id         INTEGER,
    principal_id     INTEGER REFERENCES principals(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    site_id          INTEGER REFERENCES sites(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    task_id          INTEGER REFERENCES tasks(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    confirmation_id  INTEGER REFERENCES confirmations(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    target_type      TEXT,             -- 被操作对象类型：post / comment / media / site；只读查询可为空
    target_id        TEXT,             -- 被操作对象的外部标识；站点作用域由 site_id 保证
    event_type       TEXT    NOT NULL,  -- 点号小写事件名，如 message.rejected、task.succeeded
    result           TEXT    NOT NULL CHECK (result IN ('success', 'denied', 'failure')),
    error_code       TEXT,             -- 错误码目录中的稳定码，不含动态内容
    request_id       TEXT,             -- 全链路追踪 ID，在日志、任务、审计中透传
    metadata_json    TEXT    NOT NULL DEFAULT '{}',
    occurred_at      TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    created_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

-- -----------------------------------------------------------------------------
-- 索引：按查询模式命名 idx_<表>_<列...>；唯一性由 UNIQUE 约束保证，此处不重复建索引。
-- -----------------------------------------------------------------------------

-- Worker 领取下一个可执行任务：按状态和下次执行时间扫描
CREATE INDEX idx_tasks_status_next_run_at ON tasks (status, next_run_at);
-- 站点维度任务历史与排障
CREATE INDEX idx_tasks_site_created_at ON tasks (site_id, created_at);
-- 用户维度任务历史与排障
CREATE INDEX idx_tasks_user_created_at ON tasks (user_id, created_at);
-- 待确认与过期扫描
CREATE INDEX idx_confirmations_status_expires_at ON confirmations (status, expires_at);
-- 「当前会话只有一个有效待确认事项」判定与用户维度查询
CREATE INDEX idx_confirmations_principal_status ON confirmations (principal_id, status);
-- 站点审计检索
CREATE INDEX idx_audit_events_site_occurred_at ON audit_events (site_id, occurred_at);
-- 全局审计检索与保留期清理
CREATE INDEX idx_audit_events_occurred_at ON audit_events (occurred_at);

-- 按目标对象回溯「某篇文章/评论被谁改过」，是安全评审与对账的常用查询
CREATE INDEX idx_audit_events_target ON audit_events (target_type, target_id);
-- 入站消息时序检索
CREATE INDEX idx_inbound_messages_received_at ON inbound_messages (received_at);
-- 按身份查看入站消息
CREATE INDEX idx_inbound_messages_principal_received_at ON inbound_messages (principal_id, received_at);
-- 去重记录保留期清理（覆盖通道最大重试周期后再删除）
CREATE INDEX idx_inbound_messages_dedup_expires_at ON inbound_messages (dedup_expires_at);
-- 站点状态筛选（健康检查、启停）
CREATE INDEX idx_sites_status ON sites (status);
-- 用户加入的站点
CREATE INDEX idx_site_memberships_user_id ON site_memberships (user_id);
-- principal 的会话列表
CREATE INDEX idx_conversations_principal_status ON conversations (principal_id, status);


-- =============================================================================
-- 运维建议（以下均为注释，不在本文件执行）
-- =============================================================================
-- 1. 每个数据库连接建立后立即执行（SQLite 外键默认关闭，必须由 Relay 显式开启；
--    本文件的 DDL 在开启外键后执行同样有效）：
--        PRAGMA foreign_keys = ON;
-- 2. 并发写入等待上限（毫秒），避免瞬时锁冲突直接报错：
--        PRAGMA busy_timeout = 5000;
-- 3. 写并发与崩溃安全性（需文件系统兼容：WAL 依赖共享内存与 mmap，
--    网络文件系统、部分容器或云盘挂载不支持；SQLite 文件不得放在临时容器文件系统）：
--        PRAGMA journal_mode = WAL;
--    启用 WAL 后，备份必须使用 SQLite Online Backup API 或一致性快照，
--    不能只复制单个数据库文件（见 docs/queue-and-recovery.md、docs/deployment.md）。
-- 4. 部署后与备份恢复后做完整性检查（返回 ok 才算通过，其余结果需人工处理）：
--        PRAGMA integrity_check;
-- 5. 迁移约定：只执行向前迁移，启动时校验 schema_migrations(version, checksum)；
--    迁移失败停止服务并保留原库，不自动回滚 schema，也不以「启动成功」当作
--    验收通过（见 docs/project.md 第 6 节）。
-- 6. 测试用临时库建议放在 tmpfs 之外的可清理目录，并保持与外键、WAL 相同的
--    PRAGMA 组合，避免本地测试与生产行为不一致。
-- =============================================================================
