-- 迁移 0005：管理台安全基础设施。
--
-- 背景：Web 管理台需要登录、会话、可热更新的运行配置与插件一次性配对码。
--
-- 设计取舍：
--   - 管理员口令只存 PBKDF2-SHA256 派生值 + 随机盐，不存明文与可逆密文；
--   - 会话只存 token 的 SHA-256，Cookie 泄露后数据库不可反推 token；
--   - 运行配置按 key 存 JSON，敏感值用 ENCRYPTION_KEY 加密（应用层标记 secret）；
--   - 配对码只存哈希、一次性、带 TTL，消费记录指向最终站点。
CREATE TABLE admin_credentials (
    user_id       INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    password_hash TEXT    NOT NULL,
    salt          TEXT    NOT NULL,
    iterations    INTEGER NOT NULL,
    updated_at    TEXT    NOT NULL
);

CREATE TABLE admin_sessions (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash   TEXT    NOT NULL UNIQUE,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    csrf_token   TEXT    NOT NULL,
    created_at   TEXT    NOT NULL,
    expires_at   TEXT    NOT NULL,
    last_seen_at TEXT    NOT NULL
);

CREATE INDEX idx_admin_sessions_expiry ON admin_sessions (expires_at);

CREATE TABLE app_settings (
    key        TEXT    PRIMARY KEY,
    value      TEXT    NOT NULL,
    secret     INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT    NOT NULL,
    updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL ON UPDATE RESTRICT
);

CREATE TABLE pairing_codes (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    code_hash         TEXT    NOT NULL UNIQUE,
    user_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    status            TEXT    NOT NULL DEFAULT 'pending'
                              CHECK (status IN ('pending', 'consumed', 'revoked', 'expired')),
    created_at        TEXT    NOT NULL,
    expires_at        TEXT    NOT NULL,
    consumed_at       TEXT,
    consumed_site_id  INTEGER REFERENCES sites(id) ON DELETE SET NULL ON UPDATE RESTRICT
);

CREATE INDEX idx_pairing_codes_status ON pairing_codes (status, expires_at);
