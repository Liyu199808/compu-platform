import { useState } from 'react'
import { Badge } from '../../components/Badge'
import { Button } from '../../components/Button'
import { NotificationSettings } from '../notifications/NotificationSettings'
import { useAuth } from '../auth/AuthProvider'

export function TopBar() {
  const { user, logout } = useAuth()
  const [loggingOut, setLoggingOut] = useState(false)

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
    <header className="topbar">
      <div className="topbar__brand">CompuPlatform</div>
      <div className="topbar__actions">
        <span className="topbar__user">{user.username}</span>
        <Badge tone={isAdmin ? 'warning' : 'info'}>{isAdmin ? '管理员' : '普通用户'}</Badge>
        <NotificationSettings />
        <Button variant="ghost" onClick={handleLogout} loading={loggingOut}>
          登出
        </Button>
      </div>
    </header>
  )
}
