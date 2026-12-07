export const NOTIFY_STORAGE_KEYS = {
  sound: 'compu.notify.sound',
  browser: 'compu.notify.browser',
} as const

/** 只把 '1' 视为 true；缺失/损坏的值回退到 fallback。 */
export function readStoredBool(key: string, fallback: boolean): boolean {
  try {
    const raw = window.localStorage.getItem(key)
    if (raw === '1') return true
    if (raw === '0') return false
    return fallback
  } catch {
    // 隐私模式或禁用 storage 时按默认值工作。
    return fallback
  }
}

export function writeStoredBool(key: string, value: boolean): void {
  try {
    window.localStorage.setItem(key, value ? '1' : '0')
  } catch {
    // 写入失败不影响当前页面会话。
  }
}
