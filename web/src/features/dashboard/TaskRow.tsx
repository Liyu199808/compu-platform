import { Button } from '../../components/Button'
import {
  canCancel,
  canComplete,
  formatDateTime,
  formatDuration,
  isTerminal,
  queuePositionText,
  statusTone,
  taskProgress,
  taskRuntimeSeconds,
} from '../../lib/tasks'
import type { Task, TaskAction } from '../../lib/tasks'
import { ProgressBar } from './ProgressBar'
import { StatusBadge } from './StatusBadge'

interface TaskRowProps {
  task: Task
  isAdmin: boolean
  now: number
  pendingAction?: TaskAction
  onOpen: (taskId: string) => void
  onAction: (task: Task, action: TaskAction) => void
}

export function TaskRow({ task, isAdmin, now, pendingAction, onOpen, onAction }: TaskRowProps) {
  const runtime = taskRuntimeSeconds(task, now)
  const progress = taskProgress(task, now)
  const busy = pendingAction !== undefined

  let runtimeText: string
  if (task.status === 'RUNNING') {
    runtimeText = runtime === null ? '—' : `已运行 ${formatDuration(runtime)}`
  } else if (task.status === 'QUEUED') {
    const position = queuePositionText(task)
    runtimeText = position ? `排队中 · ${position}` : '排队中'
  } else {
    runtimeText = formatDuration(runtime)
  }

  const note = progressNote(task, progress)

  return (
    <tr>
      <td>
        <button
          type="button"
          className="dash-name-btn"
          onClick={() => onOpen(task.id)}
          title={task.name}
          aria-haspopup="dialog"
        >
          {task.name}
        </button>
      </td>
      {isAdmin && (
        <td>
          <span className="dash-owner" title={task.owner_id}>
            {task.owner_username ?? task.owner_id}
          </span>
        </td>
      )}
      <td>{task.gpu_count}</td>
      <td>
        <StatusBadge status={task.status} />
      </td>
      <td>{task.node_name ?? <span className="dash-muted">—</span>}</td>
      <td>
        <time dateTime={task.created_at} title={task.created_at}>
          {formatDateTime(task.created_at)}
        </time>
      </td>
      <td>{runtimeText}</td>
      <td>
        <div className="dash-progress-cell">
          <ProgressBar
            value={progress}
            tone={statusTone(task.status)}
            label={`${task.name} 进度`}
            showText
          />
          {note && (
            <span className="dash-progress-note" title={task.queue_reason ?? undefined}>
              {note}
            </span>
          )}
        </div>
      </td>
      <td>
        <div className="dash-actions">
          {canComplete(task.status) && (
            <Button
              variant="ghost"
              className="dash-btn-sm dash-action dash-action--complete"
              loading={pendingAction === 'complete'}
              disabled={busy}
              onClick={() => onAction(task, 'complete')}
              aria-label={`完成任务 ${task.name}`}
            >
              完成
            </Button>
          )}
          {canCancel(task.status) && (
            <Button
              variant="ghost"
              className="dash-btn-sm dash-action dash-action--cancel"
              loading={pendingAction === 'cancel'}
              disabled={busy}
              onClick={() => onAction(task, 'cancel')}
              aria-label={`取消任务 ${task.name}`}
            >
              取消
            </Button>
          )}
          {isTerminal(task.status) && <span className="dash-muted">—</span>}
        </div>
      </td>
    </tr>
  )
}

function progressNote(task: Task, progress: number | null): string | null {
  if (task.status === 'QUEUED') return task.queue_reason ?? '等待调度'
  if (progress === null) return null
  if (task.status === 'RUNNING' && progress >= 1) return '等待完成'
  return null
}
