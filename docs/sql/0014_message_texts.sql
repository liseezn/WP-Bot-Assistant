-- 迁移 0014：消息正文缓存（引用回复按 ID / 最近回复反查）。
--
-- 上游入站 ref_msg 常只带被引用消息 ID，且 sendmessage 不回传出站 ID；
-- 这里持久化最近的入站正文（带 message_id）与出站回复文本，重启后仍可反查。
CREATE TABLE message_texts (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_account_id INTEGER NOT NULL REFERENCES channel_accounts(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    direction          TEXT    NOT NULL CHECK (direction IN ('in', 'out')),
    external_user_id   TEXT    NOT NULL DEFAULT '',
    external_message_id TEXT   NOT NULL DEFAULT '',
    text               TEXT    NOT NULL,
    created_at         TEXT    NOT NULL
);

CREATE UNIQUE INDEX idx_message_texts_inbound
    ON message_texts(channel_account_id, external_message_id)
    WHERE direction = 'in' AND external_message_id <> '';

CREATE INDEX idx_message_texts_recent
    ON message_texts(channel_account_id, external_user_id, direction, created_at);
