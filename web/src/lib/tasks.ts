import { ApiError, describeApiError, request, toErrorMessage } from './api'

// ---------- 领域类型（DESIGN §7.2 / internal/api/routes_task.go） ----------

export type TaskStatus = 'QUEUED' | 'RUNNING' | 'COMPLETED' | 'CANCELED'
/** ACTIVE = QUEUED + RUNNING；ALL = 全部。 */
export type TaskFilter = TaskStatus | 'ACTIVE' | 'ALL'
export type SortDirection = 'desc' | 'asc'
export type TaskAction = 'complete' | 'cancel'
export type TaskScope = 'mine' | 'all'
export type TaskSortKey = 'created_at' | 'gpu_count' | 'node_name'
/** 与 components/Badge.tsx 的 BadgeTone 字面量保持一致（该类型未导出）。 */
export type StatusTone = 'neutral' | 'info' | 'success' | 'warning' | 'danger'

export interface TaskEvent {
  id: number
  actor_id: string | null
  actor_username?: string
  type: string
  detail: string
  created_at: string
}

export interface Task {
  id: string
  owner_id: string
  owner_username?: string
  name: string
  gpu_count: number
  status: TaskStatus
  node_name: string | null
  duration_sec: number | null
  created_at: string
  started_at: string | null
  finished_at: string | null
  fail_reason: string | null
  events?: TaskEvent[]
  /** 仅 QUEUED 任务下发：全局 FIFO 队位（1-based）。 */
  queue_position?: number
  /** 仅 QUEUED 任务下发：等待空闲 GPU / 等待队头等。 */
  queue_reason?: string
  /** 仅 QUEUED 任务下发：受保护的节点。 */
  queue_reserved_nodes?: string[]
  /** 仅 QUEUED 任务下发：距离可运行还差几张卡。 */
  queue_shortfall?: number
}

export interface TaskCounts {
  queued: number
  running: number
  completed: number
  canceled: number
  total: number
}

export interface TaskPage {
  tasks: Task[]
  total: number
  limit: number
  offset: number
}

export interface TaskHistoryQuery {
  status: TaskFilter
  scope: TaskScope
  q?: string
  limit?: number
  offset?: number
  sort?: TaskSortKey
  order?: SortDirection
}

/** 节点视图；命名避免与 DOM 的 Node 冲突。 */
export interface ClusterNode {
  name: string
  total_gpus: number
  used_gpus: number
  free_gpus: number
  running_task_cnt: number
  /** 仅管理员下发（omitempty）。 */
  running_tasks?: string[]
}

export interface Cluster {
  total_gpus: number
  used_gpus: number
  free_gpus: number
  queued: number
  running: number
}

export interface CreateTaskInput {
  name: string
  gpu_count: number
  duration_sec?: number
}

export const TASK_STATUSES: readonly TaskStatus[] = [
  'QUEUED',
  'RUNNING',
  'COMPLETED',
  'CANCELED',
]

export interface TaskTab {
  key: TaskFilter
  label: string
}

/** 任务表状态标签页；默认第一个“进行中”。 */
export const TASK_TABS: readonly TaskTab[] = [
  { key: 'ACTIVE', label: '进行中' },
  { key: 'QUEUED', label: '排队中' },
  { key: 'RUNNING', label: '运行中' },
  { key: 'COMPLETED', label: '已完成' },
  { key: 'CANCELED', label: '已取消' },
  { key: 'ALL', label: '全部' },
]

const STATUS_LABELS: Record<TaskStatus, string> = {
  QUEUED: '排队中',
  RUNNING: '运行中',
  COMPLETED: '已完成',
  CANCELED: '已取消',
}

const STATUS_TONES: Record<TaskStatus, StatusTone> = {
  QUEUED: 'warning',
  RUNNING: 'info',
  COMPLETED: 'success',
  CANCELED: 'neutral',
}

// ---------- 任务接口（DESIGN §7.2） ----------

/** 仪表盘快照：全部 active + 最近终态任务。 */
export function getTaskSnapshot(scope: TaskScope, signal?: AbortSignal): Promise<Task[]> {
  const query = `?scope=${encodeURIComponent(scope)}`
  return request<{ tasks: Task[] }>(`/api/tasks${query}` as const, { signal }).then(
    (body) => body.tasks ?? [],
  )
}

/** 各状态任务数；与快照使用同一 scope。 */
export function getTaskSummary(scope: TaskScope, signal?: AbortSignal): Promise<TaskCounts> {
  const query = `?scope=${encodeURIComponent(scope)}`
  return request<TaskCounts>(`/api/tasks/summary${query}` as const, { signal })
}

/** 历史任务分页 + 搜索 + 排序。 */
export function getTaskHistory(
  query: TaskHistoryQuery,
  signal?: AbortSignal,
): Promise<TaskPage> {
  const params = new URLSearchParams({
    status: query.status,
    scope: query.scope,
  })
  if (query.q?.trim()) params.set('q', query.q.trim())
  if (query.limit !== undefined) params.set('limit', String(query.limit))
  if (query.offset !== undefined) params.set('offset', String(query.offset))
  if (query.sort) params.set('sort', query.sort)
  if (query.order) params.set('order', query.order)

  return request<TaskPage>(`/api/tasks/history?${params.toString()}` as const, { signal })
}

export function getTask(id: string, signal?: AbortSignal): Promise<Task> {
  return request<Task>(`/api/tasks/${encodeURIComponent(id)}` as const, { signal })
}

export function createTask(
  input: CreateTaskInput,
  idempotencyKey?: string,
  signal?: AbortSignal,
): Promise<Task> {
  return request<Task>('/api/tasks', {
    method: 'POST',
    body: input,
    signal,
    headers: idempotencyKey ? { 'Idempotency-Key': idempotencyKey } : undefined,
  })
}

/** 生成一次逻辑提交的幂等键；重试时复用，新的提交意图重新生成。 */
export function newIdempotencyKey(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  const bytes = new Uint8Array(16)
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes)
  } else {
    for (let i = 0; i < bytes.length; i += 1) {
      bytes[i] = Math.floor(Math.random() * 256)
    }
  }
  return Array.from(bytes, (value) => value.toString(16).padStart(2, '0')).join('')
}

/** 空对象确保请求带 JSON Content-Type，满足后端 CSRFGuard。 */
export function completeTask(id: string, signal?: AbortSignal): Promise<Task> {
  return request<Task>(`/api/tasks/${encodeURIComponent(id)}/complete` as const, {
    method: 'POST',
    body: {},
    signal,
  })
}

export function cancelTask(id: string, signal?: AbortSignal): Promise<Task> {
  return request<Task>(`/api/tasks/${encodeURIComponent(id)}/cancel` as const, {
    method: 'POST',
    body: {},
    signal,
  })
}

export function listNodes(signal?: AbortSignal): Promise<ClusterNode[]> {
  return request<{ nodes: ClusterNode[] }>('/api/nodes', { signal }).then(
    (body) => body.nodes ?? [],
  )
}

export function getCluster(signal?: AbortSignal): Promise<Cluster> {
  return request<Cluster>('/api/cluster', { signal })
}

// ---------- 状态与展示 ----------

export function statusLabel(status: TaskStatus): string {
  return STATUS_LABELS[status]
}

export function statusTone(status: TaskStatus): StatusTone {
  return STATUS_TONES[status]
}

export function isTerminal(status: TaskStatus): boolean {
  return status === 'COMPLETED' || status === 'CANCELED'
}

export function canComplete(status: TaskStatus): boolean {
  return status === 'RUNNING'
}

export function canCancel(status: TaskStatus): boolean {
  return status === 'QUEUED' || status === 'RUNNING'
}

const DATE_TIME_FORMATTER = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})

const CLOCK_FORMATTER = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})

/** RFC3339（UTC）→ 毫秒时间戳；null / 非法值返回 null。 */
export function parseApiTime(value: string | null): number | null {
  if (!value) return null
  const ms = Date.parse(value)
  return Number.isNaN(ms) ? null : ms
}

export function formatDateTime(value: string | null): string {
  const ms = parseApiTime(value)
  return ms === null ? '—' : DATE_TIME_FORMATTER.format(ms)
}

export function formatClock(ms: number): string {
  return CLOCK_FORMATTER.format(ms)
}

export function formatDuration(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) return '—'
  const total = Math.max(0, Math.floor(seconds))
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  const secs = total % 60
  const pad = (value: number) => String(value).padStart(2, '0')
  if (hours > 0) return `${hours} 小时 ${pad(minutes)} 分`
  if (minutes > 0) return `${minutes} 分 ${pad(secs)} 秒`
  return `${secs} 秒`
}

/** RUNNING 用本地时钟滚动；终态用 finished−started；其余返回 null。 */
export function taskRuntimeSeconds(task: Task, nowMs: number): number | null {
  const started = parseApiTime(task.started_at)
  if (started === null) return null
  if (task.status === 'RUNNING') {
    return Math.max(0, Math.floor((nowMs - started) / 1000))
  }
  const finished = parseApiTime(task.finished_at)
  if (finished === null) return null
  return Math.max(0, Math.floor((finished - started) / 1000))
}

/** 0..1；无 duration_sec 或无法计算时返回 null。 */
export function taskProgress(task: Task, nowMs: number): number | null {
  const duration = task.duration_sec
  if (duration === null || duration <= 0) return null
  if (task.status === 'QUEUED') return 0
  if (task.status === 'COMPLETED') return 1

  const started = parseApiTime(task.started_at)
  if (started === null) return null

  if (task.status === 'CANCELED') {
    const finished = parseApiTime(task.finished_at)
    if (finished === null) return null
    return clamp((finished - started) / 1000 / duration, 0, 1)
  }

  return clamp((nowMs - started) / 1000 / duration, 0, 1)
}

export function filterTasks(tasks: readonly Task[], filter: TaskFilter): Task[] {
  if (filter === 'ALL') return [...tasks]
  if (filter === 'ACTIVE') {
    return tasks.filter((task) => task.status === 'QUEUED' || task.status === 'RUNNING')
  }
  return tasks.filter((task) => task.status === filter)
}

/** 默认 desc = 新任务在前（与后端 created_at DESC, id DESC 一致）。 */
export function sortTasks(tasks: readonly Task[], direction: SortDirection): Task[] {
  return sortTasksBy(tasks, { key: 'created_at', direction })
}

/** 按指定字段排序；同值回退到 created_at + id，保证稳定。 */
export function sortTasksBy(
  tasks: readonly Task[],
  sort: { key: TaskSortKey; direction: SortDirection },
): Task[] {
  const sorted = [...tasks]
  sorted.sort((left, right) => {
    let diff = 0
    if (sort.key === 'gpu_count') {
      diff = left.gpu_count - right.gpu_count
    } else if (sort.key === 'node_name') {
      diff = (left.node_name ?? '').localeCompare(right.node_name ?? '')
    }
    if (diff === 0) {
      diff = left.created_at.localeCompare(right.created_at) || left.id.localeCompare(right.id)
    }
    return sort.direction === 'desc' ? -diff : diff
  })
  return sorted
}

/** 任务名模糊搜索；管理员可同时匹配提交人。 */
export function filterTasksBySearch(
  tasks: readonly Task[],
  query: string,
  includeOwner = false,
): Task[] {
  const trimmed = query.trim().toLowerCase()
  if (!trimmed) return [...tasks]
  return tasks.filter((task) => {
    if (task.name.toLowerCase().includes(trimmed)) return true
    return includeOwner && (task.owner_username ?? '').toLowerCase().includes(trimmed)
  })
}

/** 终态/全部标签使用服务端历史分页；进行中类标签使用快照。 */
export function isHistoryFilter(filter: TaskFilter): boolean {
  return filter === 'COMPLETED' || filter === 'CANCELED' || filter === 'ALL'
}

export function countForFilter(counts: TaskCounts, filter: TaskFilter): number {
  switch (filter) {
    case 'ACTIVE':
      return counts.queued + counts.running
    case 'QUEUED':
      return counts.queued
    case 'RUNNING':
      return counts.running
    case 'COMPLETED':
      return counts.completed
    case 'CANCELED':
      return counts.canceled
    case 'ALL':
      return counts.total
  }
}

export function defaultSortDirection(key: TaskSortKey): SortDirection {
  return key === 'node_name' ? 'asc' : 'desc'
}

export function queuePositionText(task: Task): string | null {
  if (task.status !== 'QUEUED' || task.queue_position === undefined) return null
  return `第 ${task.queue_position} 位`
}

export function maxNodeGpus(nodes: readonly ClusterNode[]): number {
  return nodes.reduce((max, node) => Math.max(max, node.total_gpus), 0)
}

// ---------- 表单校验（DESIGN §7.3） ----------

export function validateTaskName(value: string): string | null {
  const trimmed = value.trim()
  const length = Array.from(trimmed).length
  if (length < 1) return '请输入任务名称'
  if (length > 64) return '任务名称需为 1–64 个字符'
  return null
}

export function validateGpuCount(value: string, maxGpus: number): string | null {
  if (maxGpus < 1) return '暂无可用节点，无法提交任务'
  const trimmed = value.trim()
  if (!/^\d+$/.test(trimmed)) return 'GPU 数量需为整数'
  const count = Number(trimmed)
  if (!Number.isSafeInteger(count) || count < 1 || count > maxGpus) {
    return `GPU 数量必须在 1 到 ${maxGpus} 之间`
  }
  return null
}

export function validateDurationSec(value: string): string | null {
  const trimmed = value.trim()
  if (!trimmed) return null
  if (!/^\d+$/.test(trimmed)) return '运行时长需为整数秒'
  const seconds = Number(trimmed)
  if (!Number.isSafeInteger(seconds) || seconds < 1 || seconds > 86400) {
    return '运行时长需在 1–86400 秒之间'
  }
  return null
}

// ---------- 事件与错误 ----------

const EVENT_TYPE_LABELS: Record<string, string> = {
  SUBMITTED: '提交',
  SCHEDULED: '调度',
  COMPLETED: '完成',
  CANCELED: '取消',
}

export function eventTypeLabel(type: string): string {
  return EVENT_TYPE_LABELS[type] ?? type
}

export function eventActorLabel(event: TaskEvent): string {
  return event.actor_username ?? '系统'
}

export function isUnauthorizedError(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401
}

export function isTaskGoneError(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}

export function toUserMessage(error: unknown): string {
  if (error instanceof ApiError) return describeApiError(error)
  return toErrorMessage(error)
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value))
}
