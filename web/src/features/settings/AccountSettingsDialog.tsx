import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Button } from '../../components/Button'
import { Dialog } from '../../components/Dialog'
import { Input } from '../../components/Input'
import { useToast } from '../../components/Toast'
import { useAuth } from '../auth/AuthProvider'
import { toUserMessage } from '../../lib/tasks'
import { validateEmail } from '../../lib/validation'
import './settings.css'

interface AccountSettingsDialogProps {
  open: boolean
  onClose: () => void
}

export function AccountSettingsDialog({ open, onClose }: AccountSettingsDialogProps) {
  const { user, updateProfile } = useAuth()
  const { pushToast } = useToast()
  const [email, setEmail] = useState('')
  const [emailNotify, setEmailNotify] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    if (!open || !user) return
    setEmail(user.email ?? '')
    setEmailNotify(user.email_notify)
    setError(null)
  }, [open, user])

  if (!user) return null

  const emailError = validateEmail(email)
  const canNotify = email.trim() !== '' && emailError === null

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const validationError = validateEmail(email)
    if (validationError) {
      setError(validationError)
      return
    }

    setSaving(true)
    try {
      await updateProfile({
        email: email.trim() || null,
        email_notify: canNotify ? emailNotify : false,
      })
      pushToast('账户设置已保存', 'success')
      onClose()
    } catch (err) {
      if (err instanceof Error) {
        pushToast(toUserMessage(err), 'error')
      }
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={open} title="账户设置" onClose={onClose}>
      <form className="settings-form" onSubmit={handleSubmit} noValidate>
        <div className="settings-current">
          <span className="settings-current__label">当前账号</span>
          <span className="settings-current__value">{user.username}</span>
        </div>

        <Input
          id="settings-email"
          label="通知邮箱"
          type="email"
          autoComplete="email"
          value={email}
          onChange={(event) => {
            setEmail(event.target.value)
            setError(null)
            if (!event.target.value.trim()) setEmailNotify(false)
          }}
          error={error ?? undefined}
          hint="留空表示不接收邮件；仅用于任务完成通知"
          placeholder="you@example.com"
          disabled={saving}
        />

        <label className={`settings-checkbox${canNotify ? '' : ' settings-checkbox--disabled'}`}>
          <input
            type="checkbox"
            checked={emailNotify && canNotify}
            onChange={(event) => setEmailNotify(event.target.checked)}
            disabled={!canNotify || saving}
          />
          <span>
            任务完成时发送邮件
            <span className="settings-checkbox__hint">
              仅通知任务创建者本人；管理员不会收到他人任务的邮件。
            </span>
          </span>
        </label>

        <p className="settings-note">
          邮件还需要服务端配置 SMTP 才会真正发送；演示环境可用
          <code>SMTP_HOST=log</code> 把邮件写入服务端日志。
        </p>

        <div className="settings-actions">
          <Button type="button" variant="secondary" onClick={onClose} disabled={saving}>
            取消
          </Button>
          <Button type="submit" loading={saving} disabled={saving}>
            保存
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
