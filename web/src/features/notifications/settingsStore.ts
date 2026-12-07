import {
  getNotificationPermission,
  isNotificationSupported,
} from './browserNotification'
import type { NotificationPermissionState } from './browserNotification'
import { NOTIFY_STORAGE_KEYS, readStoredBool, writeStoredBool } from './storage'

export interface NotificationPreferencesSnapshot {
  soundEnabled: boolean
  /** 生效值：已存储 && 已授权 && 浏览器支持。 */
  browserEnabled: boolean
  browserSupported: boolean
  permission: NotificationPermissionState
}

function buildSnapshot(): NotificationPreferencesSnapshot {
  const supported = isNotificationSupported()
  const permission = getNotificationPermission()
  const storedBrowser = readStoredBool(NOTIFY_STORAGE_KEYS.browser, false)

  return {
    soundEnabled: readStoredBool(NOTIFY_STORAGE_KEYS.sound, true),
    browserEnabled: supported && storedBrowser && permission === 'granted',
    browserSupported: supported,
    permission,
  }
}

function isSameSnapshot(
  left: NotificationPreferencesSnapshot,
  right: NotificationPreferencesSnapshot,
): boolean {
  return (
    left.soundEnabled === right.soundEnabled &&
    left.browserEnabled === right.browserEnabled &&
    left.browserSupported === right.browserSupported &&
    left.permission === right.permission
  )
}

let snapshot = buildSnapshot()
const listeners = new Set<() => void>()
let windowListenersInstalled = false

function emit(): void {
  for (const listener of [...listeners]) listener()
}

function refreshSnapshot(): void {
  const next = buildSnapshot()
  if (isSameSnapshot(snapshot, next)) return
  snapshot = next
  emit()
}

function handleStorage(event: StorageEvent): void {
  // key 为 null 表示 clear()，也一并重读。
  if (
    event.key === null ||
    event.key === NOTIFY_STORAGE_KEYS.sound ||
    event.key === NOTIFY_STORAGE_KEYS.browser
  ) {
    refreshSnapshot()
  }
}

function handlePermissionMayChange(): void {
  refreshSnapshot()
}

function installWindowListeners(): void {
  if (windowListenersInstalled) return
  windowListenersInstalled = true
  window.addEventListener('storage', handleStorage)
  window.addEventListener('focus', handlePermissionMayChange)
  document.addEventListener('visibilitychange', handlePermissionMayChange)
}

function removeWindowListeners(): void {
  if (!windowListenersInstalled) return
  windowListenersInstalled = false
  window.removeEventListener('storage', handleStorage)
  window.removeEventListener('focus', handlePermissionMayChange)
  document.removeEventListener('visibilitychange', handlePermissionMayChange)
}

/** useSyncExternalStore 要求 getSnapshot 返回稳定引用。 */
export function getNotificationPreferencesSnapshot(): NotificationPreferencesSnapshot {
  return snapshot
}

export function subscribeNotificationPreferences(listener: () => void): () => void {
  listeners.add(listener)
  installWindowListeners()
  return () => {
    listeners.delete(listener)
    if (listeners.size === 0) removeWindowListeners()
  }
}

export function setSoundEnabled(enabled: boolean): void {
  writeStoredBool(NOTIFY_STORAGE_KEYS.sound, enabled)
  refreshSnapshot()
}

/**
 * 必须在用户点击的同步调用栈里发起 requestPermission（浏览器要求手势）。
 * 返回最终权限；只有 'granted' 才写入开启状态。
 */
export async function setBrowserEnabled(
  enabled: boolean,
): Promise<NotificationPermissionState> {
  if (!enabled) {
    writeStoredBool(NOTIFY_STORAGE_KEYS.browser, false)
    refreshSnapshot()
    return snapshot.permission
  }

  if (!isNotificationSupported()) {
    writeStoredBool(NOTIFY_STORAGE_KEYS.browser, false)
    refreshSnapshot()
    return 'unsupported'
  }

  let permission: NotificationPermission = 'default'
  try {
    permission = Notification.permission
    if (permission === 'default') {
      permission = await Notification.requestPermission()
    }
  } catch {
    permission = 'default'
  }

  writeStoredBool(NOTIFY_STORAGE_KEYS.browser, permission === 'granted')
  refreshSnapshot()
  return permission
}
