import { useEffect, useId, useRef, useState } from 'react'
import { Button } from '../../components/Button'
import { useToast } from '../../components/Toast'
import { useNotificationSettings } from '../../hooks/useNotificationSettings'
import { unlockAudio } from './sound'
import './notifications.css'

/** 顶栏通知开关（DESIGN §8.1）：提示音 + 系统通知，状态存 localStorage。 */
export function NotificationSettings() {
  const {
    soundEnabled,
    browserEnabled,
    browserSupported,
    permission,
    setSoundEnabled,
    setBrowserEnabled,
  } = useNotificationSettings()
  const { pushToast } = useToast()

  const [open, setOpen] = useState(false)
  const [requesting, setRequesting] = useState(false)
  const containerRef = useRef<HTMLDivElement>(null)
  const panelId = useId()

  useEffect(() => {
    if (!open) return

    const handlePointerDown = (event: MouseEvent) => {
      if (!containerRef.current?.contains(event.target as Node)) setOpen(false)
    }
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }

    document.addEventListener('mousedown', handlePointerDown)
    document.addEventListener('keydown', handleKeyDown)
    return () => {
      document.removeEventListener('mousedown', handlePointerDown)
      document.removeEventListener('keydown', handleKeyDown)
    }
  }, [open])

  async function handleBrowserToggle() {
    if (requesting) return
    setRequesting(true)
    try {
      // setBrowserEnabled 在第一个 await 前同步调用 requestPermission，
      // 保留浏览器要求的用户手势。
      const result = await setBrowserEnabled(!browserEnabled)
      if (!browserEnabled && result !== 'granted') {
        pushToast(
          result === 'unsupported'
            ? '当前浏览器不支持系统通知'
            : '浏览器通知权限未开启，已保持关闭',
          'info',
        )
      }
    } finally {
      setRequesting(false)
    }
  }

  const browserHint = !browserSupported
    ? '当前浏览器不支持系统通知。'
    : permission === 'denied'
      ? '浏览器已拒绝通知权限，可在站点设置中重新允许。'
      : '页面不可见或窗口未聚焦时发送系统通知。'

  return (
    <div className="notif-settings" ref={containerRef}>
      <Button
        variant="ghost"
        className="notif-settings__trigger"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={panelId}
        aria-label="通知设置"
        title={browserEnabled ? '系统通知已开启' : '系统通知已关闭'}
        onClick={() => setOpen((value) => !value)}
      >
        通知
      </Button>

      {open && (
        <div className="notif-panel" id={panelId} role="dialog" aria-label="通知设置">
          <div className="notif-panel__row">
            <span className="notif-panel__label">提示音</span>
            <Button
              variant={soundEnabled ? 'secondary' : 'ghost'}
              className="notif-panel__switch"
              aria-pressed={soundEnabled}
              onClick={() => {
                unlockAudio()
                setSoundEnabled(!soundEnabled)
              }}
            >
              {soundEnabled ? '开' : '关'}
            </Button>
          </div>
          <p className="notif-panel__hint">页面可见时播放完成提示音。</p>

          {browserSupported ? (
            <>
              <div className="notif-panel__row">
                <span className="notif-panel__label">系统通知</span>
                <Button
                  variant={browserEnabled ? 'secondary' : 'ghost'}
                  className="notif-panel__switch"
                  aria-pressed={browserEnabled}
                  loading={requesting}
                  onClick={handleBrowserToggle}
                >
                  {browserEnabled ? '开' : '关'}
                </Button>
              </div>
              <p className="notif-panel__hint">{browserHint}</p>
            </>
          ) : (
            <p className="notif-panel__hint">{browserHint}</p>
          )}
        </div>
      )}
    </div>
  )
}
