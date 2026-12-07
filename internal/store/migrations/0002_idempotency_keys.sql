-- 0002_idempotency_keys：提交幂等键。
-- (owner_id, key) 唯一；task_id 与任务同事务写入，重放时直接返回原任务。
CREATE TABLE IF NOT EXISTS idempotency_keys (
  owner_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  key          TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  created_at   TEXT NOT NULL,
  PRIMARY KEY (owner_id, key)
);
CREATE INDEX IF NOT EXISTS idx_idempotency_created ON idempotency_keys(created_at);
