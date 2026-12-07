import { useState } from 'react'
import {
  filterTasks,
  sortTasks,
  statusLabel,
  TASK_STATUSES,
} from '../../lib/tasks'
import type { SortDirection, Task, TaskAction, TaskFilter } from '../../lib/tasks'
import { TaskRow } from './TaskRow'
import { useNowTick } from './useNowTick'

interface TaskTableProps {
  tasks: Task[]
  isAdmin: boolean
  pendingActions: Record<string, TaskAction>
  onOpenTask: (taskId: string) => void
  onAction: (task: Task, action: TaskAction) => void
}

export function TaskTable({
  tasks,
  isAdmin,
  pendingActions,
  onOpenTask,
  onAction,
}: TaskTableProps) {
  const [filter, setFilter] = useState<TaskFilter>('ALL')
  const [direction, setDirection] = useState<SortDirection>('desc')

  const visibleTasks = sortTasks(filterTasks(tasks, filter), direction)
  const hasRunning = visibleTasks.some((task) => task.status === 'RUNNING')
  const now = useNowTick(hasRunning)
  const columnCount = isAdmin ? 9 : 8

  const sortTitle = direction === 'desc' ? '当前：最新在前，点击切换为最早在前' : '当前：最早在前，点击切换为最新在前'

  return (
    <div className="dash-table-block">
      <div className="dash-table-toolbar">
        <label className="dash-filter">
          <span className="dash-filter__label">状态筛选</span>
          <select
            className="dash-select"
            value={filter}
            onChange={(event) => setFilter(event.target.value as TaskFilter)}
          >
            <option value="ALL">全部</option>
            {TASK_STATUSES.map((status) => (
              <option value={status} key={status}>
                {statusLabel(status)}
              </option>
            ))}
          </select>
        </label>
        <span className="dash-muted">共 {visibleTasks.length} 个任务</span>
      </div>

      <div className="dash-table-wrap">
        <table className="dash-table">
          <caption className="dash-visually-hidden">任务列表</caption>
          <thead>
            <tr>
              <th scope="col">任务名</th>
              {isAdmin && <th scope="col">提交人</th>}
              <th scope="col">GPU</th>
              <th scope="col">状态</th>
              <th scope="col">节点</th>
              <th
                scope="col"
                aria-sort={direction === 'desc' ? 'descending' : 'ascending'}
              >
                <button
                  type="button"
                  className="dash-sort-btn"
                  onClick={() =>
                    setDirection((current) => (current === 'desc' ? 'asc' : 'desc'))
                  }
                  title={sortTitle}
                >
                  提交时间 {direction === 'desc' ? '↓' : '↑'}
                </button>
              </th>
              <th scope="col">运行时长</th>
              <th scope="col">进度</th>
              <th scope="col">操作</th>
            </tr>
          </thead>
          <tbody>
            {visibleTasks.length === 0 ? (
              <tr>
                <td className="dash-empty" colSpan={columnCount}>
                  {tasks.length === 0
                    ? '还没有任务，先在上方提交一个。'
                    : '没有符合筛选条件的任务。'}
                </td>
              </tr>
            ) : (
              visibleTasks.map((task) => (
                <TaskRow
                  key={task.id}
                  task={task}
                  isAdmin={isAdmin}
                  now={now}
                  pendingAction={pendingActions[task.id]}
                  onOpen={onOpenTask}
                  onAction={onAction}
                />
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  )
}
