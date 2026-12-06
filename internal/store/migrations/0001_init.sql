-- 0001_init：初始化平台全部数据表与索引。
-- schema_migrations 由迁移器先 bootstrap；此处使用 IF NOT EXISTS 保持幂等。
CREATE TABLE IF NOT EXISTS schema_migrations (
  version    INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE users (
  id            TEXT PRIMARY KEY,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL CHECK (role IN ('USER','ADMIN')),
  email         TEXT,
  email_notify  INTEGER NOT NULL DEFAULT 0,
  created_at    TEXT NOT NULL
);

CREATE TABLE sessions (
  token_hash   TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  last_seen_at TEXT NOT NULL
);
CREATE INDEX idx_sessions_user ON sessions(user_id);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);

CREATE TABLE nodes (
  name       TEXT PRIMARY KEY,
  total_gpus INTEGER NOT NULL CHECK (total_gpus >= 0),
  created_at TEXT NOT NULL
);

CREATE TABLE tasks (
  id           TEXT PRIMARY KEY,
  owner_id     TEXT NOT NULL REFERENCES users(id),
  name         TEXT NOT NULL,
  gpu_count    INTEGER NOT NULL CHECK (gpu_count > 0),
  status       TEXT NOT NULL CHECK (status IN ('QUEUED','RUNNING','COMPLETED','CANCELED')),
  node_name    TEXT REFERENCES nodes(name),
  duration_sec INTEGER,
  created_at   TEXT NOT NULL,
  started_at   TEXT,
  finished_at  TEXT,
  fail_reason  TEXT
);
CREATE INDEX idx_tasks_owner_status_created ON tasks(owner_id, status, created_at, id);
CREATE INDEX idx_tasks_status_created ON tasks(status, created_at, id);

CREATE TABLE task_events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id    TEXT NOT NULL REFERENCES tasks(id),
  actor_id   TEXT REFERENCES users(id),
  type       TEXT NOT NULL,
  detail     TEXT,
  created_at TEXT NOT NULL
);
CREATE INDEX idx_task_events_task ON task_events(task_id, id);
