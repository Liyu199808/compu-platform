export type NotificationPermissionState = NotificationPermission | 'unsupported'

export function isNotificationSupported(): boolean {
  return typeof window !== 'undefined' && 'Notification' in window
}

export function getNotificationPermission(): NotificationPermissionState {
  if (!isNotificationSupported()) return 'unsupported'
  try {
    return Notification.permission
  } catch {
    return 'unsupported'
  }
}

/**
 * 页面不可见时的完成提醒。权限被拒、API 不可用或构造失败时静默降级；
 * 固定 tag 让同一批完成只保留一条系统通知。
 */
export function showCompletionNotification(title: string, body: string, tag: string): void {
  if (getNotificationPermission() !== 'granted') return

  try {
    const notification = new Notification(title, { body, tag })
    notification.onclick = () => {
      try {
        window.focus()
      } finally {
        notification.close()
      }
    }
  } catch {
    // 部分移动端浏览器有 Notification 构造器但无 service worker，直接失败即可。
  }
}
