import { useEffect, useRef } from 'react'
import { useToast } from '../components/Toast'
import { showCompletionNotification } from '../features/notifications/browserNotification'
import { playCompletionChime } from '../features/notifications/sound'
import type { Task, TaskStatus } from '../lib/tasks'
import { useNotificationSettings } from './useNotificationSettings'

const NOTIFICATION_TAG = 'compu-task-completed'

/**
 * 快照 diff：上一次非 COMPLETED → 本次 COMPLETED 才提醒。
 *
 * snapshotVersion（useDashboardData().lastUpdatedAt）只在成功重拉快照后变化；
 * 本地 applyTaskUpdate 不改变它，因此手动点「完成」时先把 prev 记成 COMPLETED，
 * 不会与 T5 的操作 Toast 重复提醒。
 */
export function useCompletionAlerts(
  tasks: readonly Task[],
  snapshotVersion: number | null,
): void {
  const { pushToast } = useToast()
  const { soundEnabled, browserEnabled } = useNotificationSettings()

  const prevStatusRef = useRef<Map<string, TaskStatus> | null>(null)
  const lastVersionRef = useRef<number | null>(null)
  const alertedIdsRef = useRef<Set<string>>(new Set())

  useEffect(() => {
    const next = new Map<string, TaskStatus>()
    for (const task of tasks) next.set(task.id, task.status)

    const previous = prevStatusRef.current
    if (previous === null) {
      // 首次快照只建立基线，避免登录后把历史 COMPLETED 全部提醒一遍。
      prevStatusRef.current = next
      lastVersionRef.current = snapshotVersion
      return
    }

    const isNewSnapshot = snapshotVersion !== null && snapshotVersion !== lastVersionRef.current

    if (isNewSnapshot) {
      const completed = tasks.filter((task) => {
        const before = previous.get(task.id)
        return (
          before !== undefined &&
          before !== 'COMPLETED' &&
          task.status === 'COMPLETED' &&
          !alertedIdsRef.current.has(task.id)
        )
      })

      if (completed.length > 0) {
        for (const task of completed) alertedIdsRef.current.add(task.id)

        const pageVisible = document.visibilityState === 'visible'
        // Page Visibility 只看标签页是否激活；窗口失焦/切到别的应用时它仍可能是
        // visible。把“可见且有焦点”作为用户正在看页面的判定。
        const pageActive = pageVisible && document.hasFocus()

        const notifyOnPage = () => {
          pushToast(summaryText(completed), 'success')
          if (soundEnabled) playCompletionChime()
        }

        if (pageActive) {
          notifyOnPage()
        } else if (browserEnabled) {
          showCompletionNotification(
            completed.length === 1 ? '任务已完成' : `${completed.length} 个任务已完成`,
            notificationBody(completed),
            NOTIFICATION_TAG,
          )
          // 权限被拒/不可用时 showCompletionNotification 内部静默降级。
        } else if (pageVisible) {
          // 系统通知未开启/不可用，但页面仍可见：保留页面内反馈作为兜底。
          notifyOnPage()
        }
        // 页面不可见且系统通知不可用时静默（DESIGN §8.4）。
      }
    }

    prevStatusRef.current = next
    lastVersionRef.current = snapshotVersion
  }, [tasks, snapshotVersion, pushToast, soundEnabled, browserEnabled])
}

function summaryText(tasks: readonly Task[]): string {
  if (tasks.length === 1) return `任务「${tasks[0].name}」已完成`

  const names = tasks.map((task) => task.name)
  const shown = names.length <= 3 ? names.join('、') : `${names.slice(0, 3).join('、')} 等`
  return `${tasks.length} 个任务已完成：${shown}`
}

function notificationBody(tasks: readonly Task[]): string {
  const names = tasks.map((task) => `「${task.name}」`)
  if (names.length <= 3) return names.join('、')
  return `${names.slice(0, 3).join('、')} 等 ${names.length} 个`
}
