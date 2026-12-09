import { useEffect, useRef, useState } from 'react'
import { isAbortError } from '../../lib/api'
import { getTaskHistory, isUnauthorizedError, toUserMessage } from '../../lib/tasks'
import type {
  SortDirection,
  TaskFilter,
  TaskPage,
  TaskScope,
  TaskSortKey,
} from '../../lib/tasks'

export const TASK_HISTORY_PAGE_SIZE = 50
const SEARCH_DEBOUNCE_MS = 300

interface UseTaskHistoryOptions {
  enabled: boolean
  scope: TaskScope
  filter: TaskFilter
  search: string
  sort: TaskSortKey
  direction: SortDirection
  pageNumber: number
  /** SSE/手动刷新时递增，触发当前页重拉。 */
  refreshKey: number
}

export interface TaskHistoryState {
  data: TaskPage | null
  loading: boolean
  error: string | null
  debouncedSearch: string
  totalPages: number
  reload: () => void
}

/** 终态/全部标签的服务端分页；标签不活跃时不请求。 */
export function useTaskHistory({
  enabled,
  scope,
  filter,
  search,
  sort,
  direction,
  pageNumber,
  refreshKey,
}: UseTaskHistoryOptions): TaskHistoryState {
  const [data, setData] = useState<TaskPage | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [debouncedSearch, setDebouncedSearch] = useState(search.trim())
  const [reloadToken, setReloadToken] = useState(0)
  const runIdRef = useRef(0)

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedSearch(search.trim())
    }, SEARCH_DEBOUNCE_MS)
    return () => window.clearTimeout(timer)
  }, [search])

  useEffect(() => {
    if (!enabled) return

    const controller = new AbortController()
    const runId = runIdRef.current + 1
    runIdRef.current = runId
    setLoading(true)
    setError(null)

    void getTaskHistory(
      {
        status: filter,
        scope,
        q: debouncedSearch,
        limit: TASK_HISTORY_PAGE_SIZE,
        offset: (pageNumber - 1) * TASK_HISTORY_PAGE_SIZE,
        sort,
        order: direction,
      },
      controller.signal,
    )
      .then((next) => {
        if (controller.signal.aborted || runId !== runIdRef.current) return
        setData(next)
      })
      .catch((caught: unknown) => {
        if (isAbortError(caught) || controller.signal.aborted || runId !== runIdRef.current) return
        if (isUnauthorizedError(caught)) return
        setError(toUserMessage(caught))
      })
      .finally(() => {
        if (controller.signal.aborted || runId !== runIdRef.current) return
        setLoading(false)
      })

    return () => controller.abort()
  }, [
    enabled,
    scope,
    filter,
    debouncedSearch,
    sort,
    direction,
    pageNumber,
    refreshKey,
    reloadToken,
  ])

  const totalPages = Math.max(1, Math.ceil((data?.total ?? 0) / TASK_HISTORY_PAGE_SIZE))

  return {
    data,
    loading,
    error,
    debouncedSearch,
    totalPages,
    reload: () => setReloadToken((value) => value + 1),
  }
}
