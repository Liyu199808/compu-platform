import { useMemo, useState } from 'react'
import { filterTasks, sortTasks, TASK_TABS } from '../../lib/tasks'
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
  const [filter, setFilter] = useState<TaskFilter>('ACTIVE')
  const [direction, setDirection] = useState<SortDirection>('desc')

  const counts = useMemo(() => {
    const map = new Map<TaskFilter, number>()
    for (const tab of TASK_TABS) {
      map.set(tab.key, filterTasks(tasks, tab.key).length)
    }
    return map
  }, [tasks])

  const visibleTasks = sortTasks(filterTasks(tasks, filter), direction)
  const hasRunning = visibleTasks.some((task) => task.status === 'RUNNING')
  const now = useNowTick(hasRunning)
  const columnCount = isAdmin ? 9 : 8
  const showAllHint = visibleTasks.length === 0 && tasks.length > 0 && filter !== 'ALL'

  const sortTitle = direction === 'desc' ? '当前：最新在前，点击切换为最早在前' : '当前：最早在前，点击切换为最新在前'

  return (
    <div className="dash-table-block">
      <div className="dash-table-toolbar">
        <div className="dash-tabs" role="tablist" aria-label="任务状态筛选">
          {TASK_TABS.map((tab) => {
            const active = filter === tab.key
            return (
              <button
                key={tab.key}
                type="button"
                role="tab"
                aria-selected={active}
                className={active ? 'dash-tab dash-tab--active' : 'dash-tab'}
                onClick={() => setFilter(tab.key)}
              >
                {tab.label}
                <span className="dash-tab__count">{counts.get(tab.key) ?? 0}</span>
              </button>
            )
          })}
        </div>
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
                    : showAllHint
                      ? '当前标签没有任务，切换到「全部」查看历史。'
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
