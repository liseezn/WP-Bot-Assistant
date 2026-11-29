-- 迁移 0003：站点事件轮询所需的游标与事件表。
--
-- 背景（docs/api-reference.md 4.15、docs/adr/0003-relay-outbound-polling.md）：
-- Relay 主动轮询插件 /events，插件不保证恰好一次投递，因此 Relay 必须按 event_id 去重，
-- 并为每个站点持久化 next_since 游标；没有游标就无法在重启后继续拉取，也无法判断是否漏事件。
--
-- 设计取舍：
--   - 游标与站点的关系是 1:1，site_id 直接做主键，站点删除时级联清理；
--   - 事件表只保留「已拉取到的事件标识与摘要」，不存正文；隐私要求见 docs/privacy-and-retention.md；
--   - event_id 由插件生成并作为主键，重复投递由唯一约束兜底（ON CONFLICT DO NOTHING）；
--   - 清理策略：按 received_at / occurred_at 定期删除，保留周期后续接入配置（当前由运维脚本负责）。
CREATE TABLE site_event_cursors (
    site_id    INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    next_since TEXT    NOT NULL,
    updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE site_events (
    event_id     TEXT    PRIMARY KEY,
    site_id      INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    event_type   TEXT    NOT NULL,
    object_type  TEXT,
    object_id    TEXT,
    occurred_at  TEXT    NOT NULL,
    summary      TEXT    NOT NULL DEFAULT '',
    received_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

-- 按站点回溯最近事件；全表按时间清理用第二个索引。
CREATE INDEX idx_site_events_site_occurred_at ON site_events (site_id, occurred_at);
CREATE INDEX idx_site_events_occurred_at ON site_events (occurred_at);
