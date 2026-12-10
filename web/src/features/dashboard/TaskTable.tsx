import { useEffect, useMemo, useState } from 'react'
import { Button } from '../../components/Button'
import {
  countForFilter,
  defaultSortDirection,
  filterTasks,
  filterTasksBySearch,
  isHistoryFilter,
  sortTasksBy,
  TASK_TABS,
} from '../../lib/tasks'
import type {
  SortDirection,
  Task,
  TaskAction,
  TaskCounts,
  TaskFilter,
  TaskScope,
  TaskSortKey,
} from '../../lib/tasks'
import { TaskRow } from './TaskRow'
import { useTaskHistory } from './useTaskHistory'
import { useNowTick } from './useNowTick'

interface TaskTableProps {
  tasks: Task[]
  counts: TaskCounts | null
  isAdmin: boolean
  scope: TaskScope
  onScopeChange: (scope: TaskScope) => void
  historyRefreshKey: number
  pendingActions: Record<string, TaskAction>
  onOpenTask: (taskId: string) => void
  onAction: (task: Task, action: TaskAction) => void
}

interface SortHeaderProps {
  label: string
  sortKey: TaskSortKey
  activeKey: TaskSortKey
  direction: SortDirection
  onSort: (key: TaskSortKey) => void
}

function SortHeader({ label, sortKey, activeKey, direction, onSort }: SortHeaderProps) {
  const active = sortKey === activeKey
  const ariaSort = active ? (direction === 'asc' ? 'ascending' : 'descending') : 'none'
  return (
    <th scope="col" aria-sort={ariaSort}>
      <button
        type="button"
        className="dash-sort-btn"
        onClick={() => onSort(sortKey)}
        title={`按${label}排序`}
      >
        {label}
        <span aria-hidden="true">{active ? (direction === 'asc' ? ' ↑' : ' ↓') : ''}</span>
      </button>
    </th>
  )
}

export function TaskTable({
  tasks,
  counts,
  isAdmin,
  scope,
  onScopeChange,
  historyRefreshKey,
  pendingActions,
  onOpenTask,
  onAction,
}: TaskTableProps) {
  const [filter, setFilter] = useState<TaskFilter>('ACTIVE')
  const [search, setSearch] = useState('')
  const [sortKey, setSortKey] = useState<TaskSortKey>('created_at')
  const [direction, setDirection] = useState<SortDirection>('desc')
  const [pageNumber, setPageNumber] = useState(1)

  const historyMode = isHistoryFilter(filter)
  const history = useTaskHistory({
    enabled: historyMode,
    scope,
    filter,
    search,
    sort: sortKey,
    direction,
    pageNumber,
    refreshKey: historyRefreshKey,
  })

  useEffect(() => {
    setPageNumber(1)
  }, [filter, search, sortKey, direction, scope])

  useEffect(() => {
    if (historyMode && history.data && pageNumber > history.totalPages) {
      setPageNumber(history.totalPages)
    }
  }, [historyMode, history.data, history.totalPages, pageNumber])

  const tabCounts = useMemo(() => {
    const map = new Map<TaskFilter, number>()
    for (const tab of TASK_TABS) {
      map.set(tab.key, counts ? countForFilter(counts, tab.key) : filterTasks(tasks, tab.key).length)
    }
    return map
  }, [counts, tasks])

  const activeTasks = useMemo(
    () =>
      sortTasksBy(filterTasksBySearch(filterTasks(tasks, filter), search, isAdmin), {
        key: sortKey,
        direction,
      }),
    [tasks, filter, search, isAdmin, sortKey, direction],
  )

  const visibleTasks = historyMode ? (history.data?.tasks ?? []) : activeTasks
  const total = historyMode
    ? (history.data?.total ?? 0)
    : search.trim()
      ? activeTasks.length
      : counts
        ? countForFilter(counts, filter)
        : activeTasks.length
  const hasRunning = visibleTasks.some((task) => task.status === 'RUNNING')
  const now = useNowTick(hasRunning)
  const columnCount = isAdmin ? 9 : 8
  const showAllHint = !historyMode && visibleTasks.length === 0 && tasks.length > 0 && filter !== 'ALL'

  function handleSort(key: TaskSortKey) {
    if (key === sortKey) {
      setDirection((current) => (current === 'desc' ? 'asc' : 'desc'))
      return
    }
    setSortKey(key)
    setDirection(defaultSortDirection(key))
  }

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
                <span className="dash-tab__count">{tabCounts.get(tab.key) ?? 0}</span>
              </button>
            )
          })}
        </div>

        <div className="dash-table-controls">
          <label className="dash-search">
            <span className="dash-visually-hidden">搜索任务</span>
            <input
              type="search"
              className="field__input"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder={isAdmin ? '搜索任务名或提交人' : '搜索任务名'}
              autoComplete="off"
            />
          </label>
          {isAdmin && (
            <div className="dash-scope-toggle" role="group" aria-label="任务范围">
              <button
                type="button"
                className={scope === 'mine' ? 'dash-scope-btn dash-scope-btn--active' : 'dash-scope-btn'}
                aria-pressed={scope === 'mine'}
                onClick={() => onScopeChange('mine')}
              >
                我的任务
              </button>
              <button
                type="button"
                className={scope === 'all' ? 'dash-scope-btn dash-scope-btn--active' : 'dash-scope-btn'}
                aria-pressed={scope === 'all'}
                onClick={() => onScopeChange('all')}
              >
                全部任务
              </button>
            </div>
          )}
        </div>
      </div>

      <p className="dash-muted">
        共 {total} 个任务
        {historyMode && history.loading ? ' · 正在加载…' : ''}
      </p>

      {historyMode && history.error && (
        <div className="dash-banner" role="alert">
          加载历史任务失败：{history.error}
          <Button variant="secondary" onClick={history.reload}>
            重试
          </Button>
        </div>
      )}

      <div className="dash-table-wrap">
        <table className="dash-table">
          <caption className="dash-visually-hidden">任务列表</caption>
          <thead>
            <tr>
              <th scope="col">任务名</th>
              {isAdmin && <th scope="col">提交人</th>}
              <SortHeader
                label="GPU"
                sortKey="gpu_count"
                activeKey={sortKey}
                direction={direction}
                onSort={handleSort}
              />
              <th scope="col">状态</th>
              <SortHeader
                label="节点"
                sortKey="node_name"
                activeKey={sortKey}
                direction={direction}
                onSort={handleSort}
              />
              <SortHeader
                label="提交时间"
                sortKey="created_at"
                activeKey={sortKey}
                direction={direction}
                onSort={handleSort}
              />
              <th scope="col">运行时长</th>
              <th scope="col">进度</th>
              <th scope="col">操作</th>
            </tr>
          </thead>
          <tbody>
            {visibleTasks.length === 0 ? (
              <tr>
                <td className="dash-empty" colSpan={columnCount}>
                  {historyMode && history.loading
                    ? '正在加载历史任务…'
                    : tasks.length === 0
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

      {historyMode && (
        <div className="dash-pagination">
          <span className="dash-muted">
            第 {pageNumber} / {history.totalPages} 页
          </span>
          <div className="dash-pagination__actions">
            <Button
              variant="secondary"
              onClick={() => setPageNumber((value) => Math.max(1, value - 1))}
              disabled={pageNumber <= 1 || history.loading}
            >
              上一页
            </Button>
            <Button
              variant="secondary"
              onClick={() => setPageNumber((value) => Math.min(history.totalPages, value + 1))}
              disabled={pageNumber >= history.totalPages || history.loading}
            >
              下一页
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}
