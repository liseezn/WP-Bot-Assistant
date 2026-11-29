-- 迁移 0004：一次性绑定码（docs/error-codes.md 第 4 节、docs/database-schema.md）。
--
-- 背景：P0 要求「使用一次性绑定流程关联微信身份」，未绑定身份必须先向管理员
-- 索取绑定码，再在聊天里回复「绑定 <码>」完成关联，避免管理员把 Application
-- Password 或用户 ID 直接交给终端用户。
--
-- 设计取舍：
--   - 只存 code_hash（SHA-256 十六进制），不存明文：数据库泄露不能直接用来绑定身份；
--   - 一码一人一用：consumed_at / consumed_principal_id 记录消费事实；
--   - 同一用户重新生成绑定码时，旧码由应用层在同一事务里置为 revoked；
--   - 过期/撤销/已消费的行保留用于审计与排障，清理策略后续接入。
CREATE TABLE binding_codes (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    code_hash             TEXT    NOT NULL UNIQUE,
    user_id               INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    created_by            TEXT    NOT NULL DEFAULT 'cli',
    status                TEXT    NOT NULL DEFAULT 'pending'
                                  CHECK (status IN ('pending', 'consumed', 'revoked', 'expired')),
    created_at            TEXT    NOT NULL,
    expires_at            TEXT    NOT NULL,
    consumed_at           TEXT,
    consumed_principal_id INTEGER REFERENCES principals(id) ON DELETE SET NULL ON UPDATE RESTRICT
);

CREATE INDEX idx_binding_codes_status ON binding_codes (status, expires_at);
CREATE INDEX idx_binding_codes_user ON binding_codes (user_id, status);
