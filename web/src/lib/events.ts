import { TASK_STATUSES } from './tasks'
import type { TaskStatus } from './tasks'

/** T6/DESIGN §7.2：SSE 事件与 payload 形状。 */
export const EVENTS_PATH = '/api/events'

export interface TaskUpdatedPayload {
  id: string
  name: string
  gpu_count: number
  status: TaskStatus
  node_name: string | null
  owner_id: string
}

export interface ClusterUpdatedPayload {
  queued: number
  running: number
  used_gpus: number
  total_gpus: number
}

/**
 * 事件类型始终保留；payload 解析失败时为 null。
 * 调用方据此仍然触发快照重拉（fail-open），只是不做额外处理。
 */
export type RealtimeEvent =
  | { type: 'task.updated'; payload: TaskUpdatedPayload | null }
  | { type: 'cluster.updated'; payload: ClusterUpdatedPayload | null }

export interface EventStreamHandlers {
  onEvent: (event: RealtimeEvent) => void
  onOpen?: () => void
  onError?: (info: { readyState: number }) => void
}

export interface EventStreamHandle {
  close: () => void
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function isTaskStatus(value: unknown): value is TaskStatus {
  return typeof value === 'string' && (TASK_STATUSES as readonly string[]).includes(value)
}

function isFiniteNumber(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value)
}

export function parseTaskUpdated(raw: string): TaskUpdatedPayload | null {
  let data: unknown
  try {
    data = JSON.parse(raw)
  } catch {
    return null
  }
  if (!isRecord(data)) return null

  const { id, name, gpu_count, status, node_name, owner_id } = data
  if (
    typeof id !== 'string' ||
    typeof name !== 'string' ||
    !isFiniteNumber(gpu_count) ||
    !isTaskStatus(status) ||
    !(typeof node_name === 'string' || node_name === null) ||
    typeof owner_id !== 'string'
  ) {
    return null
  }

  return { id, name, gpu_count, status, node_name, owner_id }
}

export function parseClusterUpdated(raw: string): ClusterUpdatedPayload | null {
  let data: unknown
  try {
    data = JSON.parse(raw)
  } catch {
    return null
  }
  if (!isRecord(data)) return null

  const { queued, running, used_gpus, total_gpus } = data
  if (
    !isFiniteNumber(queued) ||
    !isFiniteNumber(running) ||
    !isFiniteNumber(used_gpus) ||
    !isFiniteNumber(total_gpus)
  ) {
    return null
  }

  return { queued, running, used_gpus, total_gpus }
}

/**
 * 打开同源 SSE 连接。断线重连由 EventSource 原生负责；
 * 返回的 close 只关闭本连接，不注册任何定时器。
 */
export function openEventStream(handlers: EventStreamHandlers): EventStreamHandle {
  if (typeof EventSource === 'undefined') {
    return { close: () => {} }
  }

  let source: EventSource
  try {
    source = new EventSource(EVENTS_PATH)
  } catch {
    return { close: () => {} }
  }

  const handleTask = (event: Event) => {
    const payload = parseTaskUpdated((event as MessageEvent<string>).data)
    if (payload === null) {
      console.warn('忽略无法解析的 task.updated 事件')
    }
    handlers.onEvent({ type: 'task.updated', payload })
  }

  const handleCluster = (event: Event) => {
    const payload = parseClusterUpdated((event as MessageEvent<string>).data)
    if (payload === null) {
      console.warn('忽略无法解析的 cluster.updated 事件')
    }
    handlers.onEvent({ type: 'cluster.updated', payload })
  }

  source.addEventListener('task.updated', handleTask)
  source.addEventListener('cluster.updated', handleCluster)
  source.onopen = () => {
    handlers.onOpen?.()
  }
  source.onerror = () => {
    handlers.onError?.({ readyState: source.readyState })
  }

  let closed = false
  return {
    close: () => {
      if (closed) return
      closed = true
      source.removeEventListener('task.updated', handleTask)
      source.removeEventListener('cluster.updated', handleCluster)
      source.onopen = null
      source.onerror = null
      source.close()
    },
  }
}
