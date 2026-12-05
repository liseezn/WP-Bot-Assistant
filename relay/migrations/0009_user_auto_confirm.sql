-- 迁移 0009：用户「自动确认」偏好。
--
-- 背景：确认码流程对高频发布太繁琐。管理员可在后台为单个用户开启自动确认：
-- 该用户的确认类操作（发布/删除/审核/更新/媒体/SEO）直接创建任务执行，
-- 不再等待确认码。默认关闭，开启后仍有 confirmation.auto_confirmed 审计。
ALTER TABLE user_preferences ADD COLUMN auto_confirm INTEGER NOT NULL DEFAULT 0;
