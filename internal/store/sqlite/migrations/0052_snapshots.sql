CREATE TABLE IF NOT EXISTS snapshots (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_key TEXT NOT NULL UNIQUE,
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  initiative_id INTEGER REFERENCES initiatives(id) ON DELETE SET NULL,
  scope TEXT NOT NULL,
  scope_key TEXT NOT NULL DEFAULT '',
  object_type TEXT NOT NULL,
  object_id INTEGER NOT NULL,
  object_key TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('automatic', 'manual')),
  triggered_by TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
  summary TEXT NOT NULL DEFAULT '',
  captured_at TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_snapshots_scope ON snapshots(scope, scope_key);
CREATE INDEX IF NOT EXISTS idx_snapshots_object ON snapshots(object_type, object_id);
CREATE INDEX IF NOT EXISTS idx_snapshots_captured_at ON snapshots(captured_at);
CREATE INDEX IF NOT EXISTS idx_snapshots_workspace_initiative ON snapshots(workspace_id, initiative_id, captured_at);

CREATE TABLE IF NOT EXISTS snapshot_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_id INTEGER NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
  event_type TEXT NOT NULL CHECK (event_type IN ('state_captured', 'decision_recorded', 'context_attached', 'annotation_added', 'milestone_marked')),
  actor TEXT NOT NULL,
  payload_json TEXT NOT NULL DEFAULT '{}',
  occurred_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_snapshot_events_snapshot ON snapshot_events(snapshot_id, occurred_at);

CREATE TABLE IF NOT EXISTS snapshot_states (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_id INTEGER NOT NULL UNIQUE REFERENCES snapshots(id) ON DELETE CASCADE,
  state_json TEXT NOT NULL,
  state_hash TEXT NOT NULL,
  captured_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS snapshot_decisions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_id INTEGER NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
  decision_type TEXT NOT NULL,
  outcome TEXT NOT NULL,
  reasoning TEXT NOT NULL DEFAULT '',
  actor TEXT NOT NULL,
  decided_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_snapshot_decisions_snapshot ON snapshot_decisions(snapshot_id, decided_at);

CREATE TABLE IF NOT EXISTS snapshot_annotations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  snapshot_id INTEGER NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
  annotation_type TEXT NOT NULL CHECK (annotation_type IN ('note', 'tag', 'milestone')),
  content TEXT NOT NULL,
  actor TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_snapshot_annotations_snapshot ON snapshot_annotations(snapshot_id);

CREATE VIRTUAL TABLE IF NOT EXISTS snapshot_search USING fts5(
  content,
  snapshot_id UNINDEXED,
  tokenize='porter'
);
