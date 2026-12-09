-- 0003_task_scale_indexes：任务历史分页所需的排序索引。
-- 注意：不建 (node_name, status) 索引。实测在 50 万行任务下，
-- 它会让 ListRunningTaskNamesByNode 从 status 索引改为按 node_name 扫全表，
-- 而节点聚合只快约 10%，整体是负收益。
CREATE INDEX IF NOT EXISTS idx_tasks_created ON tasks(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_tasks_owner_created ON tasks(owner_id, created_at DESC, id DESC);

-- 快照的“最近终态”按完成时间选取；部分表达式索引避免每次轮询排序全部历史。
CREATE INDEX IF NOT EXISTS idx_tasks_terminal_finished
  ON tasks(COALESCE(finished_at, created_at) DESC, id DESC)
  WHERE status IN ('COMPLETED', 'CANCELED');
CREATE INDEX IF NOT EXISTS idx_tasks_owner_terminal_finished
  ON tasks(owner_id, COALESCE(finished_at, created_at) DESC, id DESC)
  WHERE status IN ('COMPLETED', 'CANCELED');
