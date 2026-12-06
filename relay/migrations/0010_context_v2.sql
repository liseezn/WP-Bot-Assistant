-- 迁移 0010：Task Context V2（会话、消息、当前操作状态）。
--
-- 背景：原有对话上下文只存在内存、按用户维度保存，重启即丢，
-- 且不同站点之间可能混用「当前文章」。这里把会话按
-- (principal_id, site_id) 隔离落库，并单独保存当前文章/任务状态。
CREATE TABLE conversation_sessions (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    principal_id    INTEGER NOT NULL REFERENCES principals(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    site_id         INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    created_at      TEXT    NOT NULL,
    updated_at      TEXT    NOT NULL,
    UNIQUE (principal_id, site_id)
);

CREATE TABLE conversation_messages (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id INTEGER NOT NULL REFERENCES conversation_sessions(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    role       TEXT    NOT NULL CHECK (role IN ('user', 'assistant', 'system')),
    content    TEXT    NOT NULL,
    request_id TEXT,
    created_at TEXT    NOT NULL
);

CREATE INDEX idx_conversation_messages_session ON conversation_messages(session_id, id);

CREATE TABLE conversation_state (
    session_id        INTEGER PRIMARY KEY REFERENCES conversation_sessions(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    current_post_id   INTEGER NOT NULL DEFAULT 0,
    current_post_type TEXT    NOT NULL DEFAULT '',
    current_task_id   INTEGER NOT NULL DEFAULT 0,
    last_action_type  TEXT    NOT NULL DEFAULT '',
    last_result_json  TEXT    NOT NULL DEFAULT '{}',
    updated_at        TEXT    NOT NULL
);
