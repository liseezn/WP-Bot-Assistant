-- 迁移 0008：站点 REST 随机路径前缀（隐藏插件端点）。
ALTER TABLE sites ADD COLUMN route_secret TEXT NOT NULL DEFAULT '';
