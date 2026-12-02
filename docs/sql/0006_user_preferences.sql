-- 迁移 0006：用户偏好（多站点默认站点）。
--
-- 背景：P1 多站点切换。用户可显式选择默认站点；未设置时沿用「最小 site_id」
-- 的确定性路由。default_site_id 引用 sites，站点删除时自动清空。
CREATE TABLE user_preferences (
    user_id         INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    default_site_id INTEGER REFERENCES sites(id) ON DELETE SET NULL ON UPDATE RESTRICT,
    updated_at      TEXT NOT NULL
);
