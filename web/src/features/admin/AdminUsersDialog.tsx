import { useEffect, useState } from 'react'
import { Badge } from '../../components/Badge'
import { Dialog } from '../../components/Dialog'
import { isAbortError, listUsers } from '../../lib/api'
import { formatDateTime, toUserMessage } from '../../lib/tasks'
import type { AdminUser } from '../../types'
import './admin.css'

interface AdminUsersDialogProps {
  open: boolean
  onClose: () => void
}

/** 管理员只读用户目录：查看所有用户的邮箱与通知开关。 */
export function AdminUsersDialog({ open, onClose }: AdminUsersDialogProps) {
  const [users, setUsers] = useState<AdminUser[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) return

    const controller = new AbortController()
    setLoading(true)
    setError(null)

    listUsers(controller.signal)
      .then((next) => {
        if (!controller.signal.aborted) setUsers(next)
      })
      .catch((err: unknown) => {
        if (isAbortError(err) || controller.signal.aborted) return
        setError(toUserMessage(err))
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })

    return () => controller.abort()
  }, [open])

  return (
    <Dialog open={open} title="用户管理（只读）" onClose={onClose}>
      {loading ? (
        <p className="admin-state" role="status">
          正在加载用户…
        </p>
      ) : error ? (
        <p className="admin-state admin-state--error" role="alert">
          {error}
        </p>
      ) : users.length === 0 ? (
        <p className="admin-state">还没有用户。</p>
      ) : (
        <>
          <p className="admin-summary">共 {users.length} 位用户</p>
          <div className="admin-table-wrap">
            <table className="admin-table">
              <caption className="dash-visually-hidden">用户列表</caption>
              <thead>
                <tr>
                  <th scope="col">用户名</th>
                  <th scope="col">角色</th>
                  <th scope="col">邮箱</th>
                  <th scope="col">邮件通知</th>
                  <th scope="col">注册时间</th>
                </tr>
              </thead>
              <tbody>
                {users.map((user) => (
                  <tr key={user.id}>
                    <td>{user.username}</td>
                    <td>
                      <Badge tone={user.role === 'ADMIN' ? 'warning' : 'info'}>
                        {user.role === 'ADMIN' ? '管理员' : '普通用户'}
                      </Badge>
                    </td>
                    <td className="admin-table__email">{user.email ?? '—'}</td>
                    <td>
                      {user.email ? (user.email_notify ? '开启' : '关闭') : '—'}
                    </td>
                    <td>{formatDateTime(user.created_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </Dialog>
  )
}
