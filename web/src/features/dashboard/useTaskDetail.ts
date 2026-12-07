import { useCallback, useEffect, useRef, useState } from 'react'
import {
  getTask,
  isTaskGoneError,
  isUnauthorizedError,
  toUserMessage,
} from '../../lib/tasks'
import type { Task } from '../../lib/tasks'
import { isAbortError } from '../../lib/api'

export interface TaskDetailState {
  task: Task | null
  loading: boolean
  error: string | null
  reload: () => void
}

/**
 * 抽屉打开（或 refreshKey 变化）时拉取单个任务及 events 时间线。
 * 切换任务 / 卸载时中止请求；401 交给全局处理器。
 */
export function useTaskDetail(taskId: string | null, refreshKey: number): TaskDetailState {
  const [task, setTask] = useState<Task | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [retryKey, setRetryKey] = useState(0)
  const controllerRef = useRef<AbortController | null>(null)
  const lastTaskIdRef = useRef<string | null>(null)

  useEffect(() => {
    if (!taskId) {
      lastTaskIdRef.current = null
      setTask(null)
      setError(null)
      setLoading(false)
      return
    }

    // 切换到另一个任务时先清空旧内容；同一任务的刷新（refreshKey）保留内容避免闪烁。
    if (lastTaskIdRef.current !== taskId) {
      lastTaskIdRef.current = taskId
      setTask(null)
    }

    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    setLoading(true)
    setError(null)

    getTask(taskId, controller.signal)
      .then((next) => {
        if (controller.signal.aborted) return
        setTask(next)
      })
      .catch((cause: unknown) => {
        if (isAbortError(cause) || controller.signal.aborted || isUnauthorizedError(cause)) return
        setError(isTaskGoneError(cause) ? '任务不存在或无权查看' : toUserMessage(cause))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })

    return () => controller.abort()
  }, [taskId, refreshKey, retryKey])

  const reload = useCallback(() => {
    setRetryKey((key) => key + 1)
  }, [])

  return { task, loading, error, reload }
}
