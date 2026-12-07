-- 迁移 0012：多步骤任务的步骤表（Task Orchestrator）。
--
-- 一个 tasks 行可拆成多个步骤；步骤按 step_no 顺序执行，
-- 已完成步骤在恢复时跳过，失败步骤记录错误码供用户查看。
CREATE TABLE task_steps (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE ON UPDATE RESTRICT,
    step_no     INTEGER NOT NULL,
    step_type   TEXT    NOT NULL,
    status      TEXT    NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'skipped')),
    input_json  TEXT    NOT NULL DEFAULT '{}',
    output_json TEXT    NOT NULL DEFAULT '{}',
    error_code  TEXT,
    started_at  TEXT,
    finished_at TEXT,
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL,
    UNIQUE (task_id, step_no)
);

CREATE INDEX idx_task_steps_task ON task_steps(task_id, step_no);
