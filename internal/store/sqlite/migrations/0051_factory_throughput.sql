CREATE TABLE IF NOT EXISTS factory_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  work_item_id INTEGER NOT NULL UNIQUE REFERENCES tasks(id) ON DELETE CASCADE,
  lane_type TEXT NOT NULL DEFAULT 'generic',
  current_stage TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('queued', 'active', 'waiting', 'failed', 'closed')),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  completed_at TEXT,
  retry_count INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_factory_runs_status ON factory_runs(status);
CREATE INDEX IF NOT EXISTS idx_factory_runs_lane_type ON factory_runs(lane_type);
CREATE INDEX IF NOT EXISTS idx_factory_runs_status_created_at ON factory_runs(status, created_at);

CREATE TABLE IF NOT EXISTS factory_stages (
  lane_type TEXT NOT NULL,
  stage_name TEXT NOT NULL,
  sequence_order INTEGER NOT NULL,
  max_active INTEGER NOT NULL DEFAULT 1,
  delegation_template_id TEXT,
  auto_advance INTEGER NOT NULL DEFAULT 1,
  retry_policy TEXT,
  PRIMARY KEY (lane_type, stage_name)
);

CREATE TABLE IF NOT EXISTS factory_delegations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  factory_run_id INTEGER NOT NULL REFERENCES factory_runs(id) ON DELETE CASCADE,
  stage TEXT NOT NULL,
  delegation_id INTEGER REFERENCES delegations(id) ON DELETE SET NULL,
  started_at TEXT,
  completed_at TEXT,
  outcome TEXT CHECK (outcome IN ('success', 'failure', 'timeout'))
);

CREATE INDEX IF NOT EXISTS idx_factory_delegations_run_id ON factory_delegations(factory_run_id);
CREATE INDEX IF NOT EXISTS idx_factory_delegations_stage_active ON factory_delegations(stage, completed_at) WHERE completed_at IS NULL;

CREATE TABLE IF NOT EXISTS factory_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  factory_run_id INTEGER NOT NULL REFERENCES factory_runs(id) ON DELETE CASCADE,
  event_type TEXT NOT NULL,
  payload TEXT,
  occurred_at TEXT NOT NULL,
  processed_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_factory_events_run_occurred_at ON factory_events(factory_run_id, occurred_at);

INSERT OR IGNORE INTO factory_stages (lane_type, stage_name, sequence_order, max_active, auto_advance, retry_policy) VALUES
('generic', 'queued', 0, 10, 1, '{"max_retries": 0}'),
('generic', 'admitted', 1, 10, 1, '{"max_retries": 0}'),
('generic', 'specification', 2, 5, 1, '{"max_retries": 2, "backoff": "exponential"}'),
('generic', 'implementation_plan', 3, 5, 1, '{"max_retries": 2, "backoff": "exponential"}'),
('generic', 'implementation', 4, 3, 1, '{"max_retries": 3, "backoff": "exponential"}'),
('generic', 'verification', 5, 3, 1, '{"max_retries": 2, "backoff": "exponential"}'),
('generic', 'review', 6, 5, 1, '{"max_retries": 1}'),
('generic', 'pr_handoff', 7, 5, 1, '{"max_retries": 2}'),
('generic', 'green_check_wait', 8, 5, 1, '{"max_retries": 0}'),
('generic', 'merge', 9, 2, 1, '{"max_retries": 1}'),
('generic', 'closeout', 10, 10, 1, '{"max_retries": 0}');
