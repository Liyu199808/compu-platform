import { useCallback, useEffect, useRef } from 'react'
import { useAuth } from '../features/auth/AuthProvider'
import { installAudioUnlock } from '../features/notifications/sound'
import type { Task } from '../lib/tasks'
import { useCompletionAlerts } from './useCompletionAlerts'
import { useEventStream } from './useEventStream'

/** 合并同一操作产生的 task.updated + cluster.updated 突发。 */
const EVENT_DEBOUNCE_MS = 250
/** 事件密集时最多每秒刷新一次，避免连续中断/重发快照请求。 */
const MIN_REFRESH_INTERVAL_MS = 1_000

export interface RealtimeNotificationsOptions {
  tasks: readonly Task[]
  /** useDashboardData().lastUpdatedAt，用于区分真实快照与本地乐观更新。 */
  snapshotVersion: number | null
  onRefresh: () => void
}

export function useRealtimeNotifications({
  tasks,
  snapshotVersion,
  onRefresh,
}: RealtimeNotificationsOptions): void {
  const { logout } = useAuth()
  const timerRef = useRef<number | null>(null)
  const lastRefreshAtRef = useRef(0)

  const scheduleRefresh = useCallback(() => {
    // 已排队就忽略后续事件：一个突发只刷新一次。
    if (timerRef.current !== null) return

    const elapsed = Date.now() - lastRefreshAtRef.current
    const delay = Math.max(EVENT_DEBOUNCE_MS, MIN_REFRESH_INTERVAL_MS - elapsed)
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null
      lastRefreshAtRef.current = Date.now()
      onRefresh()
    }, delay)
  }, [onRefresh])

  useEffect(
    () => () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current)
        timerRef.current = null
      }
    },
    [],
  )

  // 首次用户手势解锁 AudioContext（DESIGN §8.4）。
  useEffect(() => installAudioUnlock(), [])

  const handleAuthLost = useCallback(() => {
    // logout() 会清空本地用户；若后端也返回 401，AuthProvider 的全局
    // unauthorizedHandler 负责提示，这里不重复弹 Toast。
    void logout()
  }, [logout])

  useEventStream({
    onEvent: scheduleRefresh,
    onReconnect: scheduleRefresh,
    onAuthLost: handleAuthLost,
  })

  useCompletionAlerts(tasks, snapshotVersion)
}
