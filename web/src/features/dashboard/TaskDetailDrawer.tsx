import { useEffect, useRef } from 'react'
import { Button } from '../../components/Button'
import {
  eventActorLabel,
  eventTypeLabel,
  formatDateTime,
  formatDuration,
} from '../../lib/tasks'
import type { Task } from '../../lib/tasks'
import { StatusBadge } from './StatusBadge'
import { useTaskDetail } from './useTaskDetail'

interface TaskDetailDrawerProps {
  taskId: string | null
  /** 操作成功/失败后递增，触发同一任务重新拉取。 */
  refreshKey: number
  onClose: () => void
}

export function TaskDetailDrawer({ taskId, refreshKey, onClose }: TaskDetailDrawerProps) {
  const { task, loading, error, reload } = useTaskDetail(taskId, refreshKey)
  const panelRef = useRef<HTMLElement | null>(null)
  const closeButtonRef = useRef<HTMLButtonElement | null>(null)
  const previousFocusRef = useRef<HTMLElement | null>(null)

  useEffect(() => {
    if (!taskId) return

    previousFocusRef.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null
    closeButtonRef.current?.focus()

    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault()
        onClose()
        return
      }
      if (event.key !== 'Tab') return

      const panel = panelRef.current
      if (!panel) return
      const focusables = panel.querySelectorAll<HTMLElement>(
        'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
      )
      if (focusables.length === 0) {
        event.preventDefault()
        panel.focus()
        return
      }

      const first = focusables[0]
      const last = focusables[focusables.length - 1]
      const active = document.activeElement
      if (event.shiftKey) {
        if (active === first || !panel.contains(active)) {
          event.preventDefault()
          last.focus()
        }
      } else if (active === last) {
        event.preventDefault()
        first.focus()
      }
    }

    document.addEventListener('keydown', handleKeyDown)
    return () => {
      document.removeEventListener('keydown', handleKeyDown)
      document.body.style.overflow = previousOverflow
      const previous = previousFocusRef.current
      if (previous && document.contains(previous)) previous.focus()
    }
  }, [taskId, onClose])

  if (!taskId) return null

  return (
    <div
      className="dash-drawer-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) onClose()
      }}
    >
      <aside
        className="dash-drawer"
        role="dialog"
        aria-modal="true"
        aria-labelledby="task-detail-title"
        ref={panelRef}
        tabIndex={-1}
      >
        <header className="dash-drawer__head">
          <h2 className="dash-drawer__title" id="task-detail-title">
            {task?.name ?? '任务详情'}
          </h2>
          <button
            type="button"
            className="dash-drawer__close"
            ref={closeButtonRef}
            onClick={onClose}
            aria-label="关闭任务详情"
          >
            ×
          </button>
        </header>

        <div className="dash-drawer__body">
          {error && (
            <div className="dash-error" role="alert">
              <p>{error}</p>
              <Button variant="secondary" onClick={reload}>
                重试
              </Button>
            </div>
          )}

          {task ? (
            <TaskDetailContent task={task} />
          ) : loading ? (
            <p className="dash-muted" role="status">
              加载中…
            </p>
          ) : (
            !error && <p className="dash-muted">暂无数据。</p>
          )}
        </div>
      </aside>
    </div>
  )
}

function TaskDetailContent({ task }: { task: Task }) {
  return (
    <>
      <div className="dash-detail-status">
        <StatusBadge status={task.status} />
        <code className="dash-detail-id" title={task.id}>
          {task.id}
        </code>
      </div>

      <dl className="dash-meta">
        <div>
          <dt>提交人</dt>
          <dd title={task.owner_id}>{task.owner_username ?? task.owner_id}</dd>
        </div>
        <div>
          <dt>GPU 数量</dt>
          <dd>{task.gpu_count}</dd>
        </div>
        <div>
          <dt>节点</dt>
          <dd>{task.node_name ?? '—'}</dd>
        </div>
        <div>
          <dt>运行时长</dt>
          <dd>
            {task.duration_sec === null
              ? '未设置（需手动完成）'
              : formatDuration(task.duration_sec)}
          </dd>
        </div>
        <div>
          <dt>提交时间</dt>
          <dd title={task.created_at}>{formatDateTime(task.created_at)}</dd>
        </div>
        <div>
          <dt>开始时间</dt>
          <dd title={task.started_at ?? undefined}>{formatDateTime(task.started_at)}</dd>
        </div>
        <div>
          <dt>结束时间</dt>
          <dd title={task.finished_at ?? undefined}>{formatDateTime(task.finished_at)}</dd>
        </div>
        {task.fail_reason && (
          <div>
            <dt>失败原因</dt>
            <dd className="dash-danger-text">{task.fail_reason}</dd>
          </div>
        )}
      </dl>

      <section className="dash-events-section" aria-labelledby="task-events-title">
        <h3 className="dash-events-section__title" id="task-events-title">
          事件时间线
        </h3>
        {task.events && task.events.length > 0 ? (
          <ol className="dash-events">
            {task.events.map((event) => (
              <li className="dash-event" key={event.id}>
                <div className="dash-event__head">
                  <span className="dash-event__type">{eventTypeLabel(event.type)}</span>
                  <span className="dash-muted">{formatDateTime(event.created_at)}</span>
                </div>
                <div className="dash-event__body">
                  <span className="dash-event__actor">{eventActorLabel(event)}</span>
                  <span>{event.detail}</span>
                </div>
              </li>
            ))}
          </ol>
        ) : (
          <p className="dash-muted">暂无事件。</p>
        )}
      </section>
    </>
  )
}
