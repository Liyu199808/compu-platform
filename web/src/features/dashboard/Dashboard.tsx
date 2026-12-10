import { useCallback, useEffect, useRef, useState } from 'react'
import { Button } from '../../components/Button'
import { Dialog } from '../../components/Dialog'
import { useToast } from '../../components/Toast'
import { isAbortError } from '../../lib/api'
import {
  cancelTask,
  completeTask,
  formatClock,
  isTaskGoneError,
  isUnauthorizedError,
  maxNodeGpus,
  toUserMessage,
} from '../../lib/tasks'
import type { Task, TaskAction, TaskScope } from '../../lib/tasks'
import { useRealtimeNotifications } from '../../hooks/useRealtimeNotifications'
import { useAuth } from '../auth/AuthProvider'
import { KpiCards } from './KpiCards'
import { NodeCards } from './NodeCards'
import { SubmitTaskForm } from './SubmitTaskForm'
import { TaskDetailDrawer } from './TaskDetailDrawer'
import { TaskTable } from './TaskTable'
import { useDashboardData } from './useDashboardData'
import './dashboard.css'

export function Dashboard() {
  const { user } = useAuth()
  const { pushToast } = useToast()
  const isAdmin = user?.role === 'ADMIN'
  const [scope, setScope] = useState<TaskScope>('all')
  const dataScope: TaskScope = isAdmin ? scope : 'mine'

  const {
    tasks,
    nodes,
    cluster,
    counts,
    loading,
    refreshing,
    loadError,
    backgroundError,
    lastUpdatedAt,
    refresh,
    applyTaskUpdate,
  } = useDashboardData(dataScope)

  const [historyRefreshKey, setHistoryRefreshKey] = useState(0)
  const refreshAll = useCallback(() => {
    refresh()
    setHistoryRefreshKey((key) => key + 1)
  }, [refresh])

  // T7：SSE 事件触发快照重拉；到达 COMPLETED 时按快照 diff 提醒。
  useRealtimeNotifications({ tasks, snapshotVersion: lastUpdatedAt, onRefresh: refreshAll })

  const maxGpus = maxNodeGpus(nodes)

  const [pendingActions, setPendingActions] = useState<Record<string, TaskAction>>({})
  const pendingRef = useRef(new Set<string>())
  const actionControllersRef = useRef(new Map<string, AbortController>())
  const [selectedTaskId, setSelectedTaskId] = useState<string | null>(null)
  const [detailRefreshKey, setDetailRefreshKey] = useState(0)
  const [confirmCancel, setConfirmCancel] = useState<Task | null>(null)

  useEffect(() => {
    const controllers = actionControllersRef.current
    return () => {
      controllers.forEach((controller) => controller.abort())
      controllers.clear()
    }
  }, [])

  const performAction = useCallback(
    async (task: Task, action: TaskAction) => {
      if (pendingRef.current.has(task.id)) return
      pendingRef.current.add(task.id)
      setPendingActions((current) => ({ ...current, [task.id]: action }))

      const controller = new AbortController()
      actionControllersRef.current.set(task.id, controller)

      try {
        const updated =
          action === 'complete'
            ? await completeTask(task.id, controller.signal)
            : await cancelTask(task.id, controller.signal)
        applyTaskUpdate(updated)
        pushToast(action === 'complete' ? '任务已完成' : '任务已取消', 'success')
        if (selectedTaskId === task.id) setDetailRefreshKey((key) => key + 1)
        refreshAll()
      } catch (error) {
        if (isAbortError(error) || controller.signal.aborted || isUnauthorizedError(error)) return
        pushToast(toUserMessage(error), 'error')
        refreshAll()
        if (selectedTaskId === task.id) {
          if (isTaskGoneError(error)) {
            setSelectedTaskId(null)
          } else {
            setDetailRefreshKey((key) => key + 1)
          }
        }
      } finally {
        pendingRef.current.delete(task.id)
        actionControllersRef.current.delete(task.id)
        setPendingActions((current) => {
          const next = { ...current }
          delete next[task.id]
          return next
        })
      }
    },
    [applyTaskUpdate, pushToast, refreshAll, selectedTaskId],
  )

  // 取消是终止操作，先确认；完成保持一键，避免高频操作变繁琐。
  const handleAction = useCallback(
    (task: Task, action: TaskAction) => {
      if (action === 'cancel') {
        setConfirmCancel(task)
        return
      }
      void performAction(task, action)
    },
    [performAction],
  )

  const handleOpenTask = useCallback((taskId: string) => {
    setSelectedTaskId(taskId)
  }, [])

  const handleCloseDrawer = useCallback(() => {
    setSelectedTaskId(null)
  }, [])

  const initialLoading = loading && tasks.length === 0 && !loadError

  return (
    <section className="dashboard" aria-labelledby="dashboard-title">
      <header className="dash-header">
        <div>
          <p className="dash-eyebrow">Dashboard</p>
          <h2 className="dash-title" id="dashboard-title">
            仪表盘
          </h2>
          <p className="dash-muted">
            集群状态、排队与任务生命周期 ·{' '}
            {lastUpdatedAt === null ? '正在加载…' : `最后更新 ${formatClock(lastUpdatedAt)}`}
          </p>
        </div>
        <Button variant="secondary" onClick={refreshAll} loading={refreshing}>
          刷新
        </Button>
      </header>

      {initialLoading ? (
        <p className="dash-loading" role="status">
          正在加载仪表盘…
        </p>
      ) : loadError && tasks.length === 0 ? (
        <div className="dash-error" role="alert">
          <p>{loadError}</p>
          <Button onClick={refreshAll}>重试</Button>
        </div>
      ) : (
        <>
          {backgroundError && (
            <div className="dash-banner" role="status">
              刷新失败：{backgroundError}
            </div>
          )}

          <KpiCards cluster={cluster} />

          <section className="dash-section" aria-labelledby="dash-nodes-title">
            <div className="dash-section__head">
              <h3 className="dash-section__title" id="dash-nodes-title">
                节点
              </h3>
              <p className="dash-section__hint">集群资源与实时占用</p>
            </div>
            <NodeCards nodes={nodes} isAdmin={isAdmin} />
          </section>

          <section className="dash-section" aria-labelledby="dash-submit-title">
            <div className="dash-section__head">
              <h3 className="dash-section__title" id="dash-submit-title">
                提交任务
              </h3>
              <p className="dash-section__hint">提交后会立即尝试调度；留空时长需手动完成</p>
            </div>
            <SubmitTaskForm maxGpus={maxGpus} onSubmitted={refreshAll} />
          </section>

          <section className="dash-section" aria-labelledby="dash-tasks-title">
            <div className="dash-section__head">
              <h3 className="dash-section__title" id="dash-tasks-title">
                任务
              </h3>
              <p className="dash-section__hint">进行中实时刷新；历史支持搜索与排序</p>
            </div>
            <TaskTable
              tasks={tasks}
              counts={counts}
              isAdmin={isAdmin}
              scope={dataScope}
              onScopeChange={setScope}
              historyRefreshKey={historyRefreshKey}
              pendingActions={pendingActions}
              onOpenTask={handleOpenTask}
              onAction={handleAction}
            />
          </section>
        </>
      )}

      <TaskDetailDrawer
        taskId={selectedTaskId}
        refreshKey={detailRefreshKey}
        onClose={handleCloseDrawer}
      />

      <Dialog
        open={confirmCancel !== null}
        title="取消任务"
        onClose={() => setConfirmCancel(null)}
      >
        <p>
          确定取消任务「{confirmCancel?.name}」吗？取消后无法恢复。
        </p>
        <div className="dash-confirm-actions">
          <Button variant="secondary" onClick={() => setConfirmCancel(null)}>
            返回
          </Button>
          <Button
            className="dash-confirm-danger"
            onClick={() => {
              const task = confirmCancel
              setConfirmCancel(null)
              if (task) void performAction(task, 'cancel')
            }}
          >
            确认取消
          </Button>
        </div>
      </Dialog>
    </section>
  )
}
