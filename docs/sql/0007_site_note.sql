-- 迁移 0008：站点备注（管理台可编辑的展示用备注）。
ALTER TABLE sites ADD COLUMN note TEXT NOT NULL DEFAULT '';
