import { useSyncExternalStore } from 'react'
import type { NotificationPermissionState } from '../features/notifications/browserNotification'
import {
  getNotificationPreferencesSnapshot,
  setBrowserEnabled,
  setSoundEnabled,
  subscribeNotificationPreferences,
} from '../features/notifications/settingsStore'
import type { NotificationPreferencesSnapshot } from '../features/notifications/settingsStore'

export interface NotificationSettingsValue extends NotificationPreferencesSnapshot {
  setSoundEnabled: (enabled: boolean) => void
  setBrowserEnabled: (enabled: boolean) => Promise<NotificationPermissionState>
}

/**
 * TopBar 的开关与 Dashboard 的提醒逻辑是两棵独立的组件树，
 * 用模块级 store 共享同一份状态（见 settingsStore）。
 */
export function useNotificationSettings(): NotificationSettingsValue {
  const snapshot = useSyncExternalStore(
    subscribeNotificationPreferences,
    getNotificationPreferencesSnapshot,
  )

  return {
    ...snapshot,
    setSoundEnabled,
    setBrowserEnabled,
  }
}
