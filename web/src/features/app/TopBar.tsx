import { useState } from 'react'
import { Badge } from '../../components/Badge'
import { Button } from '../../components/Button'
import { AdminUsersDialog } from '../admin/AdminUsersDialog'
import { AccountSettingsDialog } from '../settings/AccountSettingsDialog'
import { NotificationSettings } from '../notifications/NotificationSettings'
import { useAuth } from '../auth/AuthProvider'

export function TopBar() {
  const { user, logout } = useAuth()
  const [loggingOut, setLoggingOut] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [adminOpen, setAdminOpen] = useState(false)

  async function handleLogout() {
    if (loggingOut) return
    setLoggingOut(true)
    try {
      await logout()
    } finally {
      setLoggingOut(false)
    }
  }

  if (!user) return null

  const isAdmin = user.role === 'ADMIN'

  return (
    <>
      <header className="topbar">
        <div className="topbar__brand">
          <span className="topbar__mark" aria-hidden="true">
            C
          </span>
          <span className="topbar__brand-text">
            <strong>CompuPlatform</strong>
            <small>GPU 调度控制台</small>
          </span>
        </div>
        <div className="topbar__actions">
          <span className="topbar__user">{user.username}</span>
          <Badge tone={isAdmin ? 'warning' : 'info'}>{isAdmin ? '管理员' : '普通用户'}</Badge>
          <Button variant="ghost" onClick={() => setSettingsOpen(true)}>
            账户
          </Button>
          {isAdmin && (
            <Button variant="ghost" onClick={() => setAdminOpen(true)}>
              管理
            </Button>
          )}
          <NotificationSettings />
          <Button variant="ghost" onClick={handleLogout} loading={loggingOut}>
            登出
          </Button>
        </div>
      </header>

      <AccountSettingsDialog open={settingsOpen} onClose={() => setSettingsOpen(false)} />
      {isAdmin && <AdminUsersDialog open={adminOpen} onClose={() => setAdminOpen(false)} />}
    </>
  )
}
