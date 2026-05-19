-- Flat team support: peer-to-peer agent communication and team configuration

CREATE TABLE IF NOT EXISTS task_messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  from_run_id INTEGER REFERENCES runs(id) ON DELETE SET NULL,
  to_run_id INTEGER REFERENCES runs(id) ON DELETE SET NULL,
  message_type TEXT NOT NULL,
  payload TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_task_messages_task_id ON task_messages(task_id);
CREATE INDEX IF NOT EXISTS idx_task_messages_to_run_id ON task_messages(to_run_id);

-- Team-specific task metadata. Kept separate from tasks to avoid widespread
-- changes to task SELECT queries and the scanTask helper.
CREATE TABLE IF NOT EXISTS team_tasks (
  task_id INTEGER PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  convergence_policy TEXT NOT NULL DEFAULT 'consensus_required',
  created_at TEXT NOT NULL
);
