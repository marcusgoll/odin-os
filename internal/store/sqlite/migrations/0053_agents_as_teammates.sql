-- Agents as Teammates: companion identity and task collaboration tables

ALTER TABLE companions ADD COLUMN display_name TEXT;
ALTER TABLE companions ADD COLUMN icon TEXT DEFAULT '🤖';
ALTER TABLE companions ADD COLUMN color TEXT DEFAULT 'white';

CREATE TABLE IF NOT EXISTS task_comments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  author_companion_id INTEGER REFERENCES companions(id) ON DELETE SET NULL,
  body TEXT NOT NULL,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_task_comments_task_id ON task_comments(task_id);

CREATE TABLE IF NOT EXISTS task_comment_mentions (
  comment_id INTEGER NOT NULL REFERENCES task_comments(id) ON DELETE CASCADE,
  mentioned_companion_id INTEGER NOT NULL REFERENCES companions(id) ON DELETE CASCADE,
  PRIMARY KEY (comment_id, mentioned_companion_id)
);

CREATE TABLE IF NOT EXISTS task_blockers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  author_companion_id INTEGER REFERENCES companions(id) ON DELETE SET NULL,
  summary TEXT NOT NULL,
  details TEXT,
  status TEXT CHECK(status IN ('open','resolved')) DEFAULT 'open',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  resolved_at DATETIME,
  resolved_by_companion_id INTEGER REFERENCES companions(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_task_blockers_task_id ON task_blockers(task_id);
