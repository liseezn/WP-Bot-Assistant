-- 迁移 0013：会话级待澄清状态（缺参数时记住追问，下一句直接补齐）。
ALTER TABLE conversation_state ADD COLUMN pending_clarification_json TEXT NOT NULL DEFAULT '';
