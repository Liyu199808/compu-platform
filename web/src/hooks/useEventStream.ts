import { useEffect, useRef } from 'react'
import { ApiError, getMe, isAbortError } from '../lib/api'
import { openEventStream } from '../lib/events'
import type { EventStreamHandle, RealtimeEvent } from '../lib/events'

/** 401 探测的最小间隔，避免 EventSource 重试时反复打 /api/auth/me。 */
const PROBE_COOLDOWN_MS = 30_000
/** 连续失败达到该次数才探测登录态（单次网络抖动不打扰会话）。 */
const ERROR_THRESHOLD = 2

export interface UseEventStreamOptions {
  onEvent: (event: RealtimeEvent) => void
  onAuthLost: () => void
  onReconnect?: () => void
}

/**
 * 管理一条 EventSource 连接：
 * - 挂载开、卸载关，回调放 ref 避免身份变化触发重连；
 * - 断线重连交给 EventSource 原生行为；
 * - SSE 不暴露 HTTP 状态，401 只能通过 getMe 探测，且做节流/去重。
 */
export function useEventStream(options: UseEventStreamOptions): void {
  const optionsRef = useRef(options)
  optionsRef.current = options

  useEffect(() => {
    let closed = false
    let opened = false
    let authLost = false
    let consecutiveErrors = 0
    let lastProbeAt = 0
    let probing = false
    let stream: EventStreamHandle | null = null
    const controller = new AbortController()

    const probeAuth = () => {
      if (closed || probing || authLost) return
      if (Date.now() - lastProbeAt < PROBE_COOLDOWN_MS) return
      if (typeof navigator !== 'undefined' && navigator.onLine === false) return

      lastProbeAt = Date.now()
      probing = true
      getMe(controller.signal)
        .catch((error: unknown) => {
          if (closed || isAbortError(error)) return
          if (error instanceof ApiError && error.status === 401) {
            authLost = true
            stream?.close()
            optionsRef.current.onAuthLost()
          }
        })
        .finally(() => {
          probing = false
        })
    }

    stream = openEventStream({
      onEvent: (event) => optionsRef.current.onEvent(event),
      onOpen: () => {
        if (closed) return
        const reconnected = opened
        opened = true
        consecutiveErrors = 0
        // 重连后补一次快照刷新，覆盖断线期间漏掉的事件。
        if (reconnected) optionsRef.current.onReconnect?.()
      },
      onError: ({ readyState }) => {
        if (closed) return
        consecutiveErrors += 1
        if (readyState === EventSource.CLOSED || consecutiveErrors >= ERROR_THRESHOLD) {
          probeAuth()
        }
      },
    })

    return () => {
      closed = true
      controller.abort()
      stream?.close()
    }
  }, [])
}
