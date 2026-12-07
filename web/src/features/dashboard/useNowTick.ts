import { useEffect, useState } from 'react'

/**
 * 仅在存在 RUNNING 任务时每秒推进一次 now，用于本地计算运行时长与进度；
 * 不向后端发请求（DESIGN §8.3）。
 */
export function useNowTick(enabled: boolean): number {
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => {
    if (!enabled) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [enabled])

  return now
}
