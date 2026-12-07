-- 迁移 0011：用户内容偏好（默认文章状态、语言、写作风格）。
--
-- 与「会话上下文」区分：这里是长期偏好，由用户显式设置或管理员确认后保存；
-- 默认文章状态只允许 draft/pending，避免绕过发布确认。
ALTER TABLE user_preferences ADD COLUMN default_post_status TEXT NOT NULL DEFAULT 'draft';
ALTER TABLE user_preferences ADD COLUMN default_language TEXT NOT NULL DEFAULT 'zh-CN';
ALTER TABLE user_preferences ADD COLUMN writing_style TEXT NOT NULL DEFAULT '';
