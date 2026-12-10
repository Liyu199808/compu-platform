import { useCallback, useEffect, useRef, useState } from 'react'
import {
  getCluster,
  getTaskSnapshot,
  getTaskSummary,
  isUnauthorizedError,
  listNodes,
  toUserMessage,
} from '../../lib/tasks'
import type { Cluster, ClusterNode, Task, TaskCounts, TaskScope } from '../../lib/tasks'
import { isAbortError } from '../../lib/api'

const POLL_INTERVAL_MS = 10_000

type LoadMode = 'initial' | 'poll' | 'manual'

export interface DashboardData {
  tasks: Task[]
  nodes: ClusterNode[]
  cluster: Cluster | null
  counts: TaskCounts | null
  loading: boolean
  refreshing: boolean
  /** 首次快照未成功时的错误（页面无数据可展示）。 */
  loadError: string | null
  /** 已有数据后后台刷新失败的错误（保留旧数据）。 */
  backgroundError: string | null
  lastUpdatedAt: number | null
  refresh: () => void
  applyTaskUpdate: (task: Task) => void
}

/**
 * 仪表盘快照：并行拉取 tasks / nodes / cluster，10s 轮询兜底（DESIGN §8.2）。
 * 单 AbortController + runId 保证请求不重叠且旧响应不覆盖新数据。
 */
export function useDashboardData(scope: TaskScope): DashboardData {
  const [tasks, setTasks] = useState<Task[]>([])
  const [nodes, setNodes] = useState<ClusterNode[]>([])
  const [cluster, setCluster] = useState<Cluster | null>(null)
  const [counts, setCounts] = useState<TaskCounts | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [backgroundError, setBackgroundError] = useState<string | null>(null)
  const [lastUpdatedAt, setLastUpdatedAt] = useState<number | null>(null)

  const runIdRef = useRef(0)
  const controllerRef = useRef<AbortController | null>(null)
  const loadedRef = useRef(false)
  const mountedRef = useRef(true)

  const load = useCallback(async (mode: LoadMode) => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    const runId = runIdRef.current + 1
    runIdRef.current = runId

    if (!loadedRef.current) {
      setLoading(true)
    } else if (mode === 'manual') {
      setRefreshing(true)
    }

    try {
      const [nextTasks, nextNodes, nextCluster, nextCounts] = await Promise.all([
        getTaskSnapshot(scope, controller.signal),
        listNodes(controller.signal),
        getCluster(controller.signal),
        getTaskSummary(scope, controller.signal),
      ])
      if (controller.signal.aborted || runId !== runIdRef.current || !mountedRef.current) return

      setTasks(nextTasks)
      setNodes(nextNodes)
      setCluster(nextCluster)
      setCounts(nextCounts)
      setLoadError(null)
      setBackgroundError(null)
      setLastUpdatedAt(Date.now())
      loadedRef.current = true
    } catch (error) {
      if (isAbortError(error) || controller.signal.aborted || runId !== runIdRef.current) return
      // 401 由 api.ts 的全局处理器统一跳登录，这里不重复提示。
      if (isUnauthorizedError(error)) return
      if (!mountedRef.current) return
      const message = toUserMessage(error)
      if (loadedRef.current) {
        setBackgroundError(message)
      } else {
        setLoadError(message)
      }
    } finally {
      if (runId === runIdRef.current && mountedRef.current) {
        setLoading(false)
        setRefreshing(false)
      }
    }
  }, [scope])

  useEffect(() => {
    mountedRef.current = true
    void load('initial')

    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void load('poll')
    }, POLL_INTERVAL_MS)

    const handleVisibilityChange = () => {
      if (document.visibilityState === 'visible') void load('poll')
    }
    document.addEventListener('visibilitychange', handleVisibilityChange)

    return () => {
      mountedRef.current = false
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', handleVisibilityChange)
      controllerRef.current?.abort()
    }
  }, [load])

  const refresh = useCallback(() => {
    void load('manual')
  }, [load])

  /** 操作接口已返回最新任务，先就地更新该行，避免等待整轮刷新。 */
  const applyTaskUpdate = useCallback((updated: Task) => {
    setTasks((current) =>
      current.map((task) => (task.id === updated.id ? { ...task, ...updated } : task)),
    )
  }, [])

  return {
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
  }
}
